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

const (
	primeHallVenue   = "Prime hall"
	primeHallAddress = "пр. Победителей, 65"
)

var (
	xchoYear   = regexp.MustCompile(`(?i)^тур (20[0-9]{2})$`)
	xchoDate   = regexp.MustCompile(`(?i)^([0-9]{1,2}) ([а-яё]+) ([0-9]{2}:[0-9]{2})$`)
	xchoRecord = regexp.MustCompile(`^rec[0-9]{1,18}$`)
	sovaDate   = regexp.MustCompile(`(?i)Дата и время:\s*([0-9]{2}\.[0-9]{2}\.(?:20[0-9]{2}|[0-9]{2})),\s*([0-9]{2}:[0-9]{2})\s+Место:\s*Prime Hall,?\s+проспект Победителей,\s*65(?:\b|$)`)
	sovaPost   = regexp.MustCompile(`^gruppasova/[0-9]{1,18}$`)
)

type PrimeArtistCalendar struct {
	listingSource
	location *time.Location
	read     func(*html.Node, time.Time, collector.Result) (collector.Result, error)
}

func NewXchoTour(name, city, agent string, client sourceClient, location *time.Location) *PrimeArtistCalendar {
	source := listingSource{slug: "xcho-tour", name: name, city: city, origin: "https://xchotour.com", path: "/", agent: agent, client: client}
	return &PrimeArtistCalendar{source, location, source.readXcho}
}

func NewSovaTour(name, city, agent string, client sourceClient, location *time.Location) *PrimeArtistCalendar {
	source := listingSource{slug: "sova-tour", name: name, city: city, origin: "https://t.me", path: "/s/gruppasova", agent: agent, client: client}
	return &PrimeArtistCalendar{source, location, source.readSova}
}

func (c *PrimeArtistCalendar) Collect(ctx context.Context) (collector.Result, error) {
	var result collector.Result
	body, err := c.load(ctx, &result.Stats)
	if err != nil {
		return result, err
	}
	return c.parse(body, time.Now(), result)
}

func (c *PrimeArtistCalendar) parse(body []byte, now time.Time, result collector.Result) (collector.Result, error) {
	root, err := html.Parse(bytes.NewReader(body))
	if err != nil {
		return result, err
	}
	return c.read(root, now.In(c.location), result)
}

func (s listingSource) readXcho(root *html.Node, now time.Time, result collector.Result) (collector.Result, error) {
	var records *html.Node
	for node := range root.Descendants() {
		if attribute(node, "id") == "allrecords" {
			records = node
			break
		}
	}
	if records == nil {
		return result, fmt.Errorf("не найдены блоки официального тура XCHO")
	}
	year := 0
	inTour := false
	updates := sessionUpdates{}
	for record := range records.ChildNodes() {
		if anchor := attribute(findElement(record, "a"), "name"); anchor != "" {
			if anchor == "music" {
				break
			}
			if anchor == "concerts" {
				inTour = true
			}
		}
		if !inTour {
			continue
		}
		if tour := xchoYear.FindStringSubmatch(nodeText(findClass(record, "tn-atom"))); len(tour) == 2 {
			year, _ = strconv.Atoi(tour[1])
			continue
		}
		if containsXchoPrimeHall(record) {
			s.addXchoSession(record, year, now, &result, updates)
		}
	}
	if year == 0 {
		return result, fmt.Errorf("не найден год в официальном расписании XCHO")
	}
	discardConflicts(&result)
	result.AllowEmpty = len(result.Events) == 0 && result.Stats.Broken == 0
	return result, nil
}

func containsXchoPrimeHall(record *html.Node) bool {
	for node := range record.Descendants() {
		if hasClass(node, "tn-atom") {
			switch strings.ToLower(concertBlockText(node)) {
			case "минск прайм холл", "минск prime hall":
				return true
			}
		}
	}
	return false
}

func (s listingSource) addXchoSession(record *html.Node, year int, now time.Time, result *collector.Result, updates sessionUpdates) {
	var start time.Time
	id := attribute(record, "id")
	for node := range record.Descendants() {
		if !hasClass(node, "tn-atom") {
			continue
		}
		if date := xchoDate.FindStringSubmatch(concertBlockText(node)); len(date) == 4 {
			month := russianGenitiveMonth[strings.ToLower(date[2])]
			start = localCalendarStart(time.Date(year, month, 1, 0, 0, 0, 0, now.Location()), date[1], date[2], date[3])
			break
		}
	}
	if year == 0 || !xchoRecord.MatchString(id) {
		result.Stats.Broken++
		return
	}
	if !inStageWindow(start, now, &result.Stats) {
		return
	}
	updates.add(result, s.primeEvent(id, "XCHO", s.origin+"/#"+id, ticketProEventURL(record), start, now))
}

func (s listingSource) readSova(root *html.Node, now time.Time, result collector.Result) (collector.Result, error) {
	updates := sessionUpdates{}
	posts := 0
	for post := range root.Descendants() {
		id := attribute(post, "data-post")
		if !hasClass(post, "tgme_widget_message") || !sovaPost.MatchString(id) {
			continue
		}
		posts++
		message := findClass(post, "tgme_widget_message_text")
		fields := sovaDate.FindStringSubmatch(concertBlockText(message))
		if len(fields) != 3 || findClass(post, "tgme_widget_message_forwarded_from") != nil {
			continue
		}
		layout := "02.01.2006 15:04"
		date := fields[1]
		if len(date) == 8 {
			date = date[:6] + "20" + date[6:]
		}
		start, _ := time.ParseInLocation(layout, date+" "+fields[2], now.Location())
		if !inStageWindow(start, now, &result.Stats) {
			continue
		}
		ticket := ticketProEventURL(message)
		if ticket == "" {
			result.Stats.Broken++
			continue
		}
		updates.add(&result, s.primeEvent(sessionHash(ticket), "Сова", s.origin+"/"+id, ticket, start, now))
	}
	if posts == 0 {
		return result, fmt.Errorf("не найдены публикации официального канала группы «Сова»")
	}
	discardConflicts(&result)
	result.AllowEmpty = len(result.Events) == 0 && result.Stats.Broken == 0
	return result, nil
}

func (s listingSource) primeEvent(id, title, sourceURL, ticket string, start, now time.Time) collector.Event {
	event := collector.Event{ExternalID: id, Slug: s.slug + "-" + id, Title: title,
		SourceURL: sourceURL, TicketURL: ticket, CategoryAlias: "concert",
		VenueName: primeHallVenue, Address: primeHallAddress, StartsAt: start}
	return s.observed(event, primeHallVenue, now)
}

func concertBlockText(root *html.Node) string {
	var text strings.Builder
	if root != nil {
		for node := range root.Descendants() {
			switch {
			case node.Type == html.TextNode:
				text.WriteString(node.Data)
			case node.Type == html.ElementNode && node.Data == "br":
				text.WriteByte(' ')
			}
		}
	}
	return strings.Join(strings.Fields(text.String()), " ")
}
