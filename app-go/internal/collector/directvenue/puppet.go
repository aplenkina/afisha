package directvenue

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"time"

	"afisha/internal/collector"

	"golang.org/x/net/html"
)

const puppetVenue = "Белорусский государственный театр кукол"

type Puppet struct {
	listingSource
	location *time.Location
}

func NewPuppet(name, city, agent string, client sourceClient, location *time.Location) *Puppet {
	return &Puppet{listingSource: listingSource{
		slug: "puppet-minsk", name: name, city: city, origin: "https://puppet-minsk.by",
		path: "/bilety/afisha", agent: agent, client: client,
	}, location: location}
}

func (c *Puppet) Collect(ctx context.Context) (collector.Result, error) {
	var result collector.Result
	body, err := c.load(ctx, &result.Stats)
	if err != nil {
		return result, err
	}
	return c.parse(body, time.Now(), result)
}

func (c *Puppet) parse(body []byte, now time.Time, result collector.Result) (collector.Result, error) {
	root, err := html.Parse(bytes.NewReader(body))
	if err != nil {
		return result, err
	}
	calendar := findClass(root, "afisha-block-page")
	if calendar == nil {
		return result, fmt.Errorf("не найдена афиша Театра кукол")
	}
	now = now.In(c.location)
	updates := sessionUpdates{}
	rows := 0
	for month := range calendar.Descendants() {
		if !hasClass(month, "afisha_listcontainer") {
			continue
		}
		period := strings.TrimPrefix(attribute(month, "id"), "item_mounth-")
		table := findElement(month, "tbody")
		if table == nil {
			result.Stats.Broken++
			continue
		}
		for row := range table.ChildNodes() {
			if row.Type != html.ElementNode || row.Data != "tr" {
				continue
			}
			rows++
			c.readRow(row, period, now, &result, updates)
		}
	}
	if rows == 0 {
		return result, fmt.Errorf("в афише Театра кукол нет сеансов")
	}
	discardConflicts(&result)
	result.AllowEmpty = len(result.Events) == 0 && result.Stats.Broken == 0
	return result, nil
}

func (c *Puppet) readRow(row *html.Node, period string, now time.Time, result *collector.Result, updates sessionUpdates) {
	cells := tableCells(row)
	if len(cells) != 2 {
		result.Stats.Broken++
		return
	}
	start, err := time.ParseInLocation("02.01.2006 15:04", nodeText(cells[0]), c.location)
	if err != nil || start.Format("2006-01") != period {
		result.Stats.Broken++
		return
	}
	if !inStageWindow(start, now, &result.Stats) {
		return
	}

	link := findElement(cells[1], "a")
	ticket := tceTicket(attribute(link, "href"))
	title := nodeText(cells[1])
	if title == "" || ticket == nil || !ticketSessionID.MatchString(ticket.Query().Get("data")) || ticket.Query().Get("base") == "" {
		result.Stats.Broken++
		return
	}
	id := sessionHash(ticket.Query().Get("base") + "|" + ticket.Query().Get("data"))
	event := collector.Event{
		ExternalID: id, Slug: c.slug + "-" + id, Title: title,
		SourceURL: c.origin + c.path, TicketURL: ticket.String(), CategoryAlias: "theatre",
		VenueName: puppetVenue, Address: "ул. Энгельса, 20", StartsAt: start,
	}
	updates.add(result, c.observed(event, event.VenueName, now))
}
