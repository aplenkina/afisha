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

var (
	lidaPost = regexp.MustCompile(`^mudotalida/[1-9][0-9]{0,17}$`)
	lidaDate = regexp.MustCompile(`(?i)минск\s*\|\s*375 place\s+([0-9]{1,2}) ([а-яё]+) (20[0-9]{2})\s+начало в ([0-9]{2}:[0-9]{2})`)
)

const lidaTicketOrigin = "https://ticketpro.by"

type Lida struct {
	listingSource
	location *time.Location
}

func NewLida(name, city, agent string, client sourceClient, location *time.Location) *Lida {
	return &Lida{listingSource: listingSource{
		slug: "lida-tour-minsk", name: name, city: city, origin: "https://t.me",
		path: "/s/mudotalida?q=375+PLACE", agent: agent, client: client,
	}, location: location}
}

func (c *Lida) Collect(ctx context.Context) (collector.Result, error) {
	return c.collect(ctx, time.Now())
}

func (c *Lida) collect(ctx context.Context, now time.Time) (collector.Result, error) {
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
	posts := 0
	for post := range root.Descendants() {
		id := attribute(post, "data-post")
		if !hasClass(post, "tgme_widget_message") || !lidaPost.MatchString(id) {
			continue
		}
		posts++
		if findClass(post, "tgme_widget_message_forwarded_from") != nil {
			continue
		}
		message := findClass(post, "tgme_widget_message_text")
		fields := lidaDate.FindStringSubmatch(concertBlockText(message))
		if fields != nil {
			c.readLidaSession(ctx, id, fields, ticketProEventURL(message), now, &result, updates)
		}
	}
	if posts == 0 {
		return result, fmt.Errorf("не найдены публикации официального канала LIDA")
	}
	discardConflicts(&result)
	result.AllowEmpty = len(result.Events) == 0 && result.Stats.Broken+result.Stats.DetailsFailed == 0
	return result, nil
}

func (c *Lida) readLidaSession(ctx context.Context, post string, fields []string, ticket string, now time.Time, result *collector.Result, updates sessionUpdates) {
	year, _ := strconv.Atoi(fields[3])
	month := russianGenitiveMonth[strings.ToLower(fields[2])]
	start := localCalendarStart(time.Date(year, month, 1, 0, 0, 0, 0, c.location), fields[1], fields[2], fields[4])
	if start.IsZero() {
		result.Stats.Broken++
		return
	}
	if start.Before(now) {
		result.Stats.Past++
		return
	}

	path := sourcePath(lidaTicketOrigin, ticket)
	if !ticketProEventPath.MatchString(path) {
		result.Stats.Broken++
		return
	}
	seller := listingSource{origin: lidaTicketOrigin, path: path, client: c.client, agent: c.agent}
	page, err := seller.load(ctx, &result.Stats)
	if err != nil {
		result.Stats.DetailsFailed++
		return
	}
	event, status, err := jsonld.ParseLinkedTicket(page, ticket)
	if err != nil || !event.StartsAt.Equal(start) || !strings.EqualFold(event.Title, "LIDA") ||
		len(event.CityHints) == 0 || !strings.EqualFold(event.CityHints[0], c.city) || event.Address == "" ||
		(!strings.EqualFold(event.VenueName, "Клуб 375") && !strings.EqualFold(event.VenueName, "375 Place")) {
		result.Stats.Broken++
		return
	}
	event.ExternalID = sessionHash(path)
	event.Slug = c.slug + "-" + event.ExternalID
	event.SourceURL = c.origin + "/" + post
	event.CategoryAlias = "concert"
	event.VenueName = "375 Place"
	event.ImageURL = ""
	event = c.observed(event, event.VenueName, now)
	event.Observation.Status = status
	event.Observation.StatusURL = ticket
	event.Observation.PriceMin = event.PriceMin
	event.Observation.PriceMax = event.PriceMax
	updates.add(result, event)
}
