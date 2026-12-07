package directvenue

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"time"

	"afisha/internal/collector"

	"golang.org/x/net/html"
)

// The producer lists day and month without a year. This venue card identifies the 2026 edition.
const snowWhiteArenaTicket = "https://minskarena.by/event.html?id=277"

type Plushenko struct {
	listingSource
	location *time.Location
}

func NewPlushenko(name, city, agent string, client sourceClient, location *time.Location) *Plushenko {
	return &Plushenko{listingSource: listingSource{
		slug: "plushenko-minsk", name: name, city: city, origin: "https://plushenko.show",
		path: "/afisha/belosnezhka.html", agent: agent, client: client,
	}, location: location}
}

func (c *Plushenko) Collect(ctx context.Context) (collector.Result, error) {
	return c.collect(ctx, time.Now())
}

func (c *Plushenko) collect(ctx context.Context, now time.Time) (collector.Result, error) {
	var result collector.Result
	edition := time.Date(2026, time.December, 1, 0, 0, 0, 0, c.location)
	if !now.Before(edition.AddDate(0, 1, 0)) {
		result.AllowEmpty = true
		return result, nil
	}
	body, err := c.load(ctx, &result.Stats)
	if err != nil {
		return result, err
	}
	root, err := html.Parse(bytes.NewReader(body))
	if err != nil {
		return result, err
	}
	list := findClass(root, "schedule__list")
	if list == nil {
		return result, fmt.Errorf("не найдено расписание шоу «Белоснежка»")
	}
	updates := sessionUpdates{}
	minskRows := 0
	for row := range list.ChildNodes() {
		if !hasClass(row, "schedule__card") {
			continue
		}
		city, venue := plushenkoLocations(row)
		if !strings.EqualFold(city, c.city) {
			continue
		}
		minskRows++
		c.readSession(row, venue, edition, now, &result, updates)
	}
	if minskRows == 0 {
		return result, fmt.Errorf("не найдены минские строки в расписании шоу «Белоснежка»")
	}
	discardConflicts(&result)
	result.AllowEmpty = len(result.Events) == 0 && result.Stats.Broken == 0
	return result, nil
}

func plushenkoLocations(row *html.Node) (string, string) {
	var locations []string
	for node := range row.Descendants() {
		if hasClass(node, "schedule__card-location") {
			locations = append(locations, nodeText(node))
		}
	}
	if len(locations) == 2 {
		return locations[0], locations[1]
	}
	return "", ""
}

func (c *Plushenko) readSession(row *html.Node, venue string, edition, now time.Time, result *collector.Result, updates sessionUpdates) {
	date := nodeText(findClass(row, "schedule__card-date"))
	day, month, _ := strings.Cut(date, " ")
	start := localCalendarStart(edition, day, month, nodeText(findClass(row, "schedule__card-time")))
	ticket := attribute(findElement(row, "a"), "href")
	if start.IsZero() || ticket != snowWhiteArenaTicket || !strings.EqualFold(venue, "Минск-Арена") {
		result.Stats.Broken++
		return
	}
	if start.Before(now) {
		result.Stats.Past++
		return
	}
	id := "277-" + start.Format("200601021504")
	event := collector.Event{ExternalID: id, Slug: c.slug + "-" + id, Title: "Белоснежка",
		SourceURL: c.origin + c.path + "#schedule", TicketURL: ticket, CategoryAlias: "theatre",
		VenueName: "Минск-Арена", Address: "пр. Победителей, 111", StartsAt: start}
	event = c.observed(event, event.VenueName, now)
	event.Observation.DisplayedDate = date
	updates.add(result, event)
}
