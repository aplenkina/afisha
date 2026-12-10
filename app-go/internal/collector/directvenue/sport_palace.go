package directvenue

import (
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"afisha/internal/collector"
	"afisha/internal/collector/jsonld"

	"github.com/temoto/robotstxt"
	"golang.org/x/net/html"
)

const sportPalaceVenue = "Дворец спорта"
const sportPalaceAddress = "пр-т Победителей, 4"
const sportSitemapPath = "/sitemap-xml"

var (
	sportPath       = regexp.MustCompile(`^/afisha/anonsy/([0-9]{1,18})-[a-z0-9-]+$`)
	sportDate       = regexp.MustCompile(`(?i)^([0-9]{1,2}) ([а-яё]+) ([0-9]{4}),\s*([0-9]{1,2}:[0-9]{2})$`)
	sportTicketPath = regexp.MustCompile(`^/(?:ru/event|bilety-na-[a-z-]+)/([a-z0-9-]+)/?$`)
	sportTicketDate = regexp.MustCompile(`-([0-9]{1,2})-([a-z]+)-([0-9]{4})(?:-[0-9]+)?/?$`)
	latinMonth      = [...]string{"", "yanvarya", "fevralya", "marta", "aprelya", "maya", "iyunya", "iyulya", "avgusta", "sentyabrya", "oktyabrya", "noyabrya", "dekabrya"}
)

type SportPalace struct {
	listingSource
	location *time.Location
}

type sportAnnouncement struct {
	id, path, title string
	date            time.Time
}

func NewSportPalace(name, city, agent string, client sourceClient, location *time.Location) *SportPalace {
	return &SportPalace{listingSource: listingSource{
		slug: "sportpalace-minsk", name: name, city: city, origin: "https://sportpalace.by",
		path: "/afisha/anonsy", agent: agent, client: client,
	}, location: location}
}

func (c *SportPalace) Collect(ctx context.Context) (collector.Result, error) {
	return c.collect(ctx, time.Now())
}

func (c *SportPalace) collect(ctx context.Context, now time.Time) (collector.Result, error) {
	var result collector.Result
	rules, err := c.client.Robots(ctx, c.origin, c.agent)
	if err != nil {
		return result, err
	}
	body, err := c.loadWithRules(ctx, &result.Stats, rules)
	if err != nil {
		return result, err
	}
	now = now.In(c.location)
	seen := map[string]struct{}{}
	updates := sessionUpdates{}
	if err := c.readListing(ctx, body, now, &result, updates, rules, seen); err != nil {
		return result, err
	}
	c.readSitemap(ctx, now, &result, updates, rules, seen)
	discardConflicts(&result)
	result.AllowEmpty = len(result.Events) == 0 && result.Stats.Broken == 0 &&
		result.Stats.DetailsFailed == 0 && result.Stats.PagesBlocked == 0 && result.Stats.PagesFailed == 0
	return result, nil
}

func (c *SportPalace) readListing(ctx context.Context, body []byte, now time.Time, result *collector.Result, updates sessionUpdates, rules *robotstxt.Group, seen map[string]struct{}) error {
	root, err := html.Parse(bytes.NewReader(body))
	if err != nil {
		return err
	}
	calendar := findClass(root, "bg-afisha")
	if calendar == nil {
		return fmt.Errorf("не найдены анонсы Дворца спорта")
	}
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, c.location)
	seenPaths := map[string]struct{}{}
	for card := range calendar.Descendants() {
		if !hasClass(card, "blog-item-text-content") {
			continue
		}
		announcement, valid := c.announcement(card)
		if announcement.id != "" {
			seen[announcement.id] = struct{}{}
		}
		if !valid {
			result.Stats.Broken++
			continue
		}
		if announcement.date.Before(today.AddDate(0, 0, -stageWindowDays)) {
			result.Stats.Past++
			continue
		}
		if announcement.date.After(now.AddDate(0, 0, stageWindowDays)) {
			continue
		}
		if _, exists := seenPaths[announcement.path]; exists {
			continue
		}
		seenPaths[announcement.path] = struct{}{}
		c.readDetail(ctx, announcement, now, result, updates, rules)
	}
	return nil
}

