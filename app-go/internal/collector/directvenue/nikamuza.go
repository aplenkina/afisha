package directvenue

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"time"

	"afisha/internal/collector"
	"afisha/internal/collector/jsonld"

	"golang.org/x/net/html"
)

const nikamuzaTicketOrigin = "https://ticketpro.by"

type Nikamuza struct {
	listingSource
	location *time.Location
}

func NewNikamuza(name, city, agent string, client sourceClient, location *time.Location) *Nikamuza {
	return &Nikamuza{listingSource: listingSource{
		slug: "nikamuza-minsk", name: name, city: city, origin: "https://nikamuza.by",
		path: "/concerts", agent: agent, client: client,
	}, location: location}
}

func (c *Nikamuza) Collect(ctx context.Context) (collector.Result, error) {
	return c.collect(ctx, time.Now())
}

func (c *Nikamuza) collect(ctx context.Context, now time.Time) (collector.Result, error) {
	var result collector.Result
	body, err := c.load(ctx, &result.Stats)
	if err != nil {
		return result, err
	}
	root, err := html.Parse(bytes.NewReader(body))
	if err != nil {
		return result, err
	}
	dates := 0
	updates := sessionUpdates{}
	now = now.In(c.location)
	for block := range root.Descendants() {
		if block.Data != "section" {
			continue
		}
		list := findClass(block, "rmm-list")
		if list == nil {
			continue
		}
		title := nodeText(findElement(block, "h2"))
		for row := range list.ChildNodes() {
			if !hasClass(row, "rmm-row") {
				continue
			}
			dates++
			c.readTourStop(ctx, row, title, now, &result, updates)
		}
	}
	if dates == 0 {
		return result, fmt.Errorf("не найдены даты в расписании NIKAMUZA")
	}
	discardConflicts(&result)
	result.AllowEmpty = len(result.Events) == 0 && result.Stats.Broken+result.Stats.DetailsFailed == 0
	return result, nil
}

func (c *Nikamuza) readTourStop(ctx context.Context, row *html.Node, title string, now time.Time, result *collector.Result, updates sessionUpdates) {
	city := nodeText(findClass(row, "rmm-city"))
	if city == "" {
		result.Stats.Broken++
		return
	}
	if !strings.EqualFold(city, c.city) {
		return
	}
	date := attribute(findElement(row, "time"), "datetime")
	day, err := time.ParseInLocation(time.DateOnly, date, c.location)
	if err != nil || title == "" {
		result.Stats.Broken++
		return
	}
	if !day.AddDate(0, 0, 1).After(now) {
		result.Stats.Past++
		return
	}
	ticket := ticketProEventURL(row)
	path := sourcePath(nikamuzaTicketOrigin, ticket)
	if !ticketProEventPath.MatchString(path) {
		result.Stats.Broken++
		return
	}
	seller := listingSource{origin: nikamuzaTicketOrigin, path: path, client: c.client, agent: c.agent}
	page, err := seller.load(ctx, &result.Stats)
	if err != nil {
		result.Stats.DetailsFailed++
		return
	}
	event, status, err := jsonld.ParseLinkedTicket(page, ticket)
	if err != nil || event.StartsAt.In(c.location).Format(time.DateOnly) != date ||
		event.VenueName == "" || event.Address == "" || len(event.CityHints) == 0 || !strings.EqualFold(event.CityHints[0], city) {
		result.Stats.Broken++
		return
	}
	if event.StartsAt.Before(now) {
		result.Stats.Past++
		return
	}

	event.ExternalID = sessionHash(path)
	event.Slug = c.slug + "-" + event.ExternalID
	sellerTitle := event.Title
	event.Title = title
	event.SourceURL = c.origin + c.path
	event.CategoryAlias = "concert"
	event.ImageURL = ""
	event = c.observed(event, event.VenueName, now)
	event.Observation.Status = status
	event.Observation.StatusURL = ticket
	event.Observation.DisplayedTitle = sellerTitle
	event.Observation.PriceMin = event.PriceMin
	event.Observation.PriceMax = event.PriceMax
	updates.add(result, event)
}
