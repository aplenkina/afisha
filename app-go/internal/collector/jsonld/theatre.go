package jsonld

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"

	"afisha/internal/collector"

	"github.com/temoto/robotstxt"
)

const (
	theatreOrigin = "https://newtheatre.by"
	theatreBill   = "/events"
	theatreSlug   = "new-drama-theatre"
)

var theatreSessionID = regexp.MustCompile(`^session-[0-9]{1,20}$`)

type theatreClient interface {
	Get(context.Context, string) ([]byte, error)
	Robots(context.Context, string, string) (*robotstxt.Group, error)
}

type TheatreCalendar struct {
	name, agent string
	client      theatreClient
}

func NewTheatreCalendar(name, agent string, client theatreClient) *TheatreCalendar {
	return &TheatreCalendar{name: name, agent: agent, client: client}
}

func (c *TheatreCalendar) Slug() string    { return theatreSlug }
func (c *TheatreCalendar) Name() string    { return c.name }
func (c *TheatreCalendar) BaseURL() string { return theatreOrigin }

func (c *TheatreCalendar) Collect(ctx context.Context) (collector.Result, error) {
	result := collector.Result{Stats: collector.Stats{PagesTotal: 1}}
	rules, err := c.client.Robots(ctx, theatreOrigin, c.agent)
	if err != nil {
		return result, err
	}
	if rules != nil && !rules.Test(theatreBill) {
		result.Stats.PagesBlocked++
		return result, fmt.Errorf("афиша театра закрыта в robots.txt")
	}
	body, err := c.client.Get(ctx, theatreOrigin+theatreBill)
	if err != nil {
		result.Stats.PagesFailed++
		return result, err
	}
	result.Stats.PagesLoaded++
	return c.parse(body, time.Now(), result)
}

func (c *TheatreCalendar) parse(body []byte, now time.Time, result collector.Result) (collector.Result, error) {
	until := now.AddDate(0, 0, 14)
	var lastDay time.Time
	found := false
	details := theatreSessionDetailsByID(body)
	byID := map[string]collector.Event{}
	var order []string
	for _, script := range ldJSON.FindAllSubmatch(body, -1) {
		for _, node := range eventNodes(graphNodes(script[1])) {
			var kind struct {
				Type string `json:"@type"`
			}
			if json.Unmarshal(node, &kind) != nil || kind.Type != "Event" {
				continue
			}
			found = true
			source, err := decode(string(node))
			if err != nil {
				result.Stats.Broken++
				continue
			}
			event, start, valid := c.theatreEvent(source, now)
			if !valid {
				result.Stats.Broken++
				continue
			}
			if !event.StartsAt.IsZero() {
				details[event.ExternalID].apply(&event)
				start = event.StartsAt
			}
			if !start.IsZero() {
				if start.Before(now) {
					result.Stats.Past++
					continue
				}
				dayEnd := time.Date(start.Year(), start.Month(), start.Day()+1, 0, 0, 0, 0, start.Location())
				if dayEnd.After(lastDay) {
					lastDay = dayEnd
				}
				if !start.Before(until) {
					continue
				}
			}
			if previous, ok := byID[event.ExternalID]; ok {
				if previous.Observation != nil && (previous.Observation.Status != event.Observation.Status ||
					!previous.StartsAt.Equal(event.StartsAt) || previous.SourceURL != event.SourceURL) {
					byID[event.ExternalID] = collector.Event{}
					result.Stats.Broken++
				}
				continue
			}
			order = append(order, event.ExternalID)
			byID[event.ExternalID] = event
		}
	}
	if !found {
		return result, fmt.Errorf("официальная афиша театра не содержит графа сеансов")
	}
	for _, id := range order {
		if event := byID[id]; event.ExternalID != "" {
			result.Events = append(result.Events, event)
		}
	}
	result.AllowEmpty = len(result.Events) == 0 && result.Stats.Broken == 0
	if lastDay.After(now) && result.Stats.Broken == 0 {
		if lastDay.Before(until) {
			until = lastDay
		}
		result.Coverage = &collector.ScheduleCoverage{CheckedAt: now, From: now, Until: until}
	}
	return result, nil
}

func (c *TheatreCalendar) theatreEvent(source ldEvent, now time.Time) (collector.Event, time.Time, bool) {
	official, err := url.Parse(source.ID)
	if err != nil || official.Scheme != "https" || official.Host != "newtheatre.by" || official.User != nil ||
		!strings.HasPrefix(official.Path, "/repertoire/") || official.RawQuery != "" ||
		!theatreSessionID.MatchString(official.Fragment) || (source.URL != "" && source.URL != source.ID) {
		return collector.Event{}, time.Time{}, false
	}

	observation := &collector.Observation{SourceName: c.name, URL: source.ID, CheckedAt: now, SourceStatus: source.Status}
	event := collector.Event{ExternalID: official.Fragment, SourceURL: source.ID, Observation: observation}
	start, startErr := time.Parse(time.RFC3339, source.StartDate)
	switch source.Status {
	case "https://schema.org/EventCancelled", "https://schema.org/EventPostponed":
		observation.Status = collector.ObservedCancelled
		observation.Notice = "Театр подтвердил отмену сеанса."
		if strings.HasSuffix(source.Status, "EventPostponed") {
			observation.Status = collector.ObservedPostponed
			observation.Notice = "Театр сообщил о переносе сеанса."
		}
		observation.StatusURL = source.ID
		return event, start, source.StartDate == "" || startErr == nil
	case "https://schema.org/EventScheduled", "https://schema.org/EventRescheduled":
	default:
		return collector.Event{}, time.Time{}, false
	}
	if startErr != nil || strings.TrimSpace(source.Location.Address.Locality) != "Минск" ||
		strings.TrimSpace(source.Location.Address.Street) == "" || strings.TrimSpace(source.Location.Name) == "" {
		return collector.Event{}, time.Time{}, false
	}
	source.URL = source.ID
	item, err := toEvent(source, map[string]string{"repertoire": "theatre"})
	if err != nil || !item.StartsAt.Equal(start) || (item.EndsAt != nil && !item.EndsAt.After(start)) {
		return collector.Event{}, time.Time{}, false
	}
	item.ExternalID = event.ExternalID
	item.Slug = theatreSlug + "-" + event.ExternalID
	item.TicketURL = ""
	if ticket, err := url.Parse(source.Offers.URL); err == nil && ticket.Scheme == "https" && ticket.Host != "" && ticket.User == nil {
		item.TicketURL = source.Offers.URL
	}
	if source.Offers.Currency != "BYN" {
		item.PriceMin, item.PriceMax, item.IsFree = nil, nil, false
	}
	observation.Title = item.Title
	observation.DirectSchedule = true
	observation.Status = collector.ObservedScheduled
	observation.Venue, observation.Address = item.VenueName, item.Address
	observation.StartsAt = item.StartsAt.Format(time.RFC3339)
	if item.EndsAt != nil {
		observation.EndsAt = item.EndsAt.Format(time.RFC3339)
	}
	if strings.HasSuffix(source.Offers.Availability, "/OutOfStock") || strings.HasSuffix(source.Offers.Availability, "/SoldOut") {
		observation.Status = collector.ObservedSoldOut
	}
	observation.Availability = source.Offers.Availability
	observation.PriceMin, observation.PriceMax = item.PriceMin, item.PriceMax
	item.Observation = observation
	return item, start, true
}
