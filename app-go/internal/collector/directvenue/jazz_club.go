package directvenue

import (
	"bytes"
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"afisha/internal/collector"

	"github.com/temoto/robotstxt"
	"golang.org/x/net/html"
)

var (
	jazzDate = regexp.MustCompile(`(?i)^([0-9]{1,2})\s+([а-яё]+)\s+(20[0-9]{2})$`)
	jazzPath = regexp.MustCompile(`^/concerts/[a-z0-9-]+/?$`)
	jazzPost = regexp.MustCompile(`\bpostid-([1-9][0-9]{0,17})\b`)
	jazzTime = regexp.MustCompile(`(?i)(?:^|\s)([0-9]{1,2})\s+([а-яё]+)\s+(?:\|\s*)?([0-9]{1,2}[:.][0-9]{2})\s*(?:\|\s*)?(Prime Hall|Прайм[- ]Холл|Брест|Гродно)(?:[\s,(]|$)`)
)

type JazzClub struct {
	listingSource
	location *time.Location
}

func NewJazzClub(name, city, agent string, client sourceClient, location *time.Location) *JazzClub {
	return &JazzClub{listingSource: listingSource{
		slug: "jazzclub-minsk", name: name, city: city, origin: "https://www.jazzclub.by",
		path: "/", agent: agent, client: client,
	}, location: location}
}

func (c *JazzClub) Collect(ctx context.Context) (collector.Result, error) {
	return c.collect(ctx, time.Now())
}

func (c *JazzClub) collect(ctx context.Context, now time.Time) (collector.Result, error) {
	var result collector.Result
	rules, err := c.client.Robots(ctx, c.origin, c.agent)
	if err != nil {
		return result, err
	}
	body, err := c.loadWithRules(ctx, &result.Stats, rules)
	if err != nil {
		return result, err
	}
	root, err := html.Parse(bytes.NewReader(body))
	if err != nil {
		return result, err
	}
	now = now.In(c.location)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, c.location)
	updates := sessionUpdates{}
	cards := 0
	for card := range root.Descendants() {
		if !hasClass(card, "nnear") {
			continue
		}
		cards++
		date := nodeText(findClass(card, "ndate"))
		match := jazzDate.FindStringSubmatch(date)
		path := sourcePath(c.origin, attribute(findClass(card, "nreadmore"), "href"))
		if len(match) != 4 || !jazzPath.MatchString(path) {
			result.Stats.Broken++
			continue
		}
		year, _ := strconv.Atoi(match[3])
		month := russianGenitiveMonth[strings.ToLower(match[2])]
		start := localCalendarStart(time.Date(year, month, 1, 0, 0, 0, 0, c.location), match[1], match[2], "00:00")
		if start.IsZero() {
			result.Stats.Broken++
			continue
		}
		if start.Before(today) {
			result.Stats.Past++
			continue
		}
		c.readJazzDetails(ctx, path, date, start, now, &result, rules, updates)
	}
	if cards == 0 {
		return result, fmt.Errorf("не найдены ближайшие концерты джаз-клуба")
	}
	discardConflicts(&result)
	result.AllowEmpty = len(result.Events) == 0 && result.Stats.Broken+result.Stats.DetailsFailed+result.Stats.PagesBlocked == 0
	return result, nil
}

func (c *JazzClub) readJazzDetails(ctx context.Context, path, dateLabel string, date, now time.Time, result *collector.Result, rules *robotstxt.Group, updates sessionUpdates) {
	if rules != nil && !rules.Test(path) {
		result.Stats.PagesBlocked++
		return
	}
	body, err := c.client.Get(ctx, c.origin+path)
	if err != nil {
		result.Stats.DetailsFailed++
		return
	}
	root, err := html.Parse(bytes.NewReader(body))
	if err != nil {
		result.Stats.DetailsFailed++
		return
	}
	fields := jazzSchedule(findClass(root, "content"), date)
	if len(fields) != 5 {
		result.Stats.Broken++
		return
	}
	venue := strings.ToLower(fields[4])
	if venue == "брест" || venue == "гродно" {
		return
	}
	start := localCalendarStart(date, fields[1], fields[2], strings.ReplaceAll(fields[3], ".", ":"))
	title := strings.TrimSpace(strings.TrimLeft(strings.TrimPrefix(nodeText(findElement(root, "h1")), dateLabel), "! "))
	id := jazzPost.FindStringSubmatch(attribute(findElement(root, "body"), "class"))
	if start.IsZero() || title == "" || len(id) != 2 {
		result.Stats.Broken++
		return
	}
	if start.Before(now) {
		result.Stats.Past++
		return
	}
	event := collector.Event{ExternalID: id[1], Slug: c.slug + "-" + id[1], Title: title,
		SourceURL: c.origin + path, CategoryAlias: "concert",
		StartsAt: start, VenueName: primeHallVenue, Address: primeHallAddress, TicketUnchecked: true}
	event = c.observed(event, fields[4], now)
	event.Observation.DisplayedDate = dateLabel + " " + fields[3]
	updates.add(result, event)
}

func jazzSchedule(content *html.Node, date time.Time) []string {
	if content != nil {
		for node := range content.Descendants() {
			if node.Type != html.ElementNode || (node.Data != "h2" && node.Data != "p") {
				continue
			}
			for _, match := range jazzTime.FindAllStringSubmatch(concertBlockText(node), -1) {
				day, _ := strconv.Atoi(match[1])
				if day == date.Day() && russianGenitiveMonth[strings.ToLower(match[2])] == date.Month() {
					return match
				}
			}
		}
	}
	return nil
}
