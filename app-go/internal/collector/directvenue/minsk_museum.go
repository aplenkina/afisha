package directvenue

import (
	"bytes"
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"

	"afisha/internal/collector"

	"golang.org/x/net/html"
)

var (
	museumDate    = regexp.MustCompile(`(?i)^([0-9]{1,2}) ([а-яё]+) ([0-9]{4})(?: г\.?| года)? в ([0-9]{1,2}[:.][0-9]{2})\.?$`)
	museumPoster  = regexp.MustCompile(`^/images/afisha_vystavka([0-9]{1,18})\.[a-z]+$`)
	museumConcert = regexp.MustCompile(`(?i)концерт|музыкальный салон|музычныя сустрэчы|музыканта і кампазітара`)
	museumPrice   = regexp.MustCompile(`(?i)^(?:входной билет|стоимость билета|уваходны білет|кошт білета):\s*([0-9]{1,6}(?:[.,][0-9]{2})?)\s*(?:бел\.\s+)?руб\.?(?:\s*\([^()]*\))?\.?$`)
	museumBooking = regexp.MustCompile(`^\s*BK\.Widgets\.basket\(\{[^{}]*\},\s*\{[^{}]*\bactivity_id:\s*([1-9][0-9]{0,17})\s*\}\);?\s*$`)
)

type MinskMuseum struct {
	listingSource
	location *time.Location
	venue    string
}

func NewMinskMuseum(name, city, agent string, client sourceClient, location *time.Location, venue string) *MinskMuseum {
	return &MinskMuseum{listingSource: listingSource{
		slug: "minskmuseum", name: name, city: city, origin: "https://minskmuseum.by",
		path: "/afisha", agent: agent, client: client,
	}, location: location, venue: museumVenue(venue)}
}

func (c *MinskMuseum) Collect(ctx context.Context) (collector.Result, error) {
	var result collector.Result
	body, err := c.load(ctx, &result.Stats)
	if err != nil {
		return result, err
	}
	return c.parse(body, time.Now(), result)
}

func (c *MinskMuseum) parse(body []byte, now time.Time, result collector.Result) (collector.Result, error) {
	root, err := html.Parse(bytes.NewReader(body))
	if err != nil {
		return result, err
	}
	now = now.In(c.location)
	updates := sessionUpdates{}
	cards := 0
	for card := range root.Descendants() {
		if !hasClass(card, "vystavka") {
			continue
		}
		cards++
		c.readCard(card, now, &result, updates)
	}
	if cards == 0 {
		return result, fmt.Errorf("не найдены карточки афиши Музея истории Минска")
	}
	discardConflicts(&result)
	result.AllowEmpty = len(result.Events) == 0 && result.Stats.Broken == 0
	return result, nil
}

func (c *MinskMuseum) readCard(card *html.Node, now time.Time, result *collector.Result, updates sessionUpdates) {
	displayedVenue := museumField(card, "Место проведения")
	venue := museumVenue(displayedVenue)
	if c.venue != "" && venue != "" && !strings.EqualFold(venue, c.venue) {
		return
	}
	displayedDate := museumField(card, "Время проведения")
	parts := museumDate.FindStringSubmatch(displayedDate)
	if len(parts) != 5 {
		return
	}
	month := russianGenitiveMonth[strings.ToLower(parts[2])]
	period, err := time.ParseInLocation("2006-01", parts[3]+"-"+fmt.Sprintf("%02d", int(month)), c.location)
	if err != nil {
		result.Stats.Broken++
		return
	}
	start := localCalendarStart(period, parts[1], parts[2], strings.ReplaceAll(parts[4], ".", ":"))
	if start.IsZero() {
		result.Stats.Broken++
		return
	}
	if start.Before(now) {
		result.Stats.Past++
		return
	}
	title := strings.TrimSuffix(nodeText(findElement(card, "h3")), ".")
	address := museumField(card, "Адрес")
	poster := museumPoster.FindStringSubmatch(attribute(findElement(card, "img"), "src"))
	if title == "" || displayedVenue == "" || address == "" || len(poster) != 2 {
		result.Stats.Broken++
		return
	}
	id := poster[1]
	event := collector.Event{
		ExternalID: id, Slug: c.slug + "-" + id, Title: title, SourceURL: c.origin + c.path,
		CategoryAlias: museumCategory(title, card), VenueName: venue, Address: address, StartsAt: start, TicketUnchecked: true,
	}
	event.PriceMin, event.PriceMax = museumSingleTicketPrice(card)
	event = c.observed(event, displayedVenue, now)
	event.Observation.DisplayedDate = displayedDate
	event.Observation.PriceMin = event.PriceMin
	event.Observation.PriceMax = event.PriceMax
	event.Observation.BezKassiraActivityID = museumBookingID(card)
	if notice := museumSoldOutNotice(card); notice != "" {
		event.Observation.Status = collector.ObservedSoldOut
		event.Observation.Notice = notice
	}
	updates.add(result, event)
}

