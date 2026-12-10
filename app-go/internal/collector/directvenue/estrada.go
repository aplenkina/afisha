package directvenue

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"afisha/internal/collector"

	"golang.org/x/net/html"
)

const estradaVenue = "Молодежный театр эстрады"

var (
	estradaPath = regexp.MustCompile(`^/repertuar/[a-z0-9-]+/$`)
	stageAge    = regexp.MustCompile(`^[0-9]{1,2}\+$`)
)

func NewEstrada(name, city, agent string, client sourceClient, location *time.Location) *StageCalendar {
	return &StageCalendar{listingSource: listingSource{
		slug: "estrada-theatre", name: name, city: city, origin: "https://estrada.by", path: "/repertuar/", agent: agent, client: client,
	}, location: location, read: readEstrada, ticket: estradaTicket}
}

func readEstrada(root *html.Node, now time.Time, result collector.Result) (collector.Result, error) {
	calendar := findClass(findClass(root, "afisha"), "container-item")
	if calendar == nil {
		return result, fmt.Errorf("не найдена афиша Молодёжного театра эстрады")
	}
	updates := sessionUpdates{}
	for card := range calendar.ChildNodes() {
		if !hasClass(card, "show") {
			continue
		}
		readEstradaCard(card, now, &result, updates)
	}
	return result, nil
}

func readEstradaCard(card *html.Node, now time.Time, result *collector.Result, updates sessionUpdates) {
	date := findClass(card, "date")
	monthName := nodeText(findClass(date, "other-month"))
	month := stageMonth(monthName, now)
	day := nodeText(findClass(date, "day"))
	number, err := strconv.Atoi(day)
	calendarDay := month.AddDate(0, 0, number-1)
	if !month.IsZero() && err == nil && number > 0 && calendarDay.Month() == month.Month() &&
		(calendarDay.After(now.AddDate(0, 0, stageWindowDays)) || !calendarDay.AddDate(0, 0, 1).After(now)) {
		return
	}
	link := findElement(findClass(card, "performance-text"), "a")
	path := sourcePath("https://estrada.by", attribute(link, "href"))
	title := nodeText(link)
	weekday := nodeText(findClass(date, "other-day"))
	venue, address := estradaVenueAddress(nodeText(findClass(card, "age")))
	clocks := findClass(date, "time")
	if findClass(clocks, "other-time") == nil || !estradaPath.MatchString(path) || title == "" || venue == "" {
		result.Stats.Broken++
		return
	}
	category := "theatre"
	genre := nodeText(findClass(card, "performance-author"))
	genreLower := strings.ToLower(genre)
	if strings.Contains(genreLower, "концерт") || strings.Contains(genreLower, "караоке-шоу") || genreLower == "шоу-программа" {
		category = "concert"
	}
	for clock := range clocks.Descendants() {
		if !hasClass(clock, "other-time") {
			continue
		}
		start := stageStart(month, day, monthName, weekday, nodeText(clock))
		if !inStageWindow(start, now, &result.Stats) {
			continue
		}
		// Calendar cards can repeat a performance URL and display several clocks per day.
		id := sessionHash(path + "|" + start.Format(time.RFC3339))
		event := stageEvent(id, title, path, venue, address, category, start)
		event.Observation.Genre = genre
		event.EndsAt = stageEnd(start, strings.TrimPrefix(nodeText(findClass(card, "performance-time")), "Продолжительность "))
		updates.add(result, event)
	}
}

func stageMonth(monthName string, now time.Time) time.Time {
	month := russianGenitiveMonth[strings.ToLower(monthName)]
	if month == 0 {
		return time.Time{}
	}
	year := now.Year()
	switch offset := int(month - now.Month()); {
	case offset < -6:
		year++
	case offset > 6:
		year--
	}
	return time.Date(year, month, 1, 0, 0, 0, 0, now.Location())
}

func estradaVenueAddress(displayed string) (string, string) {
	switch strings.ToLower(displayed) {
	case "кз «ковчег»":
		return "Культурный духовно-просветительский центр «Ковчег»", "Долгиновский тракт, 164"
	case "prime hall":
		return "Prime hall", "пр. Победителей, 65"
	}
	if displayed == "" || strings.EqualFold(displayed, "Театральный понедельник") || stageAge.MatchString(displayed) {
		return estradaVenue, "ул. Московская, 18а"
	}
	return "", ""
}

func estradaTicket(root *html.Node, event collector.Event) string {
	widgets := findClass(root, "tickets-bilet")
	if widgets == nil {
		return ""
	}
	var matched string
	for row := range widgets.Descendants() {
		if !hasClass(row, "title-bilet") {
			continue
		}
		day, month, ok := strings.Cut(nodeText(findClass(row, "date")), " ")
		weekday := nodeText(findClass(row, "week"))
		clock := nodeText(findClass(row, "time"))
		if !ok || !stageStart(event.StartsAt, day, month, weekday, clock).Equal(event.StartsAt) {
			continue
		}
		ticket := stageTicketURL(attribute(findElement(findClass(row, "check"), "a"), "href"))
		if matched != "" && matched != ticket {
			return ""
		}
		matched = ticket
	}
	return matched
}
