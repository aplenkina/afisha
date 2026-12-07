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

	"github.com/temoto/robotstxt"
	"golang.org/x/net/html"
)

const musicTherapyPrimeOrigin = "https://primehall.mut.by"

var (
	therapyPostID    = regexp.MustCompile(`^post-([1-9][0-9]{0,17})$`)
	therapyTitleDate = regexp.MustCompile(`(?i)\s*\(Минск,\s*([0-9]{1,2})\s+([а-яё]+)\s+(20[0-9]{2})(?:\s*г\.?)?\)$`)
	therapyPrimePath = regexp.MustCompile(`^/[0-9]{6}\.html$`)
	therapyBezPath   = regexp.MustCompile(`^/[a-z0-9-]+-([1-9][0-9]{0,17})/$`)
)

type MusicTherapy struct {
	listingSource
	location *time.Location
}

func NewMusicTherapy(name, city, agent string, client sourceClient, location *time.Location) *MusicTherapy {
	return &MusicTherapy{listingSource: listingSource{
		slug: "minsk-music-therapy", name: name, city: city, origin: "https://musictherapy.by",
		path: "/category/raspisanie/", agent: agent, client: client,
	}, location: location}
}

func (c *MusicTherapy) Collect(ctx context.Context) (collector.Result, error) {
	return c.collect(ctx, time.Now())
}

func (c *MusicTherapy) collect(ctx context.Context, now time.Time) (collector.Result, error) {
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
	updates := sessionUpdates{}
	cards := 0
	now = now.In(c.location)
	for card := range root.Descendants() {
		if hasClass(card, "event__item") {
			cards++
			c.readTherapyCard(ctx, card, now, &result, rules, updates)
		}
	}
	if cards == 0 {
		return result, fmt.Errorf("не найдены карточки Центра музыкотерапии")
	}
	discardConflicts(&result)
	result.AllowEmpty = len(result.Events) == 0 && result.Stats.Broken+result.Stats.DetailsFailed+result.Stats.PagesBlocked == 0
	return result, nil
}

func (c *MusicTherapy) readTherapyCard(ctx context.Context, card *html.Node, now time.Time, result *collector.Result, rules *robotstxt.Group, updates sessionUpdates) {
	id := therapyPostID.FindStringSubmatch(attribute(card, "id"))
	heading := nodeText(findClass(card, "event__title"))
	raw := attribute(findClass(card, "event__button"), "href")
	origin, path := therapyDetailsURL(c.origin, raw)
	if len(id) != 2 || path == "" {
		result.Stats.Broken++
		return
	}
	if strings.HasSuffix(strings.ToLower(heading), "(отмена)") {
		updates.add(result, statusUpdate(c.name, id[1], c.origin+c.path, collector.ObservedCancelled, heading, now))
		return
	}

	date := therapyTitleDate.FindStringSubmatch(heading)
	venue, address := therapyVenue(nodeText(findClass(card, "event__place")), nodeText(findClass(card, "event__address")))
	if len(date) != 4 || venue == "" {
		result.Stats.Broken++
		return
	}
	year, _ := strconv.Atoi(date[3])
	month := russianGenitiveMonth[strings.ToLower(date[2])]
	start := localCalendarStart(time.Date(year, month, 1, 0, 0, 0, 0, c.location), date[1], date[2], nodeText(findClass(card, "event__time")))
	if month == 0 || start.IsZero() || !strings.EqualFold(nodeText(findClass(card, "event__weekday")), stageWeekdays[start.Weekday()]) {
		result.Stats.Broken++
		return
	}
	if start.Before(now) {
		result.Stats.Past++
		return
	}

	title := strings.TrimSpace(strings.TrimSuffix(heading, date[0]))
	if title == "" || (origin == musicTherapyPrimeOrigin && venue != primeHallVenue) {
		result.Stats.Broken++
		return
	}
	event := collector.Event{ExternalID: id[1], Slug: c.slug + "-" + id[1], Title: title,
		SourceURL: origin + path, CategoryAlias: "concert",
		StartsAt: start, VenueName: venue, Address: address, TicketUnchecked: true}
	event = c.observed(event, venue, now)
	event.Observation.DisplayedTitle = heading
	details := c.readTherapyDetails(ctx, origin, path, result, rules)
	if origin == musicTherapyPrimeOrigin {
		if details == nil {
			return
		}
		if !readTherapyPrimeDetails(details, &event) {
			result.Stats.Broken++
			return
		}
	} else if details != nil {
		if nodeText(findElement(details, "h1")) == heading {
			event.TicketURL, _ = therapyTickets(details)
			event.TicketUnchecked = false
		} else {
			result.Stats.Broken++
		}
	}
	updates.add(result, event)
}

