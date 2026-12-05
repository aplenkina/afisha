package directvenue

import (
	"bytes"
	"context"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"afisha/internal/collector"

	"golang.org/x/net/html"
)

const hockeyVenue = "МКСК Минск-Арена"

var (
	hockeyMatchID = regexp.MustCompile(`^/matches/([0-9]{1,20})/$`)
	hockeyDate    = regexp.MustCompile(`^([0-9]{1,2}) ([а-яё]+), ([0-9]{4}) ([0-9]{2}:[0-9]{2})$`)
)

type HockeyCalendar struct {
	listingSource
	location *time.Location
}

func NewHockeyCalendar(name, city, agent string, client sourceClient, location *time.Location) *HockeyCalendar {
	return &HockeyCalendar{listingSource: listingSource{
		slug: "hcdinamo-minsk", name: name, city: city, origin: "https://hcdinamo.by", path: "/matches/", agent: agent, client: client,
	}, location: location}
}

func (c *HockeyCalendar) Collect(ctx context.Context) (collector.Result, error) {
	var result collector.Result
	body, err := c.load(ctx, &result.Stats)
	if err != nil {
		return result, err
	}
	return c.parse(body, time.Now().In(c.location), result)
}

func (c *HockeyCalendar) parse(body []byte, now time.Time, result collector.Result) (collector.Result, error) {
	root, err := html.Parse(bytes.NewReader(body))
	if err != nil {
		return result, err
	}
	var calendar *html.Node
	for node := range root.Descendants() {
		if attribute(node, "id") == "tab_cal" {
			calendar = findClass(node, "matches_tab")
			break
		}
	}
	month := russianCalendarMonth(nodeText(findElement(findClass(root, "dates_nav"), "span")), c.location)
	if calendar == nil || month.IsZero() {
		return result, fmt.Errorf("не найдены месяц или таблица календаря матчей")
	}
	if month.Year() != now.In(c.location).Year() || month.Month() != now.In(c.location).Month() {
		return result, fmt.Errorf("официальный календарь возвращает не текущий месяц")
	}
	until := month.AddDate(0, 1, 0)

	updates := sessionUpdates{}
	listed := 0
	for card := range calendar.Descendants() {
		if !hasClass(card, "drop_body") || !hasClass(card, "event") {
			continue
		}
		listed++
		place := nodeText(findClass(card, "place"))
		if place == "" {
			result.Stats.Broken++
			continue
		}
		if place != "Минск-Арена" {
			continue
		}
		start := c.startTime(nodeText(findElement(card, "time")))
		switch {
		case start.IsZero() || start.Month() != month.Month() || start.Year() != month.Year():
			result.Stats.Broken++
		case start.Before(now):
			result.Stats.Past++
		case start.Before(until):
			event, ok := c.match(card, start, now)
			if !ok {
				result.Stats.Broken++
				continue
			}
			updates.add(&result, event)
		}
	}
	if listed == 0 {
		return result, fmt.Errorf("в календаре клуба не найдены карточки матчей")
	}
	discardConflicts(&result)
	result.AllowEmpty = len(result.Events) == 0 && result.Stats.Broken == 0
	if len(result.Events) > 0 && result.Stats.Broken == 0 {
		result.Coverage = &collector.ScheduleCoverage{CheckedAt: now, From: now, Until: until}
	}
	return result, nil
}

func (c *HockeyCalendar) startTime(label string) time.Time {
	fields := hockeyDate.FindStringSubmatch(strings.ToLower(label))
	if len(fields) != 5 {
		return time.Time{}
	}
	month := russianGenitiveMonth[fields[2]]
	if month == 0 {
		return time.Time{}
	}
	day, _ := strconv.Atoi(fields[1])
	value := fmt.Sprintf("%s-%02d-%02d %s", fields[3], month, day, fields[4])
	start, err := time.ParseInLocation("2006-01-02 15:04", value, c.location)
	if err != nil {
		return time.Time{}
	}
	return start
}

func (c *HockeyCalendar) match(card *html.Node, start, now time.Time) (collector.Event, bool) {
	path := sourcePath(c.origin, attribute(findClass(card, "score_a"), "href"))
	id := hockeyMatchID.FindStringSubmatch(path)
	if len(id) != 2 {
		return collector.Event{}, false
	}
	var teams []string
	for node := range card.Descendants() {
		if hasClass(node, "club_name") {
			teams = append(teams, nodeText(findElement(node, "span")))
		}
	}
	if len(teams) != 2 || teams[0] != "Динамо-Минск" || teams[1] == "" {
		return collector.Event{}, false
	}
	event := collector.Event{
		ExternalID: id[1], Slug: c.slug + "-" + id[1], Title: strings.Join(teams, " — "),
		SourceURL: c.origin + path, TicketURL: c.ticketLink(card, id[1]), CategoryAlias: "sport",
		VenueName: hockeyVenue, Address: "пр. Победителей, 111", StartsAt: start,
	}
	return c.observed(event, hockeyVenue, now), true
}

func (c *HockeyCalendar) ticketLink(card *html.Node, matchID string) string {
	for node := range card.Descendants() {
		if node.Type != html.ElementNode || node.Data != "a" {
			continue
		}
		path := sourcePath(c.origin, attribute(node, "href"))
		link, err := url.Parse(path)
		if err == nil && link.Path == "/tickets/" && link.Query().Get("match") == matchID {
			return c.origin + path
		}
	}
	return ""
}
