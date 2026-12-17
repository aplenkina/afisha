package directvenue

import (
	"bytes"
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"afisha/internal/collector"

	"github.com/temoto/robotstxt"
	"golang.org/x/net/html"
)

const (
	falconVenue     = "Falcon Club Бутик Кино"
	falconRepertory = "/butik-kino/repertuar/"
)

var (
	falconHall     = regexp.MustCompile(`(?i)^зал\s*№\s*([1-9][0-9]?)(?:\s*\([^()]+\))?$`)
	falconFilmPath = regexp.MustCompile(`^/butik-kino/repertuar/[a-z0-9][a-z0-9_-]*/$`)
)

type Falcon struct {
	listingSource
	location *time.Location
}

func NewFalcon(name, city, agent string, client sourceClient, location *time.Location) *Falcon {
	return &Falcon{listingSource: listingSource{
		slug: "falcon-cinema", name: name, city: city, origin: "https://falconclub.by",
		path: "/butik-kino/", agent: agent, client: client,
	}, location: location}
}

func (c *Falcon) Collect(ctx context.Context) (collector.Result, error) {
	var result collector.Result
	rules, err := c.client.Robots(ctx, c.origin, c.agent)
	if err != nil {
		return result, err
	}
	return c.collect(ctx, time.Now(), rules, result)
}

func (c *Falcon) collect(ctx context.Context, now time.Time, rules *robotstxt.Group, result collector.Result) (collector.Result, error) {
	paths := map[string]bool{}
	for _, path := range []string{c.path, falconRepertory} {
		listing := c.listingSource
		listing.path = path
		body, err := listing.loadWithRules(ctx, &result.Stats, rules)
		if err != nil {
			return result, err
		}
		if err := c.findFilms(body, paths); err != nil {
			return result, fmt.Errorf("%s: %w", path, err)
		}
	}
	films := make([]string, 0, len(paths))
	for path := range paths {
		films = append(films, path)
	}
	slices.Sort(films)

	now = now.In(c.location)
	// Include all showtimes on the last calendar day of advance sales.
	until := time.Date(now.Year(), now.Month(), now.Day()+stageWindowDays+1, 0, 0, 0, 0, c.location)
	updates := sessionUpdates{}
	for _, path := range films {
		if rules != nil && !rules.Test(path) {
			result.Stats.PagesBlocked++
			continue
		}
		filmURL := c.origin + path
		body, err := c.client.Get(ctx, filmURL)
		if err != nil {
			result.Stats.DetailsFailed++
			continue
		}
		c.readFilm(body, filmURL, now, until, &result, updates)
	}
	discardConflicts(&result)
	if len(result.Events) == 0 && result.Stats.Broken == 0 && result.Stats.DetailsFailed == 0 && result.Stats.PagesBlocked == 0 {
		return result, fmt.Errorf("карточки Falcon Club не содержат актуальных сеансов")
	}
	return result, nil
}

func (c *Falcon) findFilms(body []byte, paths map[string]bool) error {
	root, err := html.Parse(bytes.NewReader(body))
	if err != nil {
		return err
	}
	found := false
	for node := range root.Descendants() {
		if node.Type != html.ElementNode || node.Data != "a" {
			continue
		}
		path := sourcePath(c.origin, attribute(node, "href"))
		if !falconFilmPath.MatchString(path) || path == falconRepertory+"na-yazyke-originala/" {
			continue
		}
		paths[path] = true
		found = true
	}
	if !found {
		return fmt.Errorf("не найдены карточки фильмов Falcon Club")
	}
	return nil
}

func falconTitle(root *html.Node) string {
	var parts []string
	if heading := findElement(root, "h1"); heading != nil {
		for child := range heading.ChildNodes() {
			if child.Type == html.TextNode {
				parts = append(parts, child.Data)
			}
		}
	}
	return strings.Join(strings.Fields(strings.Join(parts, " ")), " ")
}

func (c *Falcon) readFilm(body []byte, filmURL string, now, until time.Time, result *collector.Result, updates sessionUpdates) {
	root, err := html.Parse(bytes.NewReader(body))
	if err != nil {
		result.Stats.Broken++
		return
	}
	title := falconTitle(root)
	schedule := findClass(root, "b-table-wrapper")
	if title == "" || schedule == nil || attribute(schedule, "id") != "b-table-calendar" {
		result.Stats.Broken++
		return
	}
	for node := range schedule.Descendants() {
		if node.Type == html.ElementNode && node.Data == "a" && hasClass(node, "b-show") {
			c.readSlot(node, title, filmURL, now, until, result, updates)
		}
	}
}

func (c *Falcon) readSlot(slot *html.Node, title, filmURL string, now, until time.Time, result *collector.Result, updates sessionUpdates) {
	start, err := time.ParseInLocation("2006-01-02 15:04:05", attribute(slot, "data-date")+" "+attribute(slot, "data-time"), c.location)
	hallNumber := falconHall.FindStringSubmatch(strings.Join(strings.Fields(attribute(slot, "data-eventname")), " "))
	if err != nil || len(hallNumber) != 2 || start.Format("15:04") != nodeText(slot) {
		result.Stats.Broken++
		return
	}
	if start.Before(now) {
		result.Stats.Past++
		return
	}
	if !start.Before(until) {
		return
	}
	hall := "Зал №" + hallNumber[1]
	id := sessionHash(hall + "|" + start.Format(time.RFC3339))
	format := falconFormat(slot)
	if index, found := updates[id]; found {
		if index >= 0 {
			previous := result.Events[index]
			if previous.SourceURL != filmURL || previous.Observation.Notice != format {
				result.Events[index] = collector.Event{}
				updates[id] = -1
				result.Stats.Broken++
			}
		}
		return
	}
	event := collector.Event{
		ExternalID: id, Slug: c.slug + "-" + id, Title: title,
		SourceURL: filmURL, CategoryAlias: "cinema",
		VenueName: falconVenue, Address: "пр-т Победителей, 20", StartsAt: start,
	}
	event = c.observed(event, falconVenue+", "+hall, now)
	event.Observation.Notice = format
	updates.add(result, event)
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
