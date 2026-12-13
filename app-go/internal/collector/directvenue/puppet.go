package directvenue

import (
	"bytes"
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"

	"afisha/internal/collector"

	"github.com/temoto/robotstxt"
	"golang.org/x/net/html"
)

const puppetVenue = "Белорусский государственный театр кукол"

var (
	puppetPerformancePath = regexp.MustCompile(`^/(?:afisha|spektakli/spektakli-dlya-(?:detej|vzroslykh))/item/[0-9]+-[a-z0-9-]+/?$`)
	puppetWeekdays        = [...]string{"вс", "пн", "вт", "ср", "чт", "пт", "сб"}
)

type Puppet struct {
	listingSource
	location *time.Location
}

func NewPuppet(name, city, agent string, client sourceClient, location *time.Location) *Puppet {
	return &Puppet{listingSource: listingSource{
		slug: "puppet-minsk", name: name, city: city, origin: "https://puppet-minsk.by",
		path: "/afisha", agent: agent, client: client,
	}, location: location}
}

func (c *Puppet) Collect(ctx context.Context) (collector.Result, error) {
	var result collector.Result
	rules, err := c.client.Robots(ctx, c.origin, c.agent)
	if err != nil {
		return result, err
	}
	body, err := c.loadWithRules(ctx, &result.Stats, rules)
	if err != nil {
		return result, err
	}
	return c.parse(ctx, body, time.Now(), rules, result)
}

func (c *Puppet) parse(ctx context.Context, body []byte, now time.Time, rules *robotstxt.Group, result collector.Result) (collector.Result, error) {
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
	details := map[string]*html.Node{}
	rows := 0
	for month := range calendar.Descendants() {
		if !hasClass(month, "afisha_listcontainer") {
			continue
		}
		period := puppetMonth(month, c.location)
		for card := range month.ChildNodes() {
			if hasClass(card, "afisha_item") {
				rows++
				c.readCard(ctx, card, period, now, rules, &result, updates, details)
			}
		}
	}
	if rows == 0 {
		return result, fmt.Errorf("в афише Театра кукол нет сеансов")
	}
	discardConflicts(&result)
	result.AllowEmpty = len(result.Events) == 0 &&
		result.Stats.Broken+result.Stats.DetailsFailed+result.Stats.PagesBlocked+result.Stats.PagesFailed == 0
	return result, nil
}

func puppetMonth(node *html.Node, loc *time.Location) time.Time {
	for _, class := range strings.Fields(attribute(node, "class")) {
		if value, ok := strings.CutPrefix(class, "item_mounth-"); ok {
			month, _ := time.ParseInLocation("2006-01", value, loc)
			return month
		}
	}
	return time.Time{}
}

func (c *Puppet) readCard(ctx context.Context, card *html.Node, period, now time.Time, rules *robotstxt.Group, result *collector.Result, updates sessionUpdates, details map[string]*html.Node) {
	date, weekday, _ := strings.Cut(nodeText(findClass(card, "afisha-day")), ",")
	day, month, _ := strings.Cut(date, " ")
	start := localCalendarStart(period, day, month, nodeText(findClass(card, "afisha-time")))
	if start.IsZero() || !strings.EqualFold(strings.TrimSpace(weekday), puppetWeekdays[start.Weekday()]) {
		result.Stats.Broken++
		return
	}
	if !inStageWindow(start, now, &result.Stats) {
		return
	}

	title := nodeText(findClass(card, "afisha-title"))
	path := sourcePath(c.origin, attribute(findClass(card, "afisha_item-hover"), "href"))
	if title == "" || !puppetPerformancePath.MatchString(path) {
		result.Stats.Broken++
		return
	}
	detail, checked := details[path]
	if !checked {
		detail = c.loadPerformance(ctx, path, rules, &result.Stats)
		details[path] = detail
	}
	if detail == nil {
		return
	}
	id, ticketURL := puppetTicket(detail, start)
	if id == "" {
		result.Stats.Broken++
		return
	}
	event := collector.Event{
		ExternalID: id, Slug: c.slug + "-" + id, Title: title,
		SourceURL: c.origin + path, TicketURL: ticketURL, CategoryAlias: "theatre",
		VenueName: puppetVenue, Address: "ул. Энгельса, 20", StartsAt: start,
	}
	updates.add(result, c.observed(event, event.VenueName, now))
}

func (c *Puppet) loadPerformance(ctx context.Context, path string, rules *robotstxt.Group, stats *collector.Stats) *html.Node {
	page := c.listingSource
	page.path = path
	body, err := page.loadWithRules(ctx, stats, rules)
	if err != nil {
		return nil
	}
	root, err := html.Parse(bytes.NewReader(body))
	if err != nil {
		stats.DetailsFailed++
		return nil
	}
	dates := findClass(root, "dates-wrapper")
	if dates == nil {
		stats.Broken++
	}
	return dates
}

func puppetTicket(dates *html.Node, start time.Time) (string, string) {
	var id, ticketURL string
	for row := range dates.Descendants() {
		if !hasClass(row, "date-item") {
			continue
		}
		date, rest, _ := strings.Cut(nodeText(findClass(row, "date-time")), ",")
		weekday, clock, _ := strings.Cut(rest, ",")
		day, month, _ := strings.Cut(date, " ")
		confirmed := stageStart(start, day, month, strings.TrimSpace(weekday), strings.TrimSpace(clock))
		if !confirmed.Equal(start) {
			continue
		}
		link := findElement(findClass(row, "performance-buy-ticket"), "a")
		ticket := tceTicket(attribute(link, "href"))
		if ticket == nil || !ticketSessionID.MatchString(ticket.Query().Get("data")) || ticket.Query().Get("base") == "" {
			return "", ""
		}
		currentID := sessionHash(ticket.Query().Get("base") + "|" + ticket.Query().Get("data"))
		if id != "" && id != currentID {
			return "", ""
		}
		id, ticketURL = currentID, ticket.String()
	}
	return id, ticketURL
}
