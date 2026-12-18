package directvenue

import (
	"bytes"
	"context"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"afisha/internal/collector"
	"afisha/internal/collector/jsonld"

	"golang.org/x/net/html"
)

var (
	unionPeriod      = regexp.MustCompile(`(?i)^([0-9]{1,2}) ([а-яё]+) ([0-9]{4})(?: года?)?(?:\s*[-–—]\s*([0-9]{1,2}) ([а-яё]+) ([0-9]{4})(?: года?)?)?$`)
	unionPrefix      = regexp.MustCompile(`^театрализ(?:ованное|ированное) представление для всей семьи\s*`)
	unionPunctuation = regexp.MustCompile(`[^\pL\pN]+`)
)

type unionSeries struct {
	title, path string
	first, last time.Time
	clocks      []string
	details     *html.Node
}

func unionLastDay(body []byte, first time.Time) time.Time {
	root, err := html.Parse(bytes.NewReader(body))
	if err != nil {
		return time.Time{}
	}
	date := nodeText(findElement(findClass(root, "event-header"), "dt"))
	parts := unionPeriod.FindStringSubmatch(date)
	if parts == nil || !russianCalendarDate(parts[1], parts[2], parts[3], first.Location()).Equal(first) {
		return time.Time{}
	}
	if parts[4] == "" {
		return first
	}
	last := russianCalendarDate(parts[4], parts[5], parts[6], first.Location())
	if last.Before(first) {
		return time.Time{}
	}
	return last
}

func unionKey(value string) string {
	value = strings.ReplaceAll(strings.ToLower(strings.Join(strings.Fields(value), " ")), "ё", "е")
	return unionPunctuation.ReplaceAllString(unionPrefix.ReplaceAllString(value, ""), "")
}

func (s unionSeries) matches(e collector.Event, city string) bool {
	venue := unionKey(e.VenueName)
	sameCity := slices.ContainsFunc(e.CityHints, func(hint string) bool {
		return strings.EqualFold(strings.TrimSpace(hint), city)
	})
	return sameCity && unionKey(e.Title) == unionKey(s.title) &&
		(venue == "дкпрофсоюзов" || venue == "дворецкультурыпрофсоюзов" || venue == "республиканскийдворецкультурыпрофсоюзов")
}

func (c *UnionPalace) readSeries(ctx context.Context, series unionSeries, now time.Time, result *collector.Result, updates sessionUpdates) {
	confirmed := make(map[time.Time]string)
	for _, provider := range []unionProvider{
		{"https://ticketpro.by", "/ru/bilety-v-teatr", ticketProEventPath},
		{"https://bezkassira.by", "/events/teatry-minsk/", bezKassiraEventPath},
	} {
		c.confirmSeries(ctx, provider, series, now, confirmed, &result.Stats)
	}
	if len(confirmed) == 0 {
		result.Stats.Broken++
		return
	}
	for _, start := range slices.SortedFunc(maps.Keys(confirmed), time.Time.Compare) {
		link := confirmed[start]
		event := c.makeEvent(series.title, series.path, start, len(series.clocks), series.details)
		if !start.Before(series.first.AddDate(0, 0, 1)) {
			event.ExternalID = sessionHash(series.path + "|" + start.Format(time.RFC3339))
			event.Slug = c.slug + "-" + event.ExternalID
		}
		event.TicketURL = link
		event = c.observed(event, unionPalaceVenue, now)
		event.Observation.PriceMin, event.Observation.PriceMax = event.PriceMin, event.PriceMax
		event.Observation.StatusURL = link
		updates.add(result, event)
	}
}

type unionProvider struct {
	origin, path string
	links        *regexp.Regexp
}

func (c *UnionPalace) confirmSeries(ctx context.Context, provider unionProvider, series unionSeries, now time.Time, confirmed map[time.Time]string, stats *collector.Stats) {
	page := c.listingSource
	page.origin, page.path = provider.origin, provider.path
	rules, err := page.client.Robots(ctx, page.origin, page.agent)
	if err != nil {
		stats.DetailsFailed++
		return
	}
	body, err := page.loadWithRules(ctx, stats, rules)
	if err != nil {
		return
	}
	for _, path := range unionTicketPaths(body, page.origin, series.title, provider.links) {
		page.path = path
		body, err := page.loadWithRules(ctx, stats, rules)
		if err != nil {
			continue
		}
		link := page.origin + path
		for _, date := range c.ticketTimes(body, link, series, stats) {
			start := date.In(c.location)
			if start.Before(now) || start.Before(series.first) || !start.Before(series.last.AddDate(0, 0, 1)) {
				continue
			}
			if !slices.ContainsFunc(series.clocks, func(clock string) bool { return strings.TrimSpace(clock) == start.Format("15:04") }) {
				stats.Broken++
				continue
			}
			if confirmed[start] == "" {
				confirmed[start] = link
			}
		}
	}
}

func (c *UnionPalace) ticketTimes(body []byte, link string, series unionSeries, stats *collector.Stats) []time.Time {
	if strings.HasPrefix(link, "https://ticketpro.by/") {
		events, parsed := jsonld.Parse(body, series.first, jsonld.Config{Categories: map[string]string{"ru": "culture"}})
		stats.Broken += parsed.Broken
		var dates []time.Time
		for _, event := range events {
			if series.matches(event, c.city) {
				dates = append(dates, event.StartsAt)
			}
		}
		return dates
	}
	event, status, err := jsonld.ParseLinkedTicket(body, link)
	if err != nil {
		stats.Broken++
		return nil
	}
	if !series.matches(event, c.city) || status != collector.ObservedScheduled {
		return nil
	}
	return unionBezTimes(body, event.StartsAt, c.location, stats)
}

func unionTicketPaths(body []byte, origin, title string, pattern *regexp.Regexp) []string {
	root, err := html.Parse(bytes.NewReader(body))
	if err != nil {
		return nil
	}
	var paths []string
	key := unionKey(title)
	for link := range root.Descendants() {
		if link.Data != "a" {
			continue
		}
		path := sourcePath(origin, attribute(link, "href"))
		if !pattern.MatchString(path) || slices.Contains(paths, path) {
			continue
		}
		if unionKey(nodeText(link)) == key || unionKey(attribute(findElement(link, "img"), "alt")) == key {
			paths = append(paths, path)
		}
	}
	return paths
}

func unionBezTimes(body []byte, fallback time.Time, loc *time.Location, stats *collector.Stats) []time.Time {
	root, err := html.Parse(bytes.NewReader(body))
	if err != nil {
		stats.Broken++
		return nil
	}
	calendar := findClass(root, "tickets-calendar")
	if calendar == nil {
		return []time.Time{fallback}
	}
	var dates []time.Time
	for slot := range calendar.Descendants() {
		if !hasClass(slot, "btn-activity") {
			continue
		}
		seconds, err := strconv.ParseInt(attribute(slot, "data-id"), 10, 64)
		start := time.Unix(seconds, 0).In(loc)
		if err != nil || start.Format("15:04") != nodeText(slot) {
			stats.Broken++
			continue
		}
		dates = append(dates, start)
	}
	return dates
}
