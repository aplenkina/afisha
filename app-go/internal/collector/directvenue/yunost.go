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

const (
	chizhovkaVenue    = "МКСРК «Чижовка-Арена»"
	yunostMatchOrigin = "https://hockey.by"
)

var (
	yunostMatchPath  = regexp.MustCompile(`^/gamecenter/([0-9]{1,18})/$`)
	yunostClubMonths = [...]string{"", "янв", "фев", "мар", "апр", "май", "июн", "июл", "авг", "сен", "окт", "ноя", "дек"}
	yunostDate       = regexp.MustCompile(`(?i)^([0-9]{1,2}) ([а-яё]+) ([0-9]{4}), ([а-яё]+)$`)
)

type Yunost struct {
	listingSource
	location *time.Location
}

func NewYunost(name, city, agent string, client sourceClient, location *time.Location) *Yunost {
	return &Yunost{listingSource: listingSource{
		slug: "yunost-minsk", name: name, city: city, origin: "https://junost.hockey.by",
		path: "/", agent: agent, client: client,
	}, location: location}
}

func (c *Yunost) Collect(ctx context.Context) (collector.Result, error) {
	var result collector.Result
	body, err := c.load(ctx, &result.Stats)
	if err != nil {
		return result, err
	}
	rules, err := c.client.Robots(ctx, yunostMatchOrigin, c.agent)
	if err != nil {
		return result, err
	}
	return c.parse(ctx, body, time.Now(), rules, result)
}

func (c *Yunost) parse(ctx context.Context, body []byte, now time.Time, rules *robotstxt.Group, result collector.Result) (collector.Result, error) {
	root, err := html.Parse(bytes.NewReader(body))
	if err != nil {
		return result, err
	}
	calendar := findClass(root, "slick-clubs-schedule")
	if calendar == nil || findClass(calendar, "scs-slide") == nil {
		return result, fmt.Errorf("не найдены матчи в календаре «Юности»")
	}
	now = now.In(c.location)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, c.location)
	updates := sessionUpdates{}
	checked := map[string]bool{}
	for card := range calendar.Descendants() {
		if !hasClass(card, "scs-slide") || findClass(card, "scs-completed-match") != nil ||
			nodeText(findElement(findClass(card, "scs-right-league"), "span")) != "Betera-Экстралига" {
			continue
		}
		home, away := opposingTeams(card, "scs-team-name")
		if home != "Юность" {
			continue
		}
		day := c.clubDate(nodeText(findClass(card, "scs-right-date")))
		path := sourcePath(yunostMatchOrigin, attribute(findClass(card, "gamecenter-link"), "href"))
		id := yunostMatchPath.FindStringSubmatch(path)
		if away == "" || day.IsZero() || len(id) != 2 {
			result.Stats.Broken++
			continue
		}
		if day.Before(today) || !day.Before(now.AddDate(0, 0, stageWindowDays)) || checked[path] {
			continue
		}
		checked[path] = true
		if event, ok := c.confirm(ctx, path, id[1], away, day, now, rules, &result.Stats); ok {
			updates.add(&result, event)
		}
	}
	discardConflicts(&result)
	result.AllowEmpty = len(result.Events) == 0 && result.Stats.Broken == 0 &&
		result.Stats.DetailsFailed == 0 && result.Stats.PagesBlocked == 0
	return result, nil
}

func (c *Yunost) clubDate(label string) time.Time {
	fields := strings.Fields(strings.ToLower(label))
	if len(fields) != 3 {
		return time.Time{}
	}
	day, dayErr := strconv.Atoi(fields[0])
	year, yearErr := strconv.Atoi(fields[2])
	if dayErr != nil || yearErr != nil || day < 1 || day > 31 || year < 1 {
		return time.Time{}
	}
	for month, abbr := range yunostClubMonths[1:] {
		if strings.TrimSuffix(fields[1], ".") == abbr {
			date := time.Date(year, time.Month(month+1), day, 0, 0, 0, 0, c.location)
			if date.Day() == day {
				return date
			}
			break
		}
	}
	return time.Time{}
}

func (c *Yunost) confirm(ctx context.Context, path, id, opponent string, day, now time.Time, rules *robotstxt.Group, stats *collector.Stats) (collector.Event, bool) {
	if rules != nil && !rules.Test(path) {
		stats.PagesBlocked++
		return collector.Event{}, false
	}
	cardURL := yunostMatchOrigin + path
	body, err := c.client.Get(ctx, cardURL)
	if err != nil {
		stats.DetailsFailed++
		return collector.Event{}, false
	}
	root, err := html.Parse(bytes.NewReader(body))
	if err != nil {
		stats.DetailsFailed++
		return collector.Event{}, false
	}
	header := findClass(root, "game-header")
	start := yunostConfirmedStart(header, opponent, day)
	if !inStageWindow(start, now, stats) {
		return collector.Event{}, false
	}
	event := collector.Event{
		ExternalID: id, Slug: c.slug + "-" + id, Title: "Юность — " + opponent, SourceURL: cardURL,
		CategoryAlias: "sport", VenueName: chizhovkaVenue, Address: "ул. Ташкентская, 19", StartsAt: start,
	}
	return c.observed(event, chizhovkaVenue, now), true
}

func yunostConfirmedStart(header *html.Node, opponent string, day time.Time) time.Time {
	if header == nil || !strings.HasPrefix(nodeText(findClass(header, "game-header-number")), "Betera-Экстралига,") ||
		nodeText(findClass(header, "game-header-place")) != "Чижовка-Арена, г. Минск" {
		return time.Time{}
	}
	home, away := opposingTeams(header, "game-header-team-name")
	date := yunostDate.FindStringSubmatch(nodeText(findClass(header, "game-header-info-date")))
	if home != "Юность" || away != opponent || len(date) != 5 || date[3] != day.Format("2006") {
		return time.Time{}
	}
	clock := nodeText(findClass(header, "game-header-info-time"))
	start := stageStart(day, date[1], date[2], date[4], clock)
	if start.Day() != day.Day() {
		return time.Time{}
	}
	return start
}

func opposingTeams(root *html.Node, class string) (string, string) {
	var teams []string
	for node := range root.Descendants() {
		if hasClass(node, class) {
			teams = append(teams, nodeText(node))
		}
	}
	if len(teams) != 2 {
		return "", ""
	}
	return teams[0], teams[1]
}
