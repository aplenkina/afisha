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
	artelTicketPage = "https://bezkassira.by/mir-severnogo-vozrozhdeniya-bosh-dyurer-brejgel-minsk-236564/"
	artelShowTitle  = "Босх. Дюрер. Брейгель. Тайны земных наслаждений"
)

var (
	artelSessionLine = regexp.MustCompile(`^(Пн|Вт|Ср|Чт|Пт|Сб|Вс), ([0-9]{1,2}) декабря ([0-9]{2}:[0-9]{2}(?:/[0-9]{2}:[0-9]{2})*)$`)
	artelPrice       = regexp.MustCompile(`^([1-9][0-9]*(?:\.[0-9]{2})?) BYN$`)
	artelWeekdays    = [...]string{"Вс", "Пн", "Вт", "Ср", "Чт", "Пт", "Сб"}
)

type Artel struct {
	listingSource
	location *time.Location
}

func NewArtel(name, city, agent string, client sourceClient, location *time.Location) *Artel {
	return &Artel{listingSource: listingSource{
		slug: "artel-vekarta-minsk", name: name, city: city, origin: "https://vekarta.org",
		path: "/", agent: agent, client: client,
	}, location: location}
}

func (c *Artel) Collect(ctx context.Context) (collector.Result, error) {
	return c.collect(ctx, time.Now())
}

func (c *Artel) collect(ctx context.Context, now time.Time) (collector.Result, error) {
	var result collector.Result
	edition := time.Date(2026, time.December, 1, 0, 0, 0, 0, c.location)
	if !now.Before(edition.AddDate(0, 1, 0)) {
		result.AllowEmpty = true
		return result, nil
	}
	body, err := c.load(ctx, &result.Stats)
	if err != nil {
		return result, err
	}
	return c.parse(body, edition, now, result)
}

func (c *Artel) parse(body []byte, edition, now time.Time, result collector.Result) (collector.Result, error) {
	root, err := html.Parse(bytes.NewReader(body))
	if err != nil {
		return result, err
	}
	// The linked exhibition is dated December 2026. Individual schedule rows omit the year.
	low, high := artelTicketPrices(root)
	pageTitle := nodeText(findElement(root, "title"))
	if !strings.Contains(pageTitle, artelShowTitle) || low == nil || high == nil {
		return result, fmt.Errorf("не подтверждена выставка или её тарифы на сайте VEKARTA")
	}
	schedule := findArtelSchedule(root)
	if schedule == nil || !strings.Contains(concertBlockText(schedule), "Продолжительность экскурсии: 1 час") {
		return result, fmt.Errorf("не найдено расписание часовых экскурсий VEKARTA")
	}

	updates := sessionUpdates{}
	for cell := range schedule.ChildNodes() {
		if strings.HasPrefix(nodeTextFromArtelCell(cell), "Как попасть на экскурсию:") {
			break
		}
		if cell.Type == html.TextNode {
			c.readArtelLine(strings.TrimSpace(cell.Data), edition, now, low, high, &result, updates)
		}
	}
	discardConflicts(&result)
	if len(result.Events) == 0 && result.Stats.Past == 0 && result.Stats.Broken == 0 {
		return result, fmt.Errorf("расписание экскурсий VEKARTA пустое")
	}
	result.AllowEmpty = len(result.Events) == 0 && result.Stats.Broken == 0
	return result, nil
}

func nodeTextFromArtelCell(cell *html.Node) string {
	if cell.Type == html.TextNode {
		return strings.TrimSpace(cell.Data)
	}
	return nodeText(cell)
}

func findArtelSchedule(root *html.Node) *html.Node {
	for node := range root.Descendants() {
		if hasClass(node, "tn-atom") && strings.Contains(concertBlockText(node), "Как попасть на экскурсию:") {
			return node
		}
	}
	return nil
}

func artelTicketPrices(root *html.Node) (low, high *string) {
	for card := range root.Descendants() {
		if !hasClass(card, "t774__content") {
			continue
		}
		link := findElement(findClass(card, "t-card__title"), "a")
		if attribute(link, "href") != artelTicketPage {
			continue
		}
		price := artelPrice.FindStringSubmatch(nodeText(findElement(findClass(card, "t-card__descr"), "strong")))
		if price == nil {
			continue
		}
		switch nodeText(link) {
		case "Льготный билет":
			low = &price[1]
		case "Взрослый билет":
			high = &price[1]
		}
	}
	return low, high
}

func (c *Artel) readArtelLine(line string, edition, now time.Time, low, high *string, result *collector.Result, updates sessionUpdates) {
	if line == "" {
		return
	}
	fields := artelSessionLine.FindStringSubmatch(line)
	if fields == nil {
		result.Stats.Broken++
		return
	}
	for clock := range strings.SplitSeq(fields[3], "/") {
		start := localCalendarStart(edition, fields[2], "декабря", clock)
		if start.IsZero() || artelWeekdays[start.Weekday()] != fields[1] {
			result.Stats.Broken++
			continue
		}
		end := start.Add(time.Hour)
		if !end.After(now) {
			result.Stats.Past++
			continue
		}
		id := "236564-" + start.Format("200601021504")
		event := collector.Event{ExternalID: id, Slug: c.slug + "-" + id, Title: artelShowTitle,
			SourceURL: c.origin + "/#2", TicketUnchecked: true, CategoryAlias: "tour",
			VenueName: "Галерея «Артель»", Address: "проспект Независимости, 58/1-6",
			StartsAt: start, EndsAt: &end, PriceMin: low, PriceMax: high}
		event = c.observed(event, event.VenueName, now)
		event.Observation.PriceMin, event.Observation.PriceMax = low, high
		updates.add(result, event)
	}
}
