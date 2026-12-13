package directvenue

import (
	"bytes"
	"context"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"

	"afisha/internal/collector"

	"golang.org/x/net/html"
)

const minskConcertOrigin = "https://minskconcert.by"

var (
	minskConcertPath  = regexp.MustCompile(`^/afisha/[a-z0-9-]+/[a-z0-9-]+/$`)
	minskConcertPrice = regexp.MustCompile(`^(?:от )?([0-9]{1,6}(?:[.,][0-9]{2})?)(?:\s*(?:до|[-–])\s*([0-9]{1,6}(?:[.,][0-9]{2})?))?\s+BYN$`)
)

type MinskConcert struct {
	listingSource
	location *time.Location
}

func NewMinskConcert(name, city, agent string, client sourceClient, location *time.Location) *MinskConcert {
	return &MinskConcert{listingSource: listingSource{
		slug: "minskconcert", name: name, city: city, origin: minskConcertOrigin,
		path: "/afisha/", agent: agent, client: client,
	}, location: location}
}

func (c *MinskConcert) Collect(ctx context.Context) (collector.Result, error) {
	var result collector.Result
	body, err := c.load(ctx, &result.Stats)
	if err != nil {
		return result, err
	}
	return c.parse(ctx, body, time.Now(), result)
}

func (c *MinskConcert) parse(ctx context.Context, body []byte, now time.Time, result collector.Result) (collector.Result, error) {
	root, err := html.Parse(bytes.NewReader(body))
	if err != nil {
		return result, err
	}
	calendar := findClass(root, "afisha-list")
	if calendar == nil {
		return result, fmt.Errorf("не найдена афиша Минскконцерта")
	}
	now = now.In(c.location)
	updates := sessionUpdates{}
	cards := 0
	for group := range calendar.Descendants() {
		if !hasClass(group, "month-group") {
			continue
		}
		month := russianCalendarMonth(nodeText(findElement(findClass(group, "month-head"), "h2")), c.location)
		for card := range group.Descendants() {
			if !hasClass(card, "event-card") {
				continue
			}
			cards++
			c.readCard(ctx, card, month, now, &result, updates)
		}
	}
	if cards == 0 && findClass(calendar, "afisha-empty") == nil {
		return result, fmt.Errorf("в афише Минскконцерта не найдены карточки")
	}
	discardConflicts(&result)
	result.AllowEmpty = len(result.Events) == 0 &&
		result.Stats.Broken+result.Stats.DetailsFailed+result.Stats.PagesBlocked+result.Stats.PagesFailed == 0
	return result, nil
}

func (c *MinskConcert) readCard(ctx context.Context, card *html.Node, month, now time.Time, result *collector.Result, updates sessionUpdates) {
	meta := findClass(card, "event-meta")
	rows := concertMetadata(meta)
	path := sourcePath(c.origin, attribute(card, "data-url"))
	if path == minskConcertAlisaPath {
		c.readAlisa(ctx, nodeText(findElement(card, "h3")), rows, now, result, updates)
		return
	}
	date := findClass(card, "date-badge")
	day := nodeText(findClass(date, "d"))
	clock, _, _ := strings.Cut(rows.clock, " · ")
	if strings.ContainsAny(day, "-–—") || strings.Contains(clock, "уточняется") {
		return
	}
	start := localCalendarStart(month, day, nodeText(findClass(date, "m")), clock)
	if !inStageWindow(start, now, &result.Stats) {
		return
	}
	title := nodeText(findElement(card, "h3"))
	venue, address := minskConcertVenue(rows.venue)
	if title == "" || !minskConcertPath.MatchString(path) || venue == "" {
		result.Stats.Broken++
		return
	}
	event := collector.Event{
		ExternalID: sessionHash(path), Title: title, SourceURL: c.origin + path,
		CategoryAlias: "concert", VenueName: venue, Address: address, StartsAt: start,
	}
	event.Slug = c.slug + "-" + event.ExternalID
	event.TicketURL = minskConcertTicket(card, path)
	event.PriceMin, event.PriceMax = concertPrice(rows.price)
	event = c.observed(event, rows.venue, now)
	event.Observation.PriceMin = event.PriceMin
	event.Observation.PriceMax = event.PriceMax
	updates.add(result, event)
}

type concertCardMetadata struct{ clock, venue, price string }

func concertMetadata(meta *html.Node) concertCardMetadata {
	var rows concertCardMetadata
	if meta == nil {
		return rows
	}
	for row := range meta.ChildNodes() {
		if !hasClass(row, "row") {
			continue
		}
		text := nodeText(row)
		switch {
		case rows.clock == "":
			rows.clock = text
		case rows.venue == "":
			rows.venue = text
		default:
			rows.price = text
		}
	}
	return rows
}

func minskConcertVenue(displayed string) (string, string) {
	switch strings.ToLower(displayed) {
	case "прайм холл, минск", "prime hall, минск":
		return primeHallVenue, primeHallAddress
	case "мкск минск-арена, минск", "минск арена":
		return hockeyVenue, "пр. Победителей, 111"
	}
	hall, address, _ := strings.Cut(displayed, ",")
	if strings.EqualFold(strings.TrimSpace(hall), "Большой зал") &&
		strings.HasPrefix(strings.TrimSpace(address), "ул. Маяковского, 129") {
		return `ГУ "МИНСККОНЦЕРТ"`, strings.TrimSpace(address)
	}
	return "", ""
}

func minskConcertTicket(card *html.Node, path string) string {
	action := findClass(findClass(card, "event-actions"), "btn-more")
	raw := attribute(action, "href")
	if raw == path+"#buy" {
		return minskConcertOrigin + raw
	}
	if ticket := stageTicketURL(raw); ticket != "" {
		return ticket
	}
	link, err := url.Parse(raw)
	if err == nil && link.Scheme == "https" && link.User == nil && link.Host == "24afisha.by" && armyTicketPath.MatchString(link.Path) {
		return link.String()
	}
	return ""
}

func concertPrice(text string) (*string, *string) {
	price := minskConcertPrice.FindStringSubmatch(text)
	if len(price) != 3 {
		return nil, nil
	}
	minimum := strings.ReplaceAll(price[1], ",", ".")
	maximum := strings.ReplaceAll(price[2], ",", ".")
	if maximum == "" {
		if strings.HasPrefix(text, "от ") {
			return &minimum, nil
		}
		maximum = minimum
	}
	return &minimum, &maximum
}
