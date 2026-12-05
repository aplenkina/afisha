package directvenue

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
	"time"

	"afisha/internal/collector"

	"github.com/temoto/robotstxt"
	"golang.org/x/net/html"
)

const (
	origin    = "https://www.philharmonic.by"
	bill      = "/ru/bill"
	pilotDays = 7
)

type sourceClient interface {
	Get(context.Context, string) ([]byte, error)
	Robots(context.Context, string, string) (*robotstxt.Group, error)
}

type Philharmonic struct {
	name, city, agent string
	client            sourceClient
	log               *slog.Logger
}

func NewPhilharmonic(name, city, agent string, client sourceClient, log *slog.Logger) *Philharmonic {
	return &Philharmonic{name: name, city: city, agent: agent, client: client, log: log}
}

func (c *Philharmonic) Slug() string    { return "philharmonic" }
func (c *Philharmonic) Name() string    { return c.name }
func (c *Philharmonic) BaseURL() string { return origin }

func (c *Philharmonic) Collect(ctx context.Context) (collector.Result, error) {
	var result collector.Result
	rules, err := c.client.Robots(ctx, origin, c.agent)
	if err != nil {
		return result, err
	}
	if rules != nil && !rules.Test(bill) {
		result.Stats.PagesBlocked++
		return result, fmt.Errorf("афиша закрыта в robots.txt")
	}

	now := time.Now()
	until := now.AddDate(0, 0, pilotDays)
	seenSessions := map[string]bool{}
	updates := sessionUpdates{}
	seenPages := map[string]bool{}
	for page := bill; page != "" && !seenPages[page] && len(seenPages) < 8; {
		seenPages[page] = true
		result.Stats.PagesTotal++
		if rules != nil && !rules.Test(page) {
			result.Stats.PagesBlocked++
			break
		}
		body, err := c.client.Get(ctx, origin+page)
		if err != nil {
			result.Stats.PagesFailed++
			return result, err
		}
		result.Stats.PagesLoaded++
		cards, broken, next, err := parseBill(body)
		if err != nil {
			return result, err
		}
		result.Stats.Broken += broken

		for _, card := range cards {
			key := card.path + " " + card.start.UTC().Format(time.RFC3339)
			if card.status == "" {
				if card.start.Before(now) {
					result.Stats.Past++
					continue
				}
				if !card.start.Before(until) {
					continue
				}
			} else {
				key = card.path + " " + card.status
			}
			if seenSessions[key] {
				continue
			}
			seenSessions[key] = true
			if rules != nil && !rules.Test(card.path) {
				result.Stats.DetailsFailed++
				continue
			}
			detail, err := c.client.Get(ctx, origin+card.path)
			if err != nil {
				if ctx.Err() != nil {
					return result, ctx.Err()
				}
				result.Stats.DetailsFailed++
				c.log.Warn("карточка филармонии не загрузилась", "path", card.path, "err", err)
				continue
			}
			if card.status != "" {
				changes, ok := philharmonicStatusUpdates(detail, card, c.name, now, until)
				if !ok {
					result.Stats.Broken++
				}
				for _, change := range changes {
					updates.add(&result, change)
				}
				continue
			}
			event, ok := parseDetail(detail, card, c.name, c.city, now)
			if !ok {
				result.Stats.Broken++
				continue
			}
			updates.add(&result, event)
		}
		page = next
	}
	discardConflicts(&result)
	result.AllowEmpty = len(result.Events) == 0 && result.Stats.Broken == 0 && result.Stats.PagesBlocked == 0 && result.Stats.DetailsFailed == 0
	return result, nil
}

type listingCard struct {
	title  string
	path   string
	start  time.Time
	status string
}

func parseBill(body []byte) ([]listingCard, int, string, error) {
	root, err := html.Parse(bytes.NewReader(body))
	if err != nil {
		return nil, 0, "", err
	}
	view := findClass(root, "view-id-bill")
	if view == nil {
		return nil, 0, "", fmt.Errorf("не найден раздел афиши филармонии")
	}
	var cards []listingCard
	broken := 0
	listed := 0
	for node := range view.Descendants() {
		if !hasClass(node, "rowm") {
			continue
		}
		listed++
		link := findElement(findClass(node, "views-field-title"), "a")
		path := sourcePath(origin, attribute(link, "href"))
		title := nodeText(link)
		notice := nodeText(findClass(node, "views-field-field-status"))
		status := announcedStatus(notice)
		date := findClass(node, "date-display-single")
		start, err := time.Parse(time.RFC3339, attribute(date, "content"))
		if (status == "" && err != nil) || !strings.HasPrefix(path, "/ru/concert/") || title == "" {
			broken++
			continue
		}
		cards = append(cards, listingCard{title: title, path: path, start: start, status: status})
	}
	if listed == 0 && findClass(view, "view-empty") == nil {
		return nil, 0, "", fmt.Errorf("в разметке афиши не найдены карточки или сообщение о пустом расписании")
	}
	next := sourcePath(origin, attribute(findElement(findClass(findClass(view, "pagination"), "next"), "a"), "href"))
	if !strings.HasPrefix(next, bill+"?page=") {
		next = ""
	}
	return cards, broken, next, nil
}

