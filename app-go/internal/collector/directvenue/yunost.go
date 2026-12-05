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

const chizhovkaVenue = "МКСРК «Чижовка-Арена»"

var (
	yunostMatchPath = regexp.MustCompile(`^/gamecenter/([0-9]{1,18})/$`)
	yunostDate      = regexp.MustCompile(`(?i)^([0-9]{1,2}) ([а-яё]+) ([0-9]{4}), ([а-яё]+)$`)
)

type Yunost struct {
	listingSource
	location *time.Location
}

func NewYunost(name, city, agent string, client sourceClient, location *time.Location) *Yunost {
	return &Yunost{listingSource: listingSource{
		slug: "yunost-minsk", name: name, city: city, origin: "https://hockey.by",
		path: "/calendar/", agent: agent, client: client,
	}, location: location}
}

func (c *Yunost) Collect(ctx context.Context) (collector.Result, error) {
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

func (c *Yunost) parse(ctx context.Context, body []byte, now time.Time, rules *robotstxt.Group, result collector.Result) (collector.Result, error) {
	root, err := html.Parse(bytes.NewReader(body))
	if err != nil {
		return result, err
	}
	calendar := findClass(root, "slick-new-schedule")
	if calendar == nil || findClass(calendar, "hsc-item") == nil {
		return result, fmt.Errorf("не найдены ближайшие матчи в календаре Федерации хоккея")
	}
	now = now.In(c.location)
	updates := sessionUpdates{}
	checked := map[string]bool{}
	for card := range calendar.Descendants() {
		if !hasClass(card, "hsc-item") || nodeText(findClass(card, "hsc-league")) != "Betera-Экстралига" {
			continue
		}
		home, away := opposingTeams(card, "hsc-team-name")
		clock := nodeText(findClass(card, "hsc-match-time"))
		if home != "Юность" || away == "" || clock == "" {
			continue
		}
		start, err := time.ParseInLocation("02.01.06 15:04", attribute(card, "data-time")+" "+clock, c.location)
		if err != nil {
			result.Stats.Broken++
			continue
		}
		if !inStageWindow(start, now, &result.Stats) {
			continue
		}
		path := sourcePath(c.origin, attribute(findClass(card, "hsc-link"), "href"))
		id := yunostMatchPath.FindStringSubmatch(path)
		if len(id) != 2 {
			result.Stats.Broken++
			continue
		}
		if checked[path] {
			continue
		}
		checked[path] = true
		if event, ok := c.confirm(ctx, path, id[1], away, start, now, rules, &result.Stats); ok {
			updates.add(&result, event)
		}
	}
	discardConflicts(&result)
	result.AllowEmpty = len(result.Events) == 0 && result.Stats.Broken == 0 &&
		result.Stats.DetailsFailed == 0 && result.Stats.PagesBlocked == 0
	return result, nil
}

func (c *Yunost) confirm(ctx context.Context, path, id, opponent string, start, now time.Time, rules *robotstxt.Group, stats *collector.Stats) (collector.Event, bool) {
	if rules != nil && !rules.Test(path) {
		stats.PagesBlocked++
		return collector.Event{}, false
	}
	cardURL := c.origin + path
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
	if !yunostConfirmed(header, opponent, start) {
		stats.Broken++
		return collector.Event{}, false
	}
	event := collector.Event{
		ExternalID: id, Slug: c.slug + "-" + id, Title: "Юность — " + opponent, SourceURL: cardURL,
		CategoryAlias: "sport", VenueName: chizhovkaVenue, Address: "ул. Ташкентская, 19", StartsAt: start,
	}
	return c.observed(event, chizhovkaVenue, now), true
}

func yunostConfirmed(header *html.Node, opponent string, start time.Time) bool {
	if header == nil || !strings.HasPrefix(nodeText(findClass(header, "game-header-number")), "Betera-Экстралига,") ||
		nodeText(findClass(header, "game-header-place")) != "Чижовка-Арена, г. Минск" {
		return false
	}
	home, away := opposingTeams(header, "game-header-team-name")
	if home != "Юность" || away != opponent {
		return false
	}
	date := yunostDate.FindStringSubmatch(nodeText(findClass(header, "game-header-info-date")))
	clock := nodeText(findClass(header, "game-header-info-time"))
	return len(date) == 5 && date[3] == start.Format("2006") && stageStart(start, date[1], date[2], date[4], clock).Equal(start)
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