func museumBookingID(card *html.Node) string {
	var id string
	for node := range card.Descendants() {
		if node.Type != html.ElementNode || node.Data != "button" || !hasClass(node, "bk-button") {
			continue
		}
		match := museumBooking.FindStringSubmatch(attribute(node, "onclick"))
		if len(match) != 2 {
			continue
		}
		if id != "" && id != match[1] {
			return ""
		}
		id = match[1]
	}
	return id
}

func museumSingleTicketPrice(card *html.Node) (*string, *string) {
	var price string
	for node := range card.ChildNodes() {
		if node.Type != html.ElementNode || node.Data != "p" {
			continue
		}
		match := museumPrice.FindStringSubmatch(nodeText(node))
		if len(match) != 2 {
			continue
		}
		amount, _ := concertPrice(match[1] + " BYN")
		if amount == nil || price != "" && price != *amount {
			return nil, nil
		}
		price = *amount
	}
	if price == "" {
		return nil, nil
	}
	return &price, &price
}

func museumSoldOutNotice(card *html.Node) string {
	for node := range card.ChildNodes() {
		if node.Type != html.ElementNode || node.Data != "h4" {
			continue
		}
		notice := nodeText(node)
		switch strings.ToLower(strings.TrimSuffix(notice, ".")) {
		case "свободных мест нет", "все билеты проданы":
			return notice
		}
	}
	return ""
}

func museumField(card *html.Node, name string) string {
	for node := range card.ChildNodes() {
		if node.Type == html.ElementNode && node.Data == "h4" {
			label, value, ok := strings.Cut(nodeText(node), ":")
			if ok && strings.EqualFold(strings.TrimSpace(label), name) {
				return strings.TrimSpace(value)
			}
		}
	}
	return ""
}

func museumCategory(title string, card *html.Node) string {
	switch {
	case strings.HasPrefix(strings.ToLower(title), "выстав"):
		return "exhibition"
	case museumConcert.MatchString(title):
		return "concert"
	}
	for node := range card.ChildNodes() {
		if node.Type == html.ElementNode && node.Data == "p" &&
			museumConcert.MatchString(nodeText(findElement(node, "strong"))) {
			return "concert"
		}
	}
	return "culture"
}

func museumVenue(displayed string) string {
	name := strings.TrimSuffix(strings.Join(strings.Fields(displayed), " "), ".")
	switch strings.ToLower(name) {
	case "выставочный зал на ул. раковской":
		return "Выставочные залы на Раковской"
	case "художественная галерея михаила савицкого":
		return "Художественная галерея Михаила Савицкого"
	case "музей «лошицкая усадьба»", `музей "лошицкая усадьба"`, "музей лошицкая усадьба":
		return "Музей «Лошицкая усадьба»"
	}
	return name
}
