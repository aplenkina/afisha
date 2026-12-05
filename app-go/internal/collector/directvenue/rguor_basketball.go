package directvenue

import (
	"bytes"
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"

	"afisha/internal/collector"

	"github.com/temoto/robotstxt"
	"golang.org/x/net/html"
)

const rguorVenue = "Спортивный комплекс РГУОР"
const rguorAddress = "ул. Филимонова, 51Б"

var (
	basketballReportPath = regexp.MustCompile(`^/novosti/[a-z0-9-]+/([0-9]{1,18})-[a-z0-9-]+$`)
	basketballOpening    = regexp.MustCompile(`(?i)^с ([0-9]{1,2}) по ([0-9]{1,2}) ([а-яё]+) ([0-9]{4}) года в минске на базе спортивного комплекса ргуор \(ул\. филимонова, 51б\) состоятся .+ соревнования по баскетболу`)
	basketballDay        = regexp.MustCompile(`(?i)^[0-9]{1,2}-й день\. ([0-9]{1,2}) ([а-яё]+) ([0-9]{4}) года$`)
	basketballMatch      = regexp.MustCompile(`^([0-9]{1,2}:[0-9]{2})\s+([^()]+)\s+[–—-]\s+([^()]+)\s+\((девушки|юноши)\)$`)
)

type RGUORBasketball struct {
	listingSource
	location *time.Location
}

func NewRGUORBasketball(name, city, agent string, client sourceClient, location *time.Location) *RGUORBasketball {
	return &RGUORBasketball{listingSource: listingSource{
		slug: "rguor-basketball", name: name, city: city, origin: "https://belarus.basketball",
		path: "/", agent: agent, client: client,
	}, location: location}
}

func (c *RGUORBasketball) Collect(ctx context.Context) (collector.Result, error) {
	var result collector.Result
	rules, err := c.client.Robots(ctx, c.origin, c.agent)
	if err != nil {
		return result, err
	}
	body, err := c.loadWithRules(ctx, &result.Stats, rules)
	if err != nil {
		return result, err
	}
	return c.parse(ctx, body, time.Now(), rules, result)
}

func (c *RGUORBasketball) parse(ctx context.Context, body []byte, now time.Time, rules *robotstxt.Group, result collector.Result) (collector.Result, error) {
	root, err := html.Parse(bytes.NewReader(body))
	if err != nil {
		return result, err
	}
	if findClass(root, "big-news") == nil {
		return result, fmt.Errorf("не найдены анонсы Федерации баскетбола")
	}
	now = now.In(c.location)
	updates := sessionUpdates{}
	seen := map[string]bool{}
	for node := range root.Descendants() {
		if !hasClass(node, "big-news") {
			continue
		}
		link := findElement(node, "a")
		path := sourcePath(c.origin, attribute(link, "href"))
		match := basketballReportPath.FindStringSubmatch(path)
		if len(match) != 2 || seen[path] {
			continue
		}
		from, until, ok := basketballRange(nodeText(findElement(link, "p")), c.location)
		if !ok || !until.After(now) || !from.Before(now.AddDate(0, 0, stageWindowDays)) {
			continue
		}
		seen[path] = true
		c.readReport(ctx, path, match[1], from, until, now, rules, &result, updates)
	}
	discardConflicts(&result)
	result.AllowEmpty = len(result.Events) == 0 && result.Stats.Broken == 0 &&
		result.Stats.DetailsFailed == 0 && result.Stats.PagesBlocked == 0
	return result, nil
}