func parseDetail(body []byte, card listingCard, source, city string, now time.Time) (collector.Event, bool) {
	root, err := html.Parse(bytes.NewReader(body))
	if err != nil {
		return collector.Event{}, false
	}
	view := findClass(root, "view-id-concerto")
	if view == nil {
		return collector.Event{}, false
	}
	var matching *html.Node
	for node := range view.Descendants() {
		if !hasClass(node, "views-field-field-status-1") {
			continue
		}
		date := findClass(node, "date-display-single")
		start, err := time.Parse(time.RFC3339, attribute(date, "content"))
		if err == nil && start.Equal(card.start) {
			matching = node
		}
	}
	if matching == nil {
		return collector.Event{}, false
	}
	for matching != view && !hasClass(matching, "views-row") {
		matching = matching.Parent
	}
	if matching == view || philharmonicNotice(matching) != "" {
		return collector.Event{}, false
	}

	hall := findElement(findClass(matching, "views-field-field-hall"), "a")
	var venue string
	switch sourcePath(origin, attribute(hall, "href")) {
	case "/ru/bolshoy-koncertnyy-zal":
		venue = "Белорусская государственная филармония"
	case "/ru/malyy-zal-imeni-gshirmy":
		venue = "Белорусская государственная ордена Трудового Красного Знамени филармония. Малый концертный зал имени Г. Ширмы"
	default:
		return collector.Event{}, false
	}

	id := philharmonicSessionID(card.path, card.start)
	sourceURL := origin + card.path
	ticketURL := ticketLink(findClass(matching, "views-field-field-tce-1"))
	return collector.Event{
		ExternalID: id, Slug: "philharmonic-" + id, Title: card.title,
		SourceURL: sourceURL, TicketURL: ticketURL, CategoryAlias: "concert",
		CityHints: []string{city}, StartsAt: card.start, VenueName: venue, Address: "пр. Независимости, 50",
		Observation: &collector.Observation{
			SourceName: source, CheckedAt: now, URL: sourceURL, Title: card.title,
			Status: collector.ObservedScheduled, StartsAt: card.start.Format(time.RFC3339),
			Venue: venue, Address: "пр. Независимости, 50", DirectSchedule: true,
		},
	}, true
}

func philharmonicSessionID(path string, start time.Time) string {
	return sessionHash(path + " " + start.UTC().Format(time.RFC3339))
}

func philharmonicStatusUpdates(body []byte, card listingCard, source string, now, until time.Time) ([]collector.Event, bool) {
	root, err := html.Parse(bytes.NewReader(body))
	if err != nil {
		return nil, false
	}
	view := findClass(root, "view-id-concerto")
	if view == nil {
		return nil, false
	}
	var updates []collector.Event
	confirmed := false
	for row := range view.Descendants() {
		if !hasClass(row, "views-row") {
			continue
		}
		notice := philharmonicNotice(row)
		if announcedStatus(notice) != card.status {
			continue
		}
		date := findClass(row, "date-display-single")
		start, err := time.Parse(time.RFC3339, attribute(date, "content"))
		if err != nil || !card.start.IsZero() && !card.start.Equal(start) {
			continue
		}
		confirmed = true
		if !start.Before(now) && start.Before(until) {
			id := philharmonicSessionID(card.path, start)
			updates = append(updates, statusUpdate(source, id, origin+card.path, card.status, notice, now))
		}
	}
	return updates, confirmed
}

func philharmonicNotice(row *html.Node) string {
	return nodeText(findClass(findClass(row, "views-field-field-status"), "field-content"))
}

func ticketLink(block *html.Node) string {
	if block == nil {
		return ""
	}
	for link := range block.Descendants() {
		if link.Data != "a" || !hasClass(link, "tce") && !hasClass(link, "ticketpro") {
			continue
		}
		raw := attribute(link, "href")
		u, err := url.Parse(raw)
		if err == nil && u.Scheme == "https" && u.User == nil && (u.Host == "tce.by" || u.Host == "ticketpro.by") {
			return raw
		}
	}
	return ""
}
