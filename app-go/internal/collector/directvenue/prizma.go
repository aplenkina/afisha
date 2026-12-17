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

const prizmaVenue = "Prizma Cinema"

var (
	prizmaFilmPath = regexp.MustCompile(`^/[a-z0-9-]+(?:\.[a-z0-9-]+)*/$`)
	prizmaSession  = regexp.MustCompile(`^[a-f0-9]{24}$`)
)

type Prizma struct {
	listingSource
	location *time.Location
}

func NewPrizma(name, city, agent string, client sourceClient, location *time.Location) *Prizma {
	return &Prizma{listingSource: listingSource{
		slug: "prizma-cinema", name: name, city: city, origin: "https://prizmacinema.by",
		path: "/raspisanie-seansov/", agent: agent, client: client,
	}, location: location}
}

func (c *Prizma) Collect(ctx context.Context) (collector.Result, error) {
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

func (c *Prizma) parse(ctx context.Context, body []byte, now time.Time, rules *robotstxt.Group, result collector.Result) (collector.Result, error) {
	root, err := html.Parse(bytes.NewReader(body))
	if err != nil {
		return result, err
	}
	now = now.In(c.location)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, c.location)
	if attribute(findClass(root, "filter__dateinput"), "value") != today.Format("2006-01-02") {
		return result, fmt.Errorf("афиша Prizma Cinema не подтверждает текущую дату")
	}
	calendar := findClass(root, "films__row")
	if calendar == nil || findClass(calendar, "films__item") == nil {
		return result, fmt.Errorf("не найдены карточки фильмов Prizma Cinema")
	}
	cards := prizmaCards(calendar)
	for _, path := range []string{"/", "/prizma-cinema-mood/"} {
		page := c.listingSource
		page.path = path
		body, err := page.loadWithRules(ctx, &result.Stats, rules)
		if err != nil {
			return result, err
		}
		root, err := html.Parse(bytes.NewReader(body))
		if err != nil {
			return result, err
		}
		if path == "/" {
			cards = append(cards, prizmaCards(root)...)
			continue
		}
		times := findClass(root, "card__time")
		if times == nil {
			return result, fmt.Errorf("не найдено расписание Prizma Cinema Mood")
		}
		for link := range times.Descendants() {
			if link.Data == "a" && hasClass(link, "card__time-item") {
				cards = append(cards, prizmaCard{attribute(link, "href"), nodeText(link)})
			}
		}
	}
	updates := sessionUpdates{}
	seen := map[string]bool{}
	for _, card := range cards {
		path := sourcePath(c.origin, card.href)
		if path == "/prizma-cinema-mood/" {
			continue
		}
		title := card.title
		if !prizmaFilmPath.MatchString(path) || title == "" {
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
		c.readFilm(ctx, path, title, today, now, &result, updates)
	}
	discardConflicts(&result)
	result.AllowEmpty = len(result.Events) == 0 && result.Stats.Broken == 0 &&
		result.Stats.DetailsFailed == 0 && result.Stats.PagesBlocked == 0
	return result, nil
}

type prizmaCard struct {
	href, title string
}

func prizmaCards(root *html.Node) []prizmaCard {
	var cards []prizmaCard
	for card := range root.Descendants() {
		switch {
		case hasClass(card, "films__item"):
			link := findClass(card, "films__link")
			title := findClass(findClass(card, "films__overlay"), "films__title")
			cards = append(cards, prizmaCard{attribute(link, "href"), nodeText(title)})
		case hasClass(card, "mainslider__item"):
			link := findElement(findClass(card, "card__btns"), "a")
			title := findClass(card, "h1")
			cards = append(cards, prizmaCard{attribute(link, "href"), nodeText(title)})
		}
	}
	return cards
}

func (c *Prizma) readFilm(ctx context.Context, path, title string, today, now time.Time, result *collector.Result, updates sessionUpdates) {
	filmURL := c.origin + path
	body, err := c.client.Get(ctx, filmURL)
	if err != nil {
		result.Stats.DetailsFailed++
		return
	}
	root, err := html.Parse(bytes.NewReader(body))
	if err != nil {
		result.Stats.DetailsFailed++
		return
	}
	times := findClass(root, "card__time")
	if times == nil || !strings.EqualFold(title, nodeText(findElement(findClass(root, "card__toptext"), "h1"))) {
		result.Stats.Broken++
		return
	}
	if findClass(times, "card__time-block") == nil {
		if !strings.Contains(nodeText(times), "Нет доступных сеансов") {
			result.Stats.Broken++
		}
		return
	}
	last := time.Time{}
	for block := range times.ChildNodes() {
		if !hasClass(block, "card__time-block") {
			continue
		}
		date := prizmaDate(nodeText(findClass(block, "card__time-day")), today)
		if date.Before(today) || !date.After(last) {
			result.Stats.Broken++
			continue
		}
		last = date
		if date.After(today.AddDate(0, 0, stageWindowDays)) {
			continue
		}
		c.readTimes(block, date, now, title, filmURL, result, updates)
	}
}

func (c *Prizma) readTimes(block *html.Node, day, now time.Time, title, filmURL string, result *collector.Result, updates sessionUpdates) {
	for slot := range block.Descendants() {
		if !hasClass(slot, "card__time-item") {
			continue
		}
		hm, err := time.Parse("15:04", nodeText(slot))
		id := attribute(slot, "data-seance-id")
		if err != nil || !prizmaSession.MatchString(id) || attribute(slot, "data-current-cinema-id") != "9679" {
			result.Stats.Broken++
			continue
		}
		start := day.Add(time.Duration(hm.Hour())*time.Hour + time.Duration(hm.Minute())*time.Minute)
		if !inStageWindow(start, now, &result.Stats) {
			continue
		}
		event := collector.Event{
			ExternalID: id, Slug: c.slug + "-" + id, Title: title,
			SourceURL: filmURL, CategoryAlias: "cinema", VenueName: prizmaVenue,
			Address: "пр-т Партизанский, 79", StartsAt: start,
		}
		updates.add(result, c.observed(event, prizmaVenue, now))
	}
}

func prizmaDate(label string, today time.Time) time.Time {
	switch strings.ToLower(label) {
	case "сегодня":
		return today
	case "завтра":
		return today.AddDate(0, 0, 1)
	}
	weekday, date, ok := strings.Cut(label, ", ")
	day, month, hasMonth := strings.Cut(date, " ")
	if !ok || !hasMonth {
		return time.Time{}
	}
	return stageStart(stageMonth(month, today), day, month, weekday, "00:00")
}
