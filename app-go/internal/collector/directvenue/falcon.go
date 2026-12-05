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

const (
	falconVenue       = "Falcon Club Бутик Кино"
	falconListingPath = "/butik-kino/raspisanie/"
)

var falconHall = regexp.MustCompile(`(?i)^зал\s*№\s*([1-9][0-9]?)$`)

type Falcon struct {
	listingSource
	location *time.Location
}

func NewFalcon(name, city, agent string, client sourceClient, location *time.Location) *Falcon {
	return &Falcon{listingSource: listingSource{
		slug: "falcon-cinema", name: name, city: city, origin: "https://falconclub.by",
		path: falconListingPath + "showtimes/", agent: agent, client: client,
	}, location: location}
}

func (c *Falcon) Collect(ctx context.Context) (collector.Result, error) {
	var result collector.Result
	body, err := c.load(ctx, &result.Stats)
	if err != nil {
		return result, err
	}
	return c.parse(body, time.Now(), result)
}

func (c *Falcon) parse(body []byte, now time.Time, result collector.Result) (collector.Result, error) {
	root, err := html.Parse(bytes.NewReader(body))
	if err != nil {
		return result, err
	}
	calendar := findClass(root, "b-services-item")
	if calendar == nil {
		return result, fmt.Errorf("не найдено расписание Falcon Club")
	}
	now = now.In(c.location)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, c.location)
	updates := sessionUpdates{}
	slots := map[string]string{}
	lastDay := time.Time{}
	for table := range calendar.Descendants() {
		if table.Type != html.ElementNode || table.Data != "table" {
			continue
		}
		date, err := c.readDay(table, now, lastDay, &result, updates, slots)
		if err != nil {
			return collector.Result{Stats: result.Stats}, err
		}
		lastDay = date
	}
	if lastDay.IsZero() {
		return result, fmt.Errorf("в расписании Falcon Club не найдены таблицы сеансов")
	}
	if lastDay.Before(today) {
		return result, fmt.Errorf("расписание Falcon Club не содержит актуальных дат")
	}
	discardConflicts(&result)
	result.AllowEmpty = len(result.Events) == 0 && result.Stats.Broken == 0
	return result, nil
}

func (c *Falcon) readDay(table *html.Node, now, lastDay time.Time, result *collector.Result, updates sessionUpdates, slots map[string]string) (time.Time, error) {
	body := findElement(table, "tbody")
	if body == nil {
		return time.Time{}, fmt.Errorf("в таблице Falcon Club нет строк")
	}
	header := findElement(body, "tr")
	date, halls := falconHeader(header, now)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, c.location)
	if date.IsZero() || len(halls) == 0 || !date.After(lastDay) ||
		(lastDay.IsZero() && date.After(today.AddDate(0, 0, 1))) ||
		date.Before(today.AddDate(0, 0, -1)) || !date.Before(today.AddDate(0, 0, stageWindowDays)) {
		return time.Time{}, fmt.Errorf("в расписании Falcon Club не удалось подтвердить даты или номера залов")
	}
	metadataRows := 2
	for row := header.NextSibling; row != nil; row = row.NextSibling {
		if row.Type != html.ElementNode || row.Data != "tr" {
			continue
		}
		cells := tableCells(row)
		if metadataRows > 0 && len(cells) == len(halls) {
			metadataRows--
			continue
		}
		metadataRows = 0
		if len(cells) != len(halls)+1 {
			result.Stats.Broken++
			continue
		}
		title := nodeText(cells[0])
		if title == "" {
			result.Stats.Broken++
			continue
		}
		for column, hall := range halls {
			c.readTimes(cells[column+1], date, now, title, hall, result, updates, slots)
		}
	}
	return date, nil
}

func falconHeader(row *html.Node, now time.Time) (time.Time, []string) {
	if row == nil {
		return time.Time{}, nil
	}
	cells := tableCells(row)
	if len(cells) < 2 {
		return time.Time{}, nil
	}
	day, month, ok := strings.Cut(nodeText(cells[0]), " ")
	if !ok {
		return time.Time{}, nil
	}
	date := localCalendarStart(stageMonth(month, now), day, month, "00:00")
	var halls []string
	seen := map[string]bool{}
	for _, cell := range cells[1:] {
		number := falconHall.FindStringSubmatch(nodeText(cell))
		if len(number) != 2 || seen[number[1]] {
			return time.Time{}, nil
		}
		seen[number[1]] = true
		halls = append(halls, "Зал №"+number[1])
	}
	return date, halls
}

func (c *Falcon) readTimes(cell *html.Node, date, now time.Time, title, hall string, result *collector.Result, updates sessionUpdates, slots map[string]string) {
	for node := range cell.Descendants() {
		if node.Type != html.ElementNode || node.Data != "b" {
			continue
		}
		hm, err := time.Parse("15:04", nodeText(node))
		if err != nil {
			result.Stats.Broken++
			continue
		}
		start := date.Add(time.Duration(hm.Hour())*time.Hour + time.Duration(hm.Minute())*time.Minute)
		if !inStageWindow(start, now, &result.Stats) {
			continue
		}
		format := falconFormat(node)
		id := sessionHash(hall + "|" + start.Format(time.RFC3339))
		if previous, found := slots[id]; found && previous != title+"|"+format {
			if index := updates[id]; index >= 0 {
				result.Events[index] = collector.Event{}
				updates[id] = -1
				result.Stats.Broken++
			}
			continue
		}
		slots[id] = title + "|" + format
		event := collector.Event{
			ExternalID: id, Slug: c.slug + "-" + id, Title: title,
			SourceURL: c.origin + falconListingPath, CategoryAlias: "cinema",
			VenueName: falconVenue, Address: "пр-т Победителей, 20", StartsAt: start,
		}
		event = c.observed(event, falconVenue+", "+hall, now)
		event.Observation.Notice = format
		updates.add(result, event)
	}
}

func falconFormat(clock *html.Node) string {
	for sibling := clock.NextSibling; sibling != nil; sibling = sibling.NextSibling {
		if sibling.Type == html.ElementNode {
			if sibling.Data == "span" {
				return nodeText(sibling)
			}
			break
		}
	}
	return ""
}
