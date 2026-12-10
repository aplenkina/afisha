package directvenue

import (
	"bytes"
	"context"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"afisha/internal/collector"

	"golang.org/x/net/html"
)

const musicalName = "Белорусский государственный музыкальный театр"

var (
	musicalTime          = regexp.MustCompile(`(?i)начало\s*:\s*([0-9]{1,2})[.:]([0-9]{2})`)
	musicalUnlinkedGenre = regexp.MustCompile(`(?i)^(?:мюзикл|(?:праздничный )?концерт)(?:[[:space:],]|$)`)
	russianMonth         = map[string]time.Month{
		"январь": time.January, "февраль": time.February, "март": time.March, "апрель": time.April,
		"май": time.May, "июнь": time.June, "июль": time.July, "август": time.August,
		"сентябрь": time.September, "октябрь": time.October, "ноябрь": time.November, "декабрь": time.December,
	}
)

var russianGenitiveMonth = map[string]time.Month{
	"января": time.January, "февраля": time.February, "марта": time.March, "апреля": time.April,
	"мая": time.May, "июня": time.June, "июля": time.July, "августа": time.August,
	"сентября": time.September, "октября": time.October, "ноября": time.November, "декабря": time.December,
}

type Musical struct {
	listingSource
	location *time.Location
}

func NewMusical(name, city, agent string, client sourceClient, location *time.Location) *Musical {
	return &Musical{
		listingSource: listingSource{
			slug: "musical-theatre", name: name, city: city, origin: "https://musicaltheatre.by", path: "/afisha", agent: agent, client: client,
		},
		location: location,
	}
}

func (s *Musical) Collect(ctx context.Context) (collector.Result, error) {
	var result collector.Result
	body, err := s.load(ctx, &result.Stats)
	if err != nil {
		return result, err
	}
	return s.parse(body, time.Now().In(s.location), result)
}

func (s *Musical) parse(body []byte, now time.Time, result collector.Result) (collector.Result, error) {
	root, err := html.Parse(bytes.NewReader(body))
	if err != nil {
		return result, err
	}
	calendar := findClass(root, "accordion_square")
	if calendar == nil {
		return result, fmt.Errorf("в афише Музыкального театра не найден календарь")
	}
	pilotEnd := now.AddDate(0, 0, 14)
	updates := sessionUpdates{}
	monthCount := 0
	for item := range calendar.ChildNodes() {
		if item.Data != "li" {
			continue
		}
		month := russianCalendarMonth(nodeText(findElement(item, "a")), s.location)
		table := findClass(item, "table2")
		if month.IsZero() || table == nil {
			continue
		}
		monthCount++
		if !month.Before(pilotEnd) || !month.AddDate(0, 1, 0).After(now) {
			continue
		}
		for row := range table.Descendants() {
			if row.Data != "tr" || row.Type != html.ElementNode {
				continue
			}
			cells := tableCells(row)
			if len(cells) != 4 {
				result.Stats.Broken++
				continue
			}
			start := musicalStart(month, cells[0])
			notice := nodeText(cells[3])
			if status := announcedStatus(notice); status != "" {
				if !start.IsZero() && (start.Before(now) || !start.Before(pilotEnd)) {
					continue
				}
				_, ticketID := musicalTicket(cells[2])
				if ticketID == "" {
					result.Stats.Broken++
					continue
				}
				id := sessionHash("tce:" + ticketID)
				updates.add(&result, statusUpdate(s.name, id, s.origin+s.path, status, notice, now))
				continue
			}
			notes := strings.ToLower(notice)
			if strings.Contains(notes, "отмен") || strings.Contains(notes, "перенес") || strings.Contains(notes, "перенёс") {
				result.Stats.Broken++
				continue
			}
			switch {
			case start.IsZero():
				result.Stats.Broken++
			case start.Before(now):
				result.Stats.Past++
			case start.Before(pilotEnd):
				event, ok := s.musicalEvent(cells[2], start, now)
				if !ok {
					result.Stats.Broken++
					continue
				}
				updates.add(&result, event)
			}
		}
	}
	if monthCount == 0 {
		return result, fmt.Errorf("в афише Музыкального театра нет распознаваемых месяцев")
	}
	discardConflicts(&result)
	result.AllowEmpty = len(result.Events) == 0 && result.Stats.Broken == 0
	return result, nil
}

