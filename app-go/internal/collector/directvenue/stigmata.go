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
	"afisha/internal/collector/jsonld"

	"golang.org/x/net/html"
)

const stigmataTicketOrigin = "https://bezkassira.by"

var (
	stigmataTourDate   = regexp.MustCompile(`^([0-9]{1,2}) ([а-яё]+) (20[0-9]{2})$`)
	stigmataTicketPath = regexp.MustCompile(`^/[a-z0-9-]+-([1-9][0-9]{0,17})/$`)
)

type Stigmata struct {
	listingSource
	location *time.Location
}

func NewStigmata(name, city, agent string, client sourceClient, location *time.Location) *Stigmata {
	return &Stigmata{listingSource: listingSource{
		slug: "stigmata-tour-minsk", name: name, city: city, origin: "https://stigmata.ru",
		path: "/", agent: agent, client: client,
	}, location: location}
}

func (c *Stigmata) Collect(ctx context.Context) (collector.Result, error) {
	return c.collect(ctx, time.Now())
}

func (c *Stigmata) collect(ctx context.Context, now time.Time) (collector.Result, error) {
	var result collector.Result
	body, err := c.load(ctx, &result.Stats)
	if err != nil {
		return result, err
	}
	root, err := html.Parse(bytes.NewReader(body))
	if err != nil {
		return result, err
	}
	updates := sessionUpdates{}
	cards := 0
	for card := range root.Descendants() {
		if !hasClass(card, "concert-card") {
			continue
		}
		cards++
		if strings.EqualFold(nodeText(findClass(card, "concert-card__city")), c.city) {
			c.readTourStop(ctx, card, now, &result, updates)
		}
	}
	if cards == 0 {
		return result, fmt.Errorf("не найдены концерты в официальной афише Stigmata")
	}
	discardConflicts(&result)
	result.AllowEmpty = len(result.Events) == 0 && result.Stats.Broken+result.Stats.DetailsFailed == 0
	return result, nil
}

func (c *Stigmata) readTourStop(ctx context.Context, card *html.Node, now time.Time, result *collector.Result, updates sessionUpdates) {
	date := stigmataTourDate.FindStringSubmatch(nodeText(findClass(card, "concert-card__date")))
	venue := nodeText(findClass(card, "concert-card__venue"))
	ticket := attribute(findClass(card, "button--tickets"), "href")
	path := sourcePath(stigmataTicketOrigin, ticket)
	activity := stigmataTicketPath.FindStringSubmatch(path)
	if date == nil || venue == "" || activity == nil || ticket != stigmataTicketOrigin+path {
		result.Stats.Broken++
		return
	}
	year, _ := strconv.Atoi(date[3])
	month := russianGenitiveMonth[date[2]]
	day := localCalendarStart(time.Date(year, month, 1, 0, 0, 0, 0, c.location), date[1], date[2], "00:00")
	if day.IsZero() {
		result.Stats.Broken++
		return
	}
	if !day.AddDate(0, 0, 1).After(now) {
		result.Stats.Past++
		return
	}
	seller := listingSource{origin: stigmataTicketOrigin, path: path, client: c.client, agent: c.agent}
	page, err := seller.load(ctx, &result.Stats)
	if err != nil {
		result.Stats.DetailsFailed++
		return
	}
	event, status, err := jsonld.ParseLinkedTicket(page, ticket)
	if err != nil || event.StartsAt.In(c.location).Format(time.DateOnly) != day.Format(time.DateOnly) ||
		len(event.CityHints) == 0 || !strings.EqualFold(event.CityHints[0], c.city) ||
		!strings.EqualFold(event.Title, "Stigmata") || !strings.EqualFold(venue, event.VenueName) || event.Address == "" {
		result.Stats.Broken++
		return
	}
	if event.StartsAt.Before(now) {
		result.Stats.Past++
		return
	}
	event.ExternalID = activity[1]
	event.Slug = c.slug + "-" + event.ExternalID
	event.SourceURL = c.origin + "/#concerts"
	event.CategoryAlias = "concert"
	event.ImageURL = ""
	event = c.observed(event, event.VenueName, now)
	event.Observation.Status = status
	event.Observation.StatusURL = ticket
	event.Observation.BezKassiraActivityID = activity[1]
	event.Observation.PriceMin = event.PriceMin
	event.Observation.PriceMax = event.PriceMax
	updates.add(result, event)
}