func therapyDetailsURL(base, raw string) (string, string) {
	link, err := url.Parse(raw)
	if err != nil || link.User != nil {
		return "", ""
	}
	if link.Scheme == "http" && link.Host == "musictherapy.by" {
		link.Scheme = "https"
	}
	if path := sourcePath(base, link.String()); path != "" && path != "/" {
		return base, path
	}
	if path := sourcePath(musicTherapyPrimeOrigin, link.String()); link.IsAbs() && therapyPrimePath.MatchString(path) {
		return musicTherapyPrimeOrigin, path
	}
	return "", ""
}

func therapyVenue(name, address string) (string, string) {
	switch {
	case strings.EqualFold(name, "Prime Hall") && strings.EqualFold(address, "Минск, проспект Победителей, 65"):
		return primeHallVenue, primeHallAddress
	case strings.EqualFold(name, "Белгосфилармония") && strings.EqualFold(address, "пр-т Независимости, 50"):
		return "Белорусская государственная филармония", "пр. Независимости, 50"
	}
	return "", ""
}

func (c *MusicTherapy) readTherapyDetails(ctx context.Context, origin, path string, result *collector.Result, rules *robotstxt.Group) *html.Node {
	if origin != c.origin {
		var err error
		rules, err = c.client.Robots(ctx, origin, c.agent)
		if err != nil {
			result.Stats.DetailsFailed++
			return nil
		}
	}
	if rules != nil && !rules.Test(path) {
		result.Stats.PagesBlocked++
		return nil
	}
	body, err := c.client.Get(ctx, origin+path)
	if err != nil {
		result.Stats.DetailsFailed++
		return nil
	}
	root, err := html.Parse(bytes.NewReader(body))
	if err != nil {
		result.Stats.DetailsFailed++
		return nil
	}
	return root
}

func readTherapyPrimeDetails(root *html.Node, event *collector.Event) bool {
	title := concertBlockText(findElement(root, "h1"))
	hero := findClass(root, "hero-date")
	start, err := time.Parse(time.RFC3339, attribute(findElement(hero, "time"), "datetime"))
	if title == "" || err != nil || !start.Equal(event.StartsAt) || !strings.EqualFold(nodeText(findElement(hero, "span")), "Prime Hall · Минск") {
		return false
	}
	event.Title = title
	event.Observation.Title = title
	details := findClass(root, "details")
	if details != nil {
		for node := range details.Descendants() {
			if node.Type == html.ElementNode && node.Data == "dt" && nodeText(node) == "Стоимость" {
				event.PriceMin, event.PriceMax = concertPrice(nodeText(findElement(node.Parent, "dd")))
				event.Observation.PriceMin = event.PriceMin
				event.Observation.PriceMax = event.PriceMax
				break
			}
		}
	}
	event.TicketURL, event.Observation.BezKassiraActivityID = therapyTickets(root)
	event.TicketUnchecked = false
	return true
}

func therapyTickets(root *html.Node) (string, string) {
	var ticket, activity string
	conflictingActivity := false
	for node := range root.Descendants() {
		if node.Type != html.ElementNode || node.Data != "a" {
			continue
		}
		raw := attribute(node, "href")
		if ticket == "" {
			ticket = stageTicketURL(raw)
		}
		link, err := url.Parse(raw)
		if err == nil && link.Scheme == "https" && link.User == nil && link.Host == "bezkassira.by" {
			if match := therapyBezPath.FindStringSubmatch(link.Path); len(match) == 2 {
				if activity != "" && activity != match[1] {
					conflictingActivity = true
				}
				activity = match[1]
			}
		}
	}
	if conflictingActivity {
		activity = ""
	}
	return ticket, activity
}
