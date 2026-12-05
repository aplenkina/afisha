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

const armyTheatreVenue = "Драматический театр Белорусской Армии"

var armyMonthHeading = regexp.MustCompile(`(?i)^([а-яё]+)\s+(?:-\s+)?([0-9]{4})(?:\s*г\.?)?$`)
var armyTicketPath = regexp.MustCompile(`^/ru/minsk/event/[a-z0-9-]+/?$`)

type ArmyTheatre struct {
	listingSource
	location *time.Location
}

func NewArmyTheatre(name, city, agent string, client sourceClient, location *time.Location) *ArmyTheatre {
	return &ArmyTheatre{listingSource: listingSource{
		slug: "army-theatre", name: name, city: city, origin: "https://dtba.mil.by",
		path: "/afisha/", agent: agent, client: client,
	}, location: location}
}

func (c *ArmyTheatre) Collect(ctx context.Context) (collector.Result, error) {
	var result collector.Result
	body, err := c.load(ctx, &result.Stats)
	if err != nil {
		return result, err
	}
	return c.parse(body, time.Now(), result)
}

func (c *ArmyTheatre) parse(body []byte, now time.Time, result collector.Result) (collector.Result, error) {
	root, err := html.Parse(bytes.NewReader(body))
	if err != nil {
		return result, err
	}
	calendar := findElement(root, "main")
	if attribute(calendar, "id") != "workarea" {
		return result, fmt.Errorf("не найдена афиша Драматического театра Белорусской Армии")
	}
	now = now.In(c.location)
	var month time.Time
	found := false
	updates := sessionUpdates{}
	for node := range calendar.Descendants() {
		switch {
		case node.Data == "b" || node.Data == "strong":
			if candidate := armyMonth(node, c.location); !candidate.IsZero() {
				month = candidate
			}
		case node.Data == "table" && armyScheduleTable(node):
			if month.IsZero() {
				result.Stats.Broken++
				continue
			}
			found = true
			if month.Before(now.AddDate(0, 0, stageWindowDays)) && month.AddDate(0, 1, 0).After(now) {
				c.readTable(node, month, now, &result, updates)
			}
			month = time.Time{}
		}
	}
	if !found {
		return result, fmt.Errorf("в афише театра не найдены таблицы с заголовками месяцев")
	}
	discardConflicts(&result)
	result.AllowEmpty = len(result.Events) == 0 && result.Stats.Broken == 0
	return result, nil
}

func armyMonth(node *html.Node, location *time.Location) time.Time {
	text := nodeText(node)
	if russianMonth[strings.ToLower(text)] != 0 {
		sibling := node.NextSibling
		for sibling != nil && sibling.Type == html.TextNode && strings.TrimSpace(sibling.Data) == "" {
			sibling = sibling.NextSibling
		}
		if sibling != nil && (sibling.Data == "b" || sibling.Data == "strong") {
			text += " " + nodeText(sibling)
		}
	}
	match := armyMonthHeading.FindStringSubmatch(text)
	if len(match) != 3 {
		return time.Time{}
	}
	return russianCalendarMonth(match[1]+" "+match[2], location)
}

func armyScheduleTable(table *html.Node) bool {
	row := findElement(findElement(table, "thead"), "tr")
	if row == nil {
		return false
	}
	cells := tableCells(row)
	return len(cells) == 3 && strings.EqualFold(nodeText(cells[0]), "дата") &&
		strings.EqualFold(nodeText(cells[1]), "название")
}

func (c *ArmyTheatre) readTable(table *html.Node, month, now time.Time, result *collector.Result, updates sessionUpdates) {
	body := findElement(table, "tbody")
	if body == nil {
		result.Stats.Broken++
		return
	}
	for row := range body.ChildNodes() {
		if row.Type != html.ElementNode || row.Data != "tr" {
			continue
		}
		c.readRow(tableCells(row), month, now, result, updates)
	}
}

func (c *ArmyTheatre) readRow(cells []*html.Node, month, now time.Time, result *collector.Result, updates sessionUpdates) {
	if len(cells) != 3 {
		result.Stats.Broken++
		return
	}
	paragraphs := armyParagraphs(cells[0])
	if len(paragraphs) != 3 {
		result.Stats.Broken++
		return
	}
	day, monthName, ok := strings.Cut(paragraphs[0], " ")
	title := armyTitle(cells[1])
	if !ok || title == "" {
		result.Stats.Broken++
		return
	}
	for _, clock := range strings.Split(paragraphs[2], ",") {
		start := stageStart(month, day, monthName, paragraphs[1], strings.TrimSpace(clock))
		if !inStageWindow(start, now, &result.Stats) {
			continue
		}
		id := sessionHash(strings.ToLower(title) + "|" + start.Format(time.RFC3339))
		event := collector.Event{
			ExternalID: id, Slug: c.slug + "-" + id, Title: title,
			SourceURL: c.origin + c.path, TicketURL: armyTicket(cells[1]), CategoryAlias: "theatre",
			VenueName: armyTheatreVenue, Address: "ул. Красноармейская, 3", StartsAt: start,
			EndsAt: armyEnd(cells[2], start),
		}
		updates.add(result, c.observed(event, event.VenueName, now))
	}
}

func armyParagraphs(cell *html.Node) []string {
	var paragraphs []string
	for node := range cell.Descendants() {
		if node.Type == html.ElementNode && node.Data == "p" {
			if text := nodeText(node); text != "" {
				paragraphs = append(paragraphs, text)
			}
		}
	}
	return paragraphs
}

func armyTitle(cell *html.Node) string {
	for _, line := range armyParagraphs(cell) {
		_, quoted, ok := strings.Cut(line, "«")
		title, _, closed := strings.Cut(quoted, "»")
		if ok && closed {
			return strings.TrimSpace(title)
		}
	}
	return ""
}

func armyTicket(cell *html.Node) string {
	for node := range cell.Descendants() {
		if node.Type != html.ElementNode || node.Data != "a" || !strings.EqualFold(nodeText(node), "купить билет") {
			continue
		}
		link, err := url.Parse(attribute(node, "href"))
		if err == nil && link.Scheme == "https" && link.User == nil && link.Host == "24afisha.by" && armyTicketPath.MatchString(link.Path) {
			return link.String()
		}
		if raw := stageTicketURL(attribute(node, "href")); raw != "" {
			return raw
		}
	}
	return ""
}

func armyEnd(cell *html.Node, start time.Time) *time.Time {
	for _, line := range armyParagraphs(cell) {
		if end := stageEnd(start, line); end != nil {
			return end
		}
	}
	return nil
}