func russianCalendarMonth(text string, loc *time.Location) time.Time {
	name, yearText, ok := strings.Cut(strings.ToLower(text), " ")
	year, err := strconv.Atoi(yearText)
	month := russianMonth[name]
	if !ok || err != nil || year < 2000 || month == 0 {
		return time.Time{}
	}
	return time.Date(year, month, 1, 0, 0, 0, 0, loc)
}

func tableCells(row *html.Node) []*html.Node {
	var cells []*html.Node
	for cell := range row.ChildNodes() {
		if cell.Type == html.ElementNode && cell.Data == "td" {
			cells = append(cells, cell)
		}
	}
	return cells
}

func musicalStart(month time.Time, cell *html.Node) time.Time {
	day, err := strconv.Atoi(nodeText(findElement(cell, "strong")))
	hourMinute := musicalTime.FindStringSubmatch(nodeText(cell))
	if err != nil || day < 1 || len(hourMinute) != 3 {
		return time.Time{}
	}
	hour, _ := strconv.Atoi(hourMinute[1])
	minute, _ := strconv.Atoi(hourMinute[2])
	start := time.Date(month.Year(), month.Month(), day, hour, minute, 0, 0, month.Location())
	if hour > 23 || minute > 59 || start.Month() != month.Month() {
		return time.Time{}
	}
	return start
}

func (s *Musical) musicalEvent(cell *html.Node, start, now time.Time) (collector.Event, bool) {
	var path, title string
	ticketURL, ticketID := musicalTicket(cell)
	for link := range cell.Descendants() {
		if link.Data != "a" || link.Type != html.ElementNode {
			continue
		}
		raw := attribute(link, "href")
		u, err := url.Parse(raw)
		if err != nil {
			continue
		}
		if official := sourcePath(s.origin, raw); path == "" && official != "" && official != "/" && official != s.path && u.Fragment == "" {
			path = official
			title = strings.TrimSpace(ageLabel.ReplaceAllString(nodeText(link), ""))
		}
	}
	if path == "" && ticketID != "" {
		if label := musicalUnlinkedTitle(cell); label != "" {
			title, path = label, s.path
		}
	}
	if title == "" || path == "" {
		return collector.Event{}, false
	}
	key := path + " " + start.UTC().Format(time.RFC3339)
	if ticketID != "" {
		key = "tce:" + ticketID
	}
	id := sessionHash(key)
	event := collector.Event{
		ExternalID: id, Slug: s.slug + "-" + id, Title: title, SourceURL: s.origin + path,
		TicketURL: ticketURL, CategoryAlias: "theatre", VenueName: musicalName,
		Address: "ул. Мясникова, 44", StartsAt: start,
	}
	return s.observed(event, musicalName, now), true
}

func musicalTicket(cell *html.Node) (raw string, id string) {
	for link := range cell.Descendants() {
		if link.Type != html.ElementNode || link.Data != "a" {
			continue
		}
		href := attribute(link, "href")
		if ticket := tceTicket(href); ticket != nil {
			raw, id = href, ticket.Query().Get("data")
		}
	}
	return raw, id
}

func musicalUnlinkedTitle(cell *html.Node) string {
	for label := range cell.Descendants() {
		if label.Type != html.ElementNode || label.Data != "strong" {
			continue
		}
		for sibling := label.NextSibling; sibling != nil; sibling = sibling.NextSibling {
			if sibling.Type != html.TextNode || strings.TrimSpace(sibling.Data) == "" {
				continue
			}
			if musicalUnlinkedGenre.MatchString(strings.TrimSpace(sibling.Data)) {
				// The theatre may put the authors on a separate line in the same label.
				var title strings.Builder
				for node := range label.Descendants() {
					switch {
					case node.Type == html.ElementNode && node.Data == "br":
						title.Reset()
					case node.Type == html.TextNode:
						title.WriteString(node.Data)
					}
				}
				return strings.Join(strings.Fields(title.String()), " ")
			}
			break
		}
	}
	return ""
}
