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

const rtbdVenue = "Республиканский театр белорусской драматургии"

var (
	rtbdClock  = regexp.MustCompile(`^(\d{2}:\d{2})(?:\s*[-–—]\s*(\d{2}:\d{2}))?$`)
	rtbdMonths = map[string]time.Month{
		"сту": time.January, "лют": time.February, "сак": time.March, "кра": time.April,
		"май": time.May, "чэр": time.June, "ліп": time.July, "жні": time.August,
		"вер": time.September, "кас": time.October, "ліс": time.November, "сне": time.December,
	}
	rtbdWeekdays = map[string]time.Weekday{
		"пнд": time.Monday, "аўт": time.Tuesday, "срд": time.Wednesday,
		"чцв": time.Thursday, "птн": time.Friday, "сбт": time.Saturday, "няд": time.Sunday,
	}
)

type RTBD struct {
	listingSource
	location *time.Location
}

func NewRTBD(name, city, agent string, client sourceClient, location *time.Location) *RTBD {
	return &RTBD{listingSource: listingSource{
		slug: "rtbd", name: name, city: city, origin: "https://rtbd.by", path: "/afisha/", agent: agent, client: client,
	}, location: location}
}

func (s *RTBD) Collect(ctx context.Context) (collector.Result, error) {
	var result collector.Result
	body, err := s.load(ctx, &result.Stats)
	if err != nil {
		return result, err
	}
	return s.parse(body, time.Now().In(s.location), result)
}

func (s *RTBD) parse(body []byte, now time.Time, result collector.Result) (collector.Result, error) {
	root, err := html.Parse(bytes.NewReader(body))
	if err != nil {
		return result, err
	}
	until := now.AddDate(0, 0, 14)
	updates := sessionUpdates{}
	foundCalendar := false
	cards := 0
	for calendar := range root.Descendants() {
		if !hasClass(calendar, "tce-event-grid") {
			continue
		}
		foundCalendar = true
		for card := range calendar.Descendants() {
			if hasClass(card, "tce-event-card") {
				cards++
				s.readCard(card, now, until, &result, updates)
			}
		}
	}
	if !foundCalendar {
		return result, fmt.Errorf("в афише РТБД не найдено расписание")
	}
	if cards == 0 {
		return result, fmt.Errorf("в расписании РТБД не найдены карточки")
	}
	discardConflicts(&result)
	result.AllowEmpty = len(result.Events) == 0 && result.Stats.Broken == 0
	return result, nil
}

func (s *RTBD) readCard(card *html.Node, now, until time.Time, result *collector.Result, updates sessionUpdates) {
	if notice := nodeText(findClass(card, "tce-event-status")); notice != "" {
		status := announcedStatus(notice)
		id, _ := rtbdTicket(card)
		path := sourcePath(s.origin, attribute(findClass(card, "tce-event-title__link"), "href"))
		if id == "" || status == "" || !strings.HasPrefix(path, "/spectacles/") {
			result.Stats.Broken++
			return
		}
		updates.add(result, statusUpdate(s.name, id, s.origin+path, status, notice, now))
		return
	}
	start, end, inWindow, valid := rtbdDate(card, now, until)
	if !valid {
		result.Stats.Broken++
		return
	}
	if !inWindow {
		return
	}
	event, ok := s.rtbdEvent(card, start, end, now)
	if !ok {
		result.Stats.Broken++
		return
	}
	updates.add(result, event)
}

func rtbdDate(card *html.Node, now, until time.Time) (start time.Time, end *time.Time, inWindow, valid bool) {
	month := rtbdMonths[strings.ToLower(nodeText(findClass(card, "tce-event-month")))]
	day, err := strconv.Atoi(nodeText(findClass(card, "tce-event-day")))
	if err != nil || day < 1 || day > 31 || month == 0 {
		return time.Time{}, nil, false, false
	}
	year := now.Year()
	if month < now.Month() && month == until.Month() && until.Year() > year {
		year = until.Year()
	}
	date := time.Date(year, month, day, 0, 0, 0, 0, now.Location())
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	if date.Before(today) || !date.Before(until) {
		return time.Time{}, nil, false, true
	}
	weekday, ok := rtbdWeekdays[strings.ToLower(nodeText(findClass(card, "tce-event-weekday")))]
	clocks := rtbdClock.FindStringSubmatch(nodeText(findClass(card, "tce-event-time")))
	if date.Month() != month || !ok || date.Weekday() != weekday || len(clocks) != 3 {
		return time.Time{}, nil, false, false
	}
	startClock, err := time.Parse("15:04", clocks[1])
	if err != nil {
		return time.Time{}, nil, false, false
	}
	start = time.Date(year, month, day, startClock.Hour(), startClock.Minute(), 0, 0, now.Location())
	if clocks[2] != "" {
		endClock, err := time.Parse("15:04", clocks[2])
		if err != nil {
			return time.Time{}, nil, false, false
		}
		finish := time.Date(year, month, day, endClock.Hour(), endClock.Minute(), 0, 0, now.Location())
		if !finish.After(start) {
			return time.Time{}, nil, false, false
		}
		end = &finish
	}
	return start, end, !start.Before(now) && start.Before(until), true
}

func (s *RTBD) rtbdEvent(card *html.Node, start time.Time, end *time.Time, now time.Time) (collector.Event, bool) {
	titleLink := findClass(card, "tce-event-title__link")
	title := nodeText(titleLink)
	path := sourcePath(s.origin, attribute(titleLink, "href"))
	if title == "" || !strings.HasPrefix(path, "/spectacles/") || path == "/spectacles/" {
		return collector.Event{}, false
	}

	id, ticketURL := rtbdTicket(card)
	if id == "" {
		return collector.Event{}, false
	}
	event := collector.Event{
		ExternalID: id, Slug: s.slug + "-" + id, Title: title, SourceURL: s.origin + path, TicketURL: ticketURL,
		CategoryAlias: "theatre", VenueName: rtbdVenue, Address: "ул. Кропоткина, 44",
		StartsAt: start, EndsAt: end,
	}
	return s.observed(event, rtbdVenue, now), true
}

func rtbdTicket(card *html.Node) (string, string) {
	raw := attribute(findClass(card, "tce-buy-tickets-link"), "href")
	ticket := tceTicket(raw)
	if ticket == nil || ticket.Query().Get("base") == "" {
		return "", ""
	}
	return sessionHash(ticket.Query().Get("base") + ":" + ticket.Query().Get("data")), raw
}
