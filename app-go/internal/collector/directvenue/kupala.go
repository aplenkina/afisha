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

const (
	kupalaOrigin = "https://kupalauski.by"
	kupalaBill   = "/afisha/"
)

var ageLabel = regexp.MustCompile(`\s*\([0-9]{1,2}\+\)\s*$`)

type Kupala struct {
	name, city, agent string
	client            sourceClient
	location          *time.Location
}

func NewKupala(name, city, agent string, client sourceClient, location *time.Location) *Kupala {
	return &Kupala{name: name, city: city, agent: agent, client: client, location: location}
}

func (c *Kupala) Slug() string    { return "kupala" }
func (c *Kupala) Name() string    { return c.name }
func (c *Kupala) BaseURL() string { return kupalaOrigin }

func (c *Kupala) Collect(ctx context.Context) (collector.Result, error) {
	var result collector.Result
	rules, err := c.client.Robots(ctx, kupalaOrigin, c.agent)
	if err != nil {
		return result, err
	}
	now := time.Now().In(c.location)
	until := now.AddDate(0, 0, 14)
	pages := []string{kupalaBill}
	updates := sessionUpdates{}
	loaded := map[time.Time]bool{}
	for i := 0; i < len(pages); i++ {
		page := pages[i]
		result.Stats.PagesTotal++
		if rules != nil && !rules.Test(page) {
			result.Stats.PagesBlocked++
			continue
		}
		body, err := c.client.Get(ctx, kupalaOrigin+page)
		if err != nil {
			result.Stats.PagesFailed++
			return result, err
		}
		result.Stats.PagesLoaded++
		root, err := html.Parse(bytes.NewReader(body))
		if err != nil {
			return result, err
		}
		month, links := kupalaMonths(root, now, until)
		cards := findClass(root, "afisha__items")
		if month.IsZero() || cards == nil {
			return result, fmt.Errorf("не найдены месяц или карточки официальной афиши")
		}
		loaded[month] = true
		if i == 0 {
			pages = append(pages, links...)
		}
		for node := range cards.Descendants() {
			if !hasClass(node, "afisha__inner-item") {
				continue
			}
			start := c.startTime(node, month)
			if start.IsZero() {
				result.Stats.Broken++
				continue
			}
			if start.Before(now) {
				result.Stats.Past++
				continue
			}
			if !start.Before(until) {
				continue
			}
			event, ok := c.parseCard(node, start, now)
			if !ok {
				result.Stats.Broken++
				continue
			}
			updates.add(&result, event)
		}
	}
	discardConflicts(&result)
	if result.Stats.Broken == 0 && result.Stats.PagesBlocked == 0 {
		result.Coverage = kupalaCoverage(loaded, now, until)
	}
	result.AllowEmpty = len(result.Events) == 0 && result.Stats.Broken == 0 && result.Stats.PagesBlocked == 0
	return result, nil
}

func kupalaCoverage(loaded map[time.Time]bool, now, until time.Time) *collector.ScheduleCoverage {
	month := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location())
	from := now
	if !loaded[month] {
		month = month.AddDate(0, 1, 0)
		from = month
	}
	for loaded[month] && month.Before(until) {
		month = month.AddDate(0, 1, 0)
	}
	if month.Before(until) {
		until = month
	}
	if !until.After(from) {
		return nil
	}
	return &collector.ScheduleCoverage{CheckedAt: now, From: from, Until: until}
}

func kupalaMonths(root *html.Node, now, until time.Time) (time.Time, []string) {
	nav := findClass(root, "afisha__nav-wrapper")
	var active time.Time
	var pages []string
	if nav == nil {
		return active, pages
	}
	firstMonth := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location())
	seen := map[string]bool{}
	for item := range nav.Descendants() {
		if !hasClass(item, "afisha__nav-item") {
			continue
		}
		path := sourcePath(kupalaOrigin, attribute(findElement(item, "a"), "href"))
		rawMonth, ok := strings.CutPrefix(path, kupalaBill+"?month=")
		if !ok {
			continue
		}
		month, err := time.ParseInLocation("2006-01", rawMonth, now.Location())
		if err != nil {
			continue
		}
		if hasClass(item, "activ") {
			active = month
		} else if !seen[path] && !month.Before(firstMonth) && month.Before(until) {
			seen[path] = true
			pages = append(pages, path)
		}
	}
	return active, pages
}

func (c *Kupala) startTime(node *html.Node, month time.Time) time.Time {
	day := nodeText(findClass(node, "afisha__dates"))
	hour := nodeText(findClass(node, "afisha__time"))
	start, err := time.ParseInLocation("2006 02.01 15:04", month.Format("2006")+" "+day+" "+hour, c.location)
	if err != nil || start.Month() != month.Month() {
		return time.Time{}
	}
	return start
}

func (c *Kupala) parseCard(node *html.Node, start, now time.Time) (collector.Event, bool) {
	titleLink := findElement(findClass(node, "afisha__item-title"), "a")
	title := strings.TrimSpace(ageLabel.ReplaceAllString(nodeText(titleLink), ""))
	path := sourcePath(kupalaOrigin, attribute(titleLink, "href"))
	if title == "" || !strings.HasPrefix(path, "/performances/") {
		return collector.Event{}, false
	}
	dateBlock := findClass(node, "afisha__dates")
	var venue string
	switch nodeText(findClass(node, "afisha__scene")) {
	case "Галоўная сцэна":
		venue = "Национальный академический театр имени Янки Купалы"
	case "Камерная сцэна":
		venue = "Купаловский театр, камерная сцена"
	case "Камінная зала":
		venue = "Камiнная зала Нацыянальнага акадэмiчнага тэатра iмя Янкi Купалы"
	default:
		return collector.Event{}, false
	}
	ticketURL := attribute(findElement(dateBlock, "a"), "href")
	ticket, err := url.Parse(ticketURL)
	if err != nil || ticket.Scheme != "https" || ticket.Host != "tce.by" || ticket.User != nil {
		ticketURL = ""
	}
	previousID := sessionHash(path + " " + start.UTC().Format(time.RFC3339))
	id := previousID
	if identity := kupalaSessionKey(path, ticketURL); identity != "" {
		id = sessionHash(identity)
	}
	legacyID := ""
	if id != previousID {
		legacyID = previousID
	}
	sourceURL := kupalaOrigin + path
	const address = "ул. Энгельса, 7"
	return collector.Event{
		ExternalID: id, LegacyExternalID: legacyID, Slug: "kupala-" + id, Title: title,
		SourceURL: sourceURL, TicketURL: ticketURL, CategoryAlias: "theatre",
		CityHints: []string{c.city}, StartsAt: start, VenueName: venue, Address: address,
		Observation: &collector.Observation{
			SourceName: c.name, CheckedAt: now, URL: sourceURL, Title: title,
			Status: collector.ObservedScheduled, StartsAt: start.Format(time.RFC3339),
			Venue: venue, Address: address, DirectSchedule: true,
		},
	}, true
}

func kupalaSessionKey(path, ticketURL string) string {
	if page, err := url.Parse(path); err == nil && page.Query().Get("afisha") != "" {
		return "afisha:" + page.Query().Get("afisha")
	}
	if ticket := tceTicket(ticketURL); ticket != nil && ticket.Query().Get("base") != "" {
		return "tce:" + ticket.Query().Get("base") + ":" + ticket.Query().Get("data")
	}
	return ""
}
