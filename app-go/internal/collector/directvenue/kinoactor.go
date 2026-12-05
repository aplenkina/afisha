package directvenue

import (
	"fmt"
	"regexp"
	"strings"
	"time"

	"afisha/internal/collector"

	"golang.org/x/net/html"
)

const kinoActorVenue = "Театр-студия Киноактера"

var (
	stageKinoPath   = regexp.MustCompile(`^/events/[^/]+\?sid=([0-9]{1,18})$`)
	stageRangePrice = regexp.MustCompile(`^Стоимость: от (\d{1,6}\.\d{2}) руб\. до (\d{1,6}\.\d{2}) руб\.$`)
	stageFlatPrice  = regexp.MustCompile(`^Стоимость: (\d{1,6}\.\d{2}) руб\.$`)
)

func NewKinoActor(name, city, agent string, client sourceClient, location *time.Location) *StageCalendar {
	return &StageCalendar{listingSource: listingSource{
		slug: "kinoactor", name: name, city: city, origin: "https://teatrkinoaktera.by", path: "/events", agent: agent, client: client,
	}, location: location, read: readKinoActor, ticket: kinoActorTicket}
}

func readKinoActor(root *html.Node, now time.Time, result collector.Result) (collector.Result, error) {
	calendar := findClass(root, "tribe-events-list")
	if calendar == nil {
		return result, fmt.Errorf("не найдена афиша Театра-студии киноактёра")
	}
	var month time.Time
	cards := 0
	updates := sessionUpdates{}
	for node := range calendar.Descendants() {
		if hasClass(node, "ist-separator-month") || hasClass(node, "tribe-events-list-separator-month") {
			month = russianCalendarMonth(nodeText(node), now.Location())
		}
		if !hasClass(node, "cmsmasters_events_list_event_wrap") {
			continue
		}
		cards++
		date := findClass(node, "cmsmasters_event_big_date")
		day := nodeText(findClass(date, "cmsmasters_event_big_day"))
		monthName := nodeText(findClass(date, "cmsmasters_event_big_month"))
		weekday := nodeText(findClass(date, "cmsmasters_event_big_week"))
		start := stageStart(month, day, monthName, weekday, nodeText(findClass(date, "cmsmasters_event")))
		if !inStageWindow(start, now, &result.Stats) {
			continue
		}
		link := findElement(findClass(node, "tribe-events-list-event-title"), "a")
		path := sourcePath("https://teatrkinoaktera.by", attribute(link, "href"))
		id := stageKinoPath.FindStringSubmatch(path)
		displayedVenue := findElement(findClass(node, "tribe-events-event-cost"), "i")
		venue, address := kinoActorVenueAddress(nodeText(displayedVenue))
		title := strings.TrimSuffix(nodeText(link), " (ЦДО)")
		if len(id) != 2 || venue == "" || title == "" {
			result.Stats.Broken++
			continue
		}
		event := stageEvent(id[1], title, path, venue, address, "theatre", start)
		for child := range node.Descendants() {
			if hasClass(child, "tribe-events-event-cost") {
				event.PriceMin, event.PriceMax = stagePrice(nodeText(child))
				if event.PriceMin != nil {
					break
				}
			}
		}
		updates.add(&result, event)
	}
	if cards == 0 {
		return result, fmt.Errorf("в афише Театра-студии киноактёра нет карточек")
	}
	return result, nil
}

func kinoActorVenueAddress(displayed string) (string, string) {
	switch strings.ToLower(displayed) {
	case "театр-студия киноактера (машерова 33)":
		return kinoActorVenue, "пр-т Машерова, 33"
	case "центральный дом офицеров":
		return "Центральный дом офицеров", "ул. Красноармейская, 3"
	}
	return "", ""
}

func stagePrice(text string) (*string, *string) {
	if value := stageRangePrice.FindStringSubmatch(text); len(value) == 3 {
		return &value[1], &value[2]
	}
	if value := stageFlatPrice.FindStringSubmatch(text); len(value) == 2 {
		return &value[1], &value[1]
	}
	return nil, nil
}

func kinoActorTicket(root *html.Node, event collector.Event) string {
	header := findClass(root, "cmsmasters_single_event_header")
	date := findClass(header, "cmsmasters_event_big_date")
	title := strings.TrimSuffix(nodeText(findClass(header, "tribe-events-single-event-title")), " (ЦДО)")
	start := event.StartsAt
	day := nodeText(findClass(date, "cmsmasters_event_big_day"))
	month := nodeText(findClass(date, "cmsmasters_event_big_month"))
	weekday := nodeText(findClass(date, "cmsmasters_event_big_week"))
	if title != event.Title || !stageStart(start, day, month, weekday, start.Format("15:04")).Equal(start) {
		return ""
	}
	return stageTicketURL(attribute(findClass(header, "arcom__btn"), "href"))
}