func (c *RGUORBasketball) readReport(ctx context.Context, path, id string, from, until, now time.Time, rules *robotstxt.Group, result *collector.Result, updates sessionUpdates) {
	if rules != nil && !rules.Test(path) {
		result.Stats.PagesBlocked++
		return
	}
	officialURL := c.origin + path
	body, err := c.client.Get(ctx, officialURL)
	if err != nil {
		result.Stats.DetailsFailed++
		return
	}
	root, err := html.Parse(bytes.NewReader(body))
	if err != nil {
		result.Stats.DetailsFailed++
		return
	}
	article := basketballArticle(root)
	if article == nil {
		result.Stats.Broken++
		return
	}
	reportFrom, reportUntil, ok := basketballRange(nodeText(findElement(article, "p")), c.location)
	if !ok || !reportFrom.Equal(from) || !reportUntil.Equal(until) {
		result.Stats.Broken++
		return
	}
	var day time.Time
	tournament := ""
	for row := range article.ChildNodes() {
		if row.Type != html.ElementNode || row.Data != "p" {
			continue
		}
		heading := nodeText(row)
		switch {
		case strings.HasPrefix(heading, "Расписание матчей"):
			tournament = strings.Trim(strings.TrimPrefix(heading, "Расписание матчей"), " :")
		case tournament != "" && strings.HasPrefix(heading, "Прямые трансляции"):
			return
		case tournament != "":
			if date := basketballDay.FindStringSubmatch(heading); len(date) == 4 {
				day = russianBasketballDate(date[1], date[2], date[3], c.location)
				if day.Before(from) || !day.Before(until) {
					day = time.Time{}
					result.Stats.Broken++
				}
			} else if !day.IsZero() {
				c.readMatches(row, day, now, id, officialURL, tournament, result, updates)
			}
		}
	}
	if tournament == "" {
		result.Stats.Broken++
	}
}

func (c *RGUORBasketball) readMatches(row *html.Node, day, now time.Time, articleID, officialURL, tournament string, result *collector.Result, updates sessionUpdates) {
	for line := range row.ChildNodes() {
		if line.Type != html.ElementNode || line.Data != "span" {
			continue
		}
		match := basketballMatch.FindStringSubmatch(nodeText(line))
		if len(match) != 5 {
			continue
		}
		clock, err := time.Parse("15:04", match[1])
		if err != nil {
			result.Stats.Broken++
			continue
		}
		start := day.Add(time.Duration(clock.Hour())*time.Hour + time.Duration(clock.Minute())*time.Minute)
		if !inStageWindow(start, now, &result.Stats) {
			continue
		}
		title := strings.TrimSpace(match[2]) + " — " + strings.TrimSpace(match[3]) + " (" + match[4] + ")"
		id := sessionHash(articleID + "|" + day.Format("2006-01-02") + "|" + title)
		event := collector.Event{
			ExternalID: id, Slug: c.slug + "-" + id, Title: title, SourceURL: officialURL,
			CategoryAlias: "sport", VenueName: rguorVenue, Address: rguorAddress, StartsAt: start,
		}
		event = c.observed(event, rguorVenue, now)
		event.Observation.Notice = tournament
		updates.add(result, event)
	}
}

func basketballArticle(root *html.Node) *html.Node {
	for node := range root.Descendants() {
		if attribute(node, "itemprop") == "articleBody" {
			return node
		}
	}
	return nil
}

func basketballRange(summary string, loc *time.Location) (time.Time, time.Time, bool) {
	value := basketballOpening.FindStringSubmatch(summary)
	if len(value) != 5 {
		return time.Time{}, time.Time{}, false
	}
	from := russianBasketballDate(value[1], value[3], value[4], loc)
	end := russianBasketballDate(value[2], value[3], value[4], loc)
	if from.IsZero() || end.IsZero() || end.Before(from) {
		return time.Time{}, time.Time{}, false
	}
	return from, end.AddDate(0, 0, 1), true
}

func russianBasketballDate(day, month, year string, loc *time.Location) time.Time {
	number := russianGenitiveMonth[strings.ToLower(month)]
	period, err := time.ParseInLocation("2006-01", fmt.Sprintf("%s-%02d", year, number), loc)
	if err != nil {
		return time.Time{}
	}
	return localCalendarStart(period, day, month, "00:00")
}