func (c *SportPalace) readSitemap(ctx context.Context, now time.Time, result *collector.Result, updates sessionUpdates, rules *robotstxt.Group, seen map[string]struct{}) {
	sitemap := c.listingSource
	sitemap.path = sportSitemapPath
	body, err := sitemap.loadWithRules(ctx, &result.Stats, rules)
	if err != nil {
		return
	}
	var index struct {
		XMLName   xml.Name `xml:"urlset"`
		Locations []string `xml:"url>loc"`
	}
	if err := xml.Unmarshal(body, &index); err != nil || len(index.Locations) == 0 {
		result.Stats.Broken++
		return
	}
	for _, location := range index.Locations {
		path := sourcePath(c.origin, strings.TrimSpace(location))
		match := sportPath.FindStringSubmatch(path)
		if len(match) != 2 {
			continue
		}
		id := match[1]
		if _, exists := seen[id]; exists {
			continue
		}
		seen[id] = struct{}{}
		c.readDetail(ctx, sportAnnouncement{id: id, path: path}, now, result, updates, rules)
	}
}

func (c *SportPalace) announcement(card *html.Node) (sportAnnouncement, bool) {
	date, err := time.ParseInLocation("02.01.2006", nodeText(findClass(card, "b-date")), c.location)
	link := findElement(findElement(findClass(card, "page-header"), "h2"), "a")
	path := sourcePath(c.origin, attribute(link, "href"))
	match := sportPath.FindStringSubmatch(path)
	title := nodeText(link)
	if len(match) != 2 {
		return sportAnnouncement{}, false
	}
	return sportAnnouncement{id: match[1], path: path, title: title, date: date}, err == nil && title != ""
}

func (c *SportPalace) readDetail(ctx context.Context, announcement sportAnnouncement, now time.Time, result *collector.Result, updates sessionUpdates, rules *robotstxt.Group) {
	if rules != nil && !rules.Test(announcement.path) {
		result.Stats.PagesBlocked++
		return
	}
	detailURL := c.origin + announcement.path
	body, err := c.client.Get(ctx, detailURL)
	if err != nil {
		result.Stats.DetailsFailed++
		return
	}
	root, err := html.Parse(bytes.NewReader(body))
	if err != nil {
		result.Stats.DetailsFailed++
		return
	}
	panel := findClass(root, "b-announcement--more")
	values := sportFields(panel)
	start := sportStart(values["clock.svg"], c.location)
	if start.IsZero() || values["map.svg"] != "Дворец спорта, Минск" {
		result.Stats.Broken++
		return
	}
	title := announcement.title
	if title == "" {
		title = nodeText(findElement(findClass(root, "page-header-title"), "h1"))
	}
	ticket := attribute(findElement(findClass(panel, "announcement__ticket--by"), "a"), "href")
	event := collector.Event{
		ExternalID: announcement.id, Slug: c.slug + "-" + announcement.id, Title: title,
		SourceURL: detailURL, TicketURL: sportTicket(ticket, start),
		CategoryAlias: palaceCategory(title), VenueName: sportPalaceVenue,
		Address: sportPalaceAddress, StartsAt: start,
	}
	event.PriceMin, event.PriceMax = concertPrice(values["money.svg"])
	var status, statusURL string
	if !announcement.date.IsZero() && start.Format(time.DateOnly) != announcement.date.Format(time.DateOnly) {
		if start.Before(now) && !announcement.date.AddDate(0, 0, 1).After(now) {
			result.Stats.Past++
			return
		}
		seller, sellerStatus, ok := c.confirmDate(ctx, ticket, event, announcement.date, result)
		if !ok {
			return
		}
		event.StartsAt, event.EndsAt, event.TicketURL = seller.StartsAt, seller.EndsAt, seller.TicketURL
		event.PriceMin, event.PriceMax, event.IsFree = seller.PriceMin, seller.PriceMax, seller.IsFree
		status, statusURL = sellerStatus, seller.TicketURL
	}
	if !inStageWindow(event.StartsAt, now, &result.Stats) {
		return
	}
	if title == "" {
		result.Stats.Broken++
		return
	}
	event = c.observed(event, sportPalaceVenue, now)
	event.Observation.DisplayedTitle = title
	if status != "" {
		event.Observation.Status = status
		event.Observation.StatusURL = statusURL
	}
	event.Observation.PriceMin = event.PriceMin
	event.Observation.PriceMax = event.PriceMax
	updates.add(result, event)
}

