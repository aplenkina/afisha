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

const ezhaOrigin = "https://vulitsaezha.by"

var (
	ezhaSeason = regexp.MustCompile(`(?i)^сезон (20[0-9]{2})$`)
	ezhaHours  = regexp.MustCompile(`(?i)^([0-9]{1,2})[-–]([0-9]{1,2}) ([а-яё]+) ([0-9]{2}:[0-9]{2})[-–]([0-9]{2}:[0-9]{2})$`)
)

type VulitsaEzha struct {
	listingSource
	location *time.Location
}

func NewVulitsaEzha(name, city, agent string, client sourceClient, location *time.Location) *VulitsaEzha {
	return &VulitsaEzha{listingSource: listingSource{
		slug: "vulitsa-ezha-minsk", name: name, city: city, origin: ezhaOrigin,
		path: "/", agent: agent, client: client,
	}, location: location}
}

func (c *VulitsaEzha) Collect(ctx context.Context) (collector.Result, error) {
	var result collector.Result
	body, err := c.load(ctx, &result.Stats)
	if err != nil {
		return result, err
	}
	return c.parse(body, time.Now(), result)
}

func (c *VulitsaEzha) parse(body []byte, now time.Time, result collector.Result) (collector.Result, error) {
	root, err := html.Parse(bytes.NewReader(body))
	if err != nil {
		return result, err
	}
	var year int
	var ticket string
	for node := range root.Descendants() {
		if node.Type != html.ElementNode || node.Data != "a" {
			continue
		}
		href := sourcePath(c.origin, attribute(node, "href"))
		switch href {
		case "/photos":
			if season := ezhaSeason.FindStringSubmatch(nodeText(node)); season != nil {
				newYear, _ := strconv.Atoi(season[1])
				if year != 0 && year != newYear {
					return result, fmt.Errorf("противоречивые годы сезона VULITSA EZHA")
				}
				year = newYear
			}
		case "/tickets":
			ticket = c.origin + href
		}
	}

	var hours []string
	for record := range root.Descendants() {
		if !hasClass(record, "t-rec") {
			continue
		}
		venue, dates := ezhaRecord(record)
		if !venue || dates == nil {
			continue
		}
		if hours != nil && hours[0] != dates[0] {
			return result, fmt.Errorf("противоречивые даты VULITSA EZHA во Дворце искусства")
		}
		hours = dates
	}
	if year == 0 || hours == nil || ticket == "" {
		return result, fmt.Errorf("не подтверждены сезон, часы или билетная ссылка VULITSA EZHA")
	}
	return c.addPalaceDays(result, year, hours, ticket, now)
}

func ezhaRecord(record *html.Node) (bool, []string) {
	venue := false
	var hours []string
	for node := range record.Descendants() {
		if !hasClass(node, "tn-atom") {
			continue
		}
		raw := concertBlockText(node)
		if strings.EqualFold(raw, "дворец искусства") {
			venue = true
		}
		if dates := ezhaHours.FindStringSubmatch(raw); dates != nil {
			if hours != nil && hours[0] != dates[0] {
				return false, nil
			}
			hours = dates
		}
	}
	return venue, hours
}

func (c *VulitsaEzha) addPalaceDays(result collector.Result, year int, hours []string, ticket string, now time.Time) (collector.Result, error) {
	month := time.Date(year, russianGenitiveMonth[strings.ToLower(hours[3])], 1, 0, 0, 0, 0, c.location)
	first := localCalendarStart(month, hours[1], hours[3], hours[4])
	last := localCalendarStart(month, hours[2], hours[3], hours[4])
	firstEnd := localCalendarStart(month, hours[1], hours[3], hours[5])
	if first.IsZero() || last.Before(first) || !firstEnd.After(first) {
		return result, fmt.Errorf("некорректный диапазон дат или часов VULITSA EZHA")
	}
	duration := firstEnd.Sub(first)
	for start := first; !start.After(last); start = start.AddDate(0, 0, 1) {
		end := start.Add(duration)
		if !end.After(now) {
			result.Stats.Past++
			continue
		}
		id := "palace-" + start.Format("20060102")
		event := collector.Event{ExternalID: id, Slug: c.slug + "-" + id, Title: "Vulitsa Ezha",
			SourceURL: c.origin + c.path, TicketURL: ticket, CategoryAlias: "culture",
			VenueName: "Дворец искусства", Address: "ул. Козлова, 3", StartsAt: start, EndsAt: &end}
		result.Events = append(result.Events, c.observed(event, event.VenueName, now))
	}
	result.AllowEmpty = len(result.Events) == 0
	return result, nil
}
