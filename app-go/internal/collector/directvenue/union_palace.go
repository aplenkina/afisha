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

	"golang.org/x/net/html"
)

const unionPalaceVenue = "Дворец Культуры профсоюзов"

var (
	unionPath       = regexp.MustCompile(`^/afisha/(?:[a-z0-9_-]|%[0-9A-Fa-f]{2})+/$`)
	unionDate       = regexp.MustCompile(`(?i)^([0-9]{1,2}) ([а-яё]+) ([0-9]{4}) в (.+)$`)
	unionPrice      = regexp.MustCompile(`^цена билета: ([0-9]+\.[0-9]{2}(?:\s*[-–,]\s*[0-9]+\.[0-9]{2})*) руб\.$`)
	unionPriceValue = regexp.MustCompile(`[0-9]+\.[0-9]{2}`)
)

type UnionPalace struct {
	listingSource
	location *time.Location
}

func NewUnionPalace(name, city, agent string, client sourceClient, location *time.Location) *UnionPalace {
	return &UnionPalace{listingSource: listingSource{
		slug: "rdkp-minsk", name: name, city: city, origin: "https://rdkp.by",
		path: "/afisha/", agent: agent, client: client,
	}, location: location}
}

func (c *UnionPalace) Collect(ctx context.Context) (collector.Result, error) {
	var result collector.Result
	body, err := c.load(ctx, &result.Stats)
	if err != nil {
		return result, err
	}
	return c.parse(ctx, body, time.Now(), result)
}

func (c *UnionPalace) parse(ctx context.Context, body []byte, now time.Time, result collector.Result) (collector.Result, error) {
	root, err := html.Parse(bytes.NewReader(body))
	if err != nil {
		return result, err
	}
	calendar := findClass(root, "js-card-list")
	if calendar == nil {
		return result, fmt.Errorf("не найдена афиша Дворца культуры профсоюзов")
	}
	now = now.In(c.location)
	updates := sessionUpdates{}
	for card := range calendar.Descendants() {
		if card.Data == "a" && hasClass(card, "card") {
			c.readCard(ctx, card, now, &result, updates)
		}
	}
	discardConflicts(&result)
	if result.Stats.Broken == 0 && result.Stats.PagesFailed == 0 && result.Stats.PagesBlocked == 0 && result.Stats.DetailsFailed == 0 {
		result.AllowEmpty = len(result.Events) == 0
		if len(result.Events) > 0 {
			result.Coverage = &collector.ScheduleCoverage{CheckedAt: now, From: now, Until: now.AddDate(0, 0, stageWindowDays)}
		}
	}
	return result, nil
}

func (c *UnionPalace) readCard(ctx context.Context, card *html.Node, now time.Time, result *collector.Result, updates sessionUpdates) {
	title := nodeText(findClass(card, "card-title"))
	path := sourcePath(c.origin, attribute(card, "href"))
	details := findClass(card, "card-details")
	date := unionDate.FindStringSubmatch(nodeText(findElement(details, "p")))
	if title == "" || !unionPath.MatchString(path) || len(date) != 5 {
		result.Stats.Broken++
		return
	}
	first := russianCalendarDate(date[1], date[2], date[3], c.location)
	if first.IsZero() {
		result.Stats.Broken++
		return
	}
	if !first.Before(now.AddDate(0, 0, stageWindowDays)) {
		return
	}
	page := c.listingSource
	page.path = path
	body, err := page.load(ctx, &result.Stats)
	if err != nil {
		return
	}
	last := unionLastDay(body, first)
	if last.IsZero() {
		result.Stats.Broken++
		return
	}
	clocks := strings.Split(date[4], ",")
	if last.After(first) {
		if last.AddDate(0, 0, 1).After(now) {
			c.readSeries(ctx, unionSeries{title, path, first, last, clocks, details}, now, result, updates)
		}
		return
	}
	for _, slot := range clocks {
		clock, until, rangeFound := strings.Cut(strings.TrimSpace(slot), "-")
		start := localCalendarStart(first, date[1], date[2], strings.TrimSpace(clock))
		if !inStageWindow(start, now, &result.Stats) {
			continue
		}
		event := c.makeEvent(title, path, start, len(clocks), details)
		if rangeFound {
			end := localCalendarStart(first, date[1], date[2], strings.TrimSpace(until))
			if !end.After(start) {
				result.Stats.Broken++
				continue
			}
			event.EndsAt = &end
		}
		event = c.observed(event, unionPalaceVenue, now)
		event.Observation.PriceMin = event.PriceMin
		event.Observation.PriceMax = event.PriceMax
		updates.add(result, event)
	}
}

func (c *UnionPalace) makeEvent(title, path string, start time.Time, count int, details *html.Node) collector.Event {
	identity := path
	if count > 1 {
		identity += "|" + start.Format("15:04")
	}
	id := sessionHash(identity)
	event := collector.Event{
		ExternalID: id, Slug: c.slug + "-" + id, Title: title,
		SourceURL: c.origin + path, CategoryAlias: palaceCategory(title), VenueName: unionPalaceVenue,
		Address: "пр-т Независимости, 25", StartsAt: start,
	}
	event.PriceMin, event.PriceMax = unionPriceRange(details)
	return event
}

func unionPriceRange(details *html.Node) (*string, *string) {
	for paragraph := range details.ChildNodes() {
		if paragraph.Type != html.ElementNode || paragraph.Data != "p" {
			continue
		}
		text := unionPrice.FindStringSubmatch(nodeText(paragraph))
		if len(text) != 2 {
			continue
		}
		values := unionPriceValue.FindAllString(text[1], -1)
		lowest, highest := values[0], values[0]
		minimum, _ := strconv.ParseFloat(lowest, 64)
		maximum := minimum
		for _, price := range values[1:] {
			value, _ := strconv.ParseFloat(price, 64)
			if value < minimum {
				lowest, minimum = price, value
			}
			if value > maximum {
				highest, maximum = price, value
			}
		}
		return &lowest, &highest
	}
	return nil, nil
}

func palaceCategory(title string) string {
	text := strings.ToLower(title)
	switch {
	case strings.Contains(text, "концерт"):
		return "concert"
	case strings.HasPrefix(text, "спектакль"):
		return "theatre"
	}
	return "culture"
}
