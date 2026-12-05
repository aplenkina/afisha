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

const dinamoYuniVenue = `Стадион "Динамо-Юни"`

var (
	footballMatchPath  = regexp.MustCompile(`^/[0-9]{4}/[a-z0-9]+/[a-z0-9.-]+$`)
	footballTicketLink = regexp.MustCompile(`^window\.open\('([^']+)'`)
)

type DinamoFootball struct {
	listingSource
	location *time.Location
}

func NewDinamoFootball(name, city, agent string, client sourceClient, location *time.Location) *DinamoFootball {
	return &DinamoFootball{listingSource: listingSource{
		slug: "dinamo-minsk-football", name: name, city: city, origin: "https://dinamo-minsk.by",
		path: "/match-calendar", agent: agent, client: client,
	}, location: location}
}

func (c *DinamoFootball) Collect(ctx context.Context) (collector.Result, error) {
	return c.collect(ctx, time.Now())
}

func (c *DinamoFootball) collect(ctx context.Context, now time.Time) (collector.Result, error) {
	var result collector.Result
	rules, err := c.client.Robots(ctx, c.origin, c.agent)
	if err != nil {
		return result, err
	}
	body, err := c.loadWithRules(ctx, &result.Stats, rules)
	if err != nil {
		return result, err
	}
	root, err := html.Parse(bytes.NewReader(body))
	if err != nil {
		return result, err
	}
	calendar := findClass(root, "match-calendar-bx")
	if calendar == nil {
		return result, fmt.Errorf("не найден календарь матчей ФК «Динамо-Минск»")
	}
	now = now.In(c.location)
	updates := sessionUpdates{}
	for card := range calendar.Descendants() {
		if hasClass(card, "match-item") {
			c.readMatch(ctx, card, now, &result, rules, updates)
		}
	}
	discardConflicts(&result)
	result.AllowEmpty = len(result.Events) == 0 && result.Stats.Broken == 0 &&
		result.Stats.DetailsFailed == 0 && result.Stats.PagesBlocked == 0
	return result, nil
}

func (c *DinamoFootball) readMatch(ctx context.Context, card *html.Node, now time.Time, result *collector.Result, rules *robotstxt.Group, updates sessionUpdates) {
	date := nodeText(findClass(card, "date"))
	label := strings.Fields(nodeText(findClass(card, "time")))
	if len(label) != 2 || label[1] == "00.00" {
		result.Stats.Broken++
		return
	}
	start, _ := time.ParseInLocation("2.1.2006 15.04", date+" "+label[1], c.location)
	if !inStageWindow(start, now, &result.Stats) {
		return
	}

	link := findClass(card, "link2")
	path := sourcePath(c.origin, attribute(link, "href"))
	title := nodeText(findClass(card, "tour"))
	if !footballMatchPath.MatchString(path) || title == "" {
		result.Stats.Broken++
		return
	}
	if rules != nil && !rules.Test(path) {
		result.Stats.PagesBlocked++
		return
	}
	sourceURL := c.origin + path
	body, err := c.client.Get(ctx, sourceURL)
	if err != nil {
		result.Stats.DetailsFailed++
		return
	}
	root, err := html.Parse(bytes.NewReader(body))
	if err != nil {
		result.Stats.DetailsFailed++
		return
	}
	header := findClass(root, "match-head-info")
	place := nodeText(findClass(header, "place-name"))
	if place == "" {
		result.Stats.Broken++
		return
	}
	stadium, _ := strings.CutPrefix(place, "Минск. Стадион ")
	if strings.Trim(stadium, `"«»`) != "Динамо-Юни" {
		return
	}
	if nodeText(findClass(header, "tour")) != title {
		result.Stats.Broken++
		return
	}

	ticket := findClass(card, "link1")
	ticketURL := stageTicketURL(attribute(ticket, "href"))
	if ticketURL == "" {
		if match := footballTicketLink.FindStringSubmatch(attribute(ticket, "onclick")); len(match) == 2 {
			ticketURL = stageTicketURL(match[1])
		}
	}
	id := sessionHash(path)
	event := collector.Event{
		ExternalID: id, Slug: c.slug + "-" + id, Title: title,
		SourceURL: sourceURL, TicketURL: ticketURL, CategoryAlias: "sport",
		VenueName: dinamoYuniVenue, Address: "ул. Вышелесского, 4а", StartsAt: start,
	}
	updates.add(result, c.observed(event, dinamoYuniVenue, now))
}