// confirmDate uses the linked seller card when the two venue dates disagree.
func (c *SportPalace) confirmDate(ctx context.Context, raw string, event collector.Event, listingDate time.Time, result *collector.Result) (collector.Event, string, bool) {
	const origin = "https://ticketpro.by"
	link := sportTicketLink(raw)
	if link == nil {
		result.Stats.Broken++
		return collector.Event{}, "", false
	}
	slug := sportTicketPath.FindStringSubmatch(link.Path)[1]
	path := "/ru/event/" + slug
	seller := listingSource{origin: origin, path: path, client: c.client, agent: c.agent}
	page, err := seller.load(ctx, &result.Stats)
	if err != nil {
		result.Stats.DetailsFailed++
		return collector.Event{}, "", false
	}
	confirmed, status, err := jsonld.ParseLinkedTicket(page, origin+path)
	date := confirmed.StartsAt.In(c.location).Format(time.DateOnly)
	if err != nil || len(confirmed.CityHints) == 0 || !strings.EqualFold(confirmed.CityHints[0], c.city) ||
		!strings.EqualFold(confirmed.VenueName, event.VenueName) || !strings.EqualFold(confirmed.Address, event.Address) ||
		sportTitleKey(event.Title) == "" || sportTitleKey(confirmed.Title) != sportTitleKey(event.Title) ||
		(date != listingDate.Format(time.DateOnly) && date != event.StartsAt.Format(time.DateOnly)) {
		result.Stats.Broken++
		return collector.Event{}, "", false
	}
	return confirmed, status, true
}

func sportTitleKey(title string) string {
	return strings.TrimPrefix(strings.ToLower(strings.Join(strings.Fields(title), " ")), "концерт ")
}

func sportStart(value string, location *time.Location) time.Time {
	fields := sportDate.FindStringSubmatch(value)
	if len(fields) != 5 {
		return time.Time{}
	}
	year, _ := strconv.Atoi(fields[3])
	month := russianGenitiveMonth[strings.ToLower(fields[2])]
	if year == 0 || month == 0 {
		return time.Time{}
	}
	return localCalendarStart(time.Date(year, month, 1, 0, 0, 0, 0, location), fields[1], fields[2], fields[4])
}

func sportFields(panel *html.Node) map[string]string {
	values := map[string]string{}
	if panel == nil {
		return values
	}
	for row := range panel.ChildNodes() {
		if !hasClass(row, "announcement__icons") {
			continue
		}
		icon := attribute(findElement(row, "img"), "src")
		_, name, _ := strings.Cut(icon, "/anonsi/")
		values[name] = nodeText(findClass(row, "announcement__name"))
	}
	return values
}

func sportTicket(raw string, start time.Time) string {
	if ticket := stageTicketURL(raw); ticket != "" {
		return ticket
	}
	link := sportTicketLink(raw)
	if link == nil {
		return ""
	}
	if date := sportTicketDate.FindStringSubmatch(link.Path); len(date) == 4 {
		day, _ := strconv.Atoi(date[1])
		if day != start.Day() || date[2] != latinMonth[start.Month()] || date[3] != strconv.Itoa(start.Year()) {
			return ""
		}
	}
	return link.String()
}

func sportTicketLink(raw string) *url.URL {
	link, err := url.Parse(raw)
	if err != nil || link.Scheme != "https" || link.User != nil ||
		(link.Host != "www.ticketpro.by" && link.Host != "ticketpro.by") || !sportTicketPath.MatchString(link.Path) {
		return nil
	}
	return link
}
