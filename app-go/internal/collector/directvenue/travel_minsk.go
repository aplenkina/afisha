package directvenue

import (
	"bytes"
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"afisha/internal/collector"

	"golang.org/x/net/html"
)

const travelRoutePrefix = "/tipy_turov/ekskursii_po_minsku/"

var (
	travelDate     = regexp.MustCompile(`Дата:\s*([0-9]{2}\.[0-9]{2}\.[0-9]{4})`)
	travelPrice    = regexp.MustCompile(`Стоимость для (взрослых|детей):\s*([0-9]+\.[0-9]{2})\s*руб\.`)
	travelDuration = regexp.MustCompile(`Продолжительность:\s*([0-9]{1,2})(,5)?\s*ч\.`)
	travelMeeting  = regexp.MustCompile(`(?i)(?:Место отправления|Начало экскурсии)\s*:\s*([0-9]{2}[:.][0-9]{2}(?:,\s*[0-9]{2}[:.][0-9]{2})*)\s*,?\s*(?:г\.\s*)?(?:Минск,\s*)?(Площадь Свободы,?\s*2А|ул\. Сторожовская,?\s*15)`)
)

type TravelMinsk struct {
	listingSource
	location *time.Location
}

func NewTravelMinsk(name, city, agent string, client sourceClient, location *time.Location) *TravelMinsk {
	return &TravelMinsk{listingSource: listingSource{
		slug: "travel-minsk-city", name: name, city: city, origin: "https://travel-minsk.by",
		path: "/kalendar/", agent: agent, client: client,
	}, location: location}
}

func (c *TravelMinsk) Collect(ctx context.Context) (collector.Result, error) {
	var result collector.Result
	rules, err := c.client.Robots(ctx, c.origin, c.agent)
	if err != nil {
		return result, err
	}
	now := time.Now().In(c.location)
	day := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, c.location)
	updates := sessionUpdates{}
	for range 7 {
		if ctx.Err() != nil {
			return result, ctx.Err()
		}
		source := c.listingSource
		source.path += day.Format("02-01-2006") + ".html"
		body, err := source.loadWithRules(ctx, &result.Stats, rules)
		if err == nil {
			if err := c.readDay(body, day, now, source.path, &result, updates); err != nil {
				result.Stats.Broken++
			}
		}
		day = day.AddDate(0, 0, 1)
	}
	if result.Stats.PagesLoaded == 0 {
		return result, fmt.Errorf("не загрузились страницы календаря ТРЭВЕЛ")
	}
	discardConflicts(&result)
	result.AllowEmpty = len(result.Events) == 0 && result.Stats.PagesLoaded == result.Stats.PagesTotal && result.Stats.Broken == 0
	return result, nil
}

func (c *TravelMinsk) readDay(body []byte, day, now time.Time, path string, result *collector.Result, updates sessionUpdates) error {
	root, err := html.Parse(bytes.NewReader(body))
	if err != nil {
		return err
	}
	heading := findElement(root, "h1")
	if nodeText(heading) != "Календарь" {
		return fmt.Errorf("не найдена страница календаря ТРЭВЕЛ")
	}
	for node := heading.NextSibling; node != nil; node = node.NextSibling {
		if node.Type != html.ElementNode || node.Data != "h3" {
			continue
		}
		link := findElement(node, "a")
		route := strings.TrimPrefix(sourcePath(c.origin, attribute(link, "href")), travelRoutePrefix)
		switch route {
		case "obzornaya_ekskursiya_minsk_stolica_respubliki_belarus.html", "minsk_vecherniy_ot_ul_surazhskoy.html":
			var details strings.Builder
			for info := node.NextSibling; info != nil && info.Data != "h3"; info = info.NextSibling {
				details.WriteString(nodeText(info))
				if info.Type == html.TextNode {
					details.WriteString(info.Data)
				}
				details.WriteByte(' ')
			}
			c.addRoute(route, nodeText(link), strings.Join(strings.Fields(details.String()), " "), day, now, path, result, updates)
		}
	}
	return nil
}

func (c *TravelMinsk) addRoute(route, title, details string, day, now time.Time, path string, result *collector.Result, updates sessionUpdates) {
	date := travelDate.FindStringSubmatch(details)
	meetings := travelMeeting.FindAllStringSubmatch(details, -1)
	if title == "" || date == nil || date[1] != day.Format("02.01.2006") || len(meetings) == 0 {
		result.Stats.Broken++
		return
	}
	var low, high *string
	for _, price := range travelPrice.FindAllStringSubmatch(details, -1) {
		switch price[1] {
		case "детей":
			low = &price[2]
		case "взрослых":
			high = &price[2]
		}
	}
	var duration time.Duration
	if value := travelDuration.FindStringSubmatch(details); value != nil {
		hours, _ := strconv.Atoi(value[1])
		duration = time.Duration(hours) * time.Hour
		if value[2] == ",5" {
			duration += 30 * time.Minute
		}
	}
	for _, meeting := range meetings {
		venue, address := "Площадь Свободы", "пл. Свободы, 2А"
		if strings.HasPrefix(strings.ToLower(meeting[2]), "ул.") {
			venue, address = "Гостиница «Беларусь»", "ул. Сторожовская, 15"
		}
		for clock := range strings.SplitSeq(meeting[1], ",") {
			start, err := time.ParseInLocation("2006-01-02 15:04", day.Format(time.DateOnly)+" "+strings.ReplaceAll(strings.TrimSpace(clock), ".", ":"), c.location)
			if err != nil {
				result.Stats.Broken++
				continue
			}
			if start.Before(now) {
				result.Stats.Past++
				continue
			}
			id := sessionHash(route + "|" + address + "|" + start.Format(time.RFC3339))
			event := collector.Event{ExternalID: id, Slug: c.slug + "-" + id, Title: title,
				SourceURL: c.origin + path, CategoryAlias: "tour", TicketUnchecked: true,
				VenueName: venue, Address: address, StartsAt: start, PriceMin: low, PriceMax: high}
			if duration > 0 {
				end := start.Add(duration)
				event.EndsAt = &end
			}
			event = c.observed(event, venue, now)
			event.Observation.PriceMin, event.Observation.PriceMax = low, high
			updates.add(result, event)
		}
	}
}
