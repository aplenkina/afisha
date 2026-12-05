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

	"github.com/temoto/robotstxt"
	"golang.org/x/net/html"
)

const (
	bogdanovichVenue = "Литературный музей Максима Богдановича"
	bogdanovichHost  = "bagdanovich.museum.by"
)

var (
	museumNodePath = regexp.MustCompile(`^/node/([0-9]{1,18})$`)
	museumClock    = regexp.MustCompile(`\b[0-9]{1,2}:[0-9]{2}\b`)
)

type BogdanovichMuseum struct {
	listingSource
	location *time.Location
}

func NewBogdanovichMuseum(name, city, agent string, client sourceClient, location *time.Location) *BogdanovichMuseum {
	return &BogdanovichMuseum{listingSource: listingSource{
		slug: "bogdanovich-museum", name: name, city: city, origin: "https://" + bogdanovichHost,
		path: "/event", agent: agent, client: client,
	}, location: location}
}

func (c *BogdanovichMuseum) Collect(ctx context.Context) (collector.Result, error) {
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

func (c *BogdanovichMuseum) parse(ctx context.Context, body []byte, now time.Time, rules *robotstxt.Group, result collector.Result) (collector.Result, error) {
	root, err := html.Parse(bytes.NewReader(body))
	if err != nil {
		return result, err
	}
	calendar := findClass(root, "view-id-afisha")
	if calendar == nil {
		return result, fmt.Errorf("не найдена афиша музея Богдановича")
	}
	now = now.In(c.location)
	updates := sessionUpdates{}
	seen := map[string]bool{}
	for card := range calendar.Descendants() {
		if !hasClass(card, "node-event-calendar") || !bogdanovichAuthor(card) {
			continue
		}
		date := findClass(card, "date-display-single")
		if date == nil {
			continue
		}
		start, err := time.Parse(time.RFC3339, attribute(date, "content"))
		if err != nil {
			result.Stats.Broken++
			continue
		}
		if !inStageWindow(start, now, &result.Stats) {
			continue
		}
		link := findElement(findClass(card, "node-title"), "a")
		path := sourcePath(c.origin, attribute(link, "href"))
		identity := museumNodePath.FindStringSubmatch(path)
		title := nodeText(link)
		if len(identity) != 2 || title == "" || attribute(card, "about") != path {
			result.Stats.Broken++
			continue
		}
		if seen[path] {
			continue
		}
		seen[path] = true
		if rules != nil && !rules.Test(path) {
			result.Stats.PagesBlocked++
			continue
		}
		c.readNotice(ctx, path, identity[1], title, start.In(c.location), now, &result, updates)
	}
	discardConflicts(&result)
	result.AllowEmpty = len(result.Events) == 0 && result.Stats.Broken == 0 &&
		result.Stats.DetailsFailed == 0 && result.Stats.PagesBlocked == 0
	return result, nil
}

func (c *BogdanovichMuseum) readNotice(ctx context.Context, path, id, title string, start, now time.Time, result *collector.Result, updates sessionUpdates) {
	officialURL := c.origin + path
	body, err := c.client.Get(ctx, officialURL)
	if err != nil {
		result.Stats.DetailsFailed++
		return
	}
	root, err := html.Parse(bytes.NewReader(body))
	if err != nil {
		result.Stats.DetailsFailed++
		return
	}
	card := findClass(root, "node-event-calendar")
	if attribute(card, "about") != path || !bogdanovichAuthor(card) {
		result.Stats.Broken++
		return
	}
	date := findClass(card, "date-display-single")
	confirmed, err := time.Parse(time.RFC3339, attribute(date, "content"))
	address := nodeText(findClass(card, "field-name-field-profile-adres"))
	if err != nil || !confirmed.Equal(start) || museumClock.FindString(nodeText(date)) != start.Format("15:04") ||
		!strings.Contains(address, "г. Минск, ул. М. Богдановича, д. 7а") {
		result.Stats.Broken++
		return
	}
	event := collector.Event{
		ExternalID: id, Slug: c.slug + "-" + id, Title: title,
		SourceURL: officialURL, CategoryAlias: "culture", VenueName: bogdanovichVenue,
		Address: "ул. Максима Богдановича, 7а", StartsAt: start,
	}
	updates.add(result, c.observed(event, bogdanovichVenue, now))
}

func bogdanovichAuthor(card *html.Node) bool {
	author := findClass(findClass(card, "submitted__user"), "username")
	profile, err := url.Parse(attribute(author, "href"))
	return err == nil && profile.Host == bogdanovichHost && profile.User == nil &&
		attribute(author, "about") == "/user/38"
}
