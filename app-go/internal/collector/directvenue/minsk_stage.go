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

	"golang.org/x/net/html"
)

const stageWindowDays = 14

var (
	stageDuration   = regexp.MustCompile(`^(?:(\d{1,2}) час[аов]*\s*)?(?:(\d{1,2}) минут[аы]?)?$`)
	stageWeekdays   = [...]string{"воскресенье", "понедельник", "вторник", "среда", "четверг", "пятница", "суббота"}
	ticketSessionID = regexp.MustCompile(`^[0-9]{1,18}$`)
	ticketProEvent  = regexp.MustCompile(`^/event/[0-9]{1,18}/?$`)
)

type StageCalendar struct {
	listingSource
	location *time.Location
	read     func(*html.Node, time.Time, collector.Result) (collector.Result, error)
	ticket   func(*html.Node, collector.Event) string
}

func (c *StageCalendar) Collect(ctx context.Context) (collector.Result, error) {
	var result collector.Result
	body, err := c.load(ctx, &result.Stats)
	if err != nil {
		return result, err
	}
	result, err = c.parse(body, time.Now(), result)
	if err == nil && len(result.Events) > 0 {
		c.addTickets(ctx, &result)
	}
	return result, err
}

func (c *StageCalendar) parse(body []byte, now time.Time, result collector.Result) (collector.Result, error) {
	root, err := html.Parse(bytes.NewReader(body))
	if err != nil {
		return result, err
	}
	now = now.In(c.location)
	result, err = c.read(root, now, result)
	if err != nil {
		return result, err
	}
	discardConflicts(&result)
	for i, event := range result.Events {
		event.Slug = c.slug + "-" + event.ExternalID
		event.SourceURL = c.origin + event.SourceURL
		genre := event.Observation.Genre
		event = c.observed(event, event.VenueName, now)
		event.Observation.Genre = genre
		event.Observation.PriceMin = event.PriceMin
		event.Observation.PriceMax = event.PriceMax
		result.Events[i] = event
	}
	result.AllowEmpty = len(result.Events) == 0 && result.Stats.Broken == 0 && result.Stats.Past > 0
	return result, nil
}

func stageStart(month time.Time, dayText, monthName, weekday, clock string) time.Time {
	start := localCalendarStart(month, dayText, monthName, clock)
	if start.IsZero() || !strings.EqualFold(weekday, stageWeekdays[start.Weekday()]) {
		return time.Time{}
	}
	return start
}

func localCalendarStart(month time.Time, dayText, monthName, clock string) time.Time {
	day, err := strconv.Atoi(dayText)
	hm, clockErr := time.Parse("15:04", clock)
	if month.IsZero() || month.Month() != russianGenitiveMonth[strings.ToLower(monthName)] ||
		err != nil || day <= 0 || day > 31 || clockErr != nil {
		return time.Time{}
	}
	start := time.Date(month.Year(), month.Month(), day, hm.Hour(), hm.Minute(), 0, 0, month.Location())
	if start.Month() != month.Month() {
		return time.Time{}
	}
	return start
}

func inStageWindow(start, now time.Time, stats *collector.Stats) bool {
	switch {
	case start.IsZero():
		stats.Broken++
	case start.Before(now):
		stats.Past++
	default:
		return start.Before(now.AddDate(0, 0, stageWindowDays))
	}
	return false
}

func stageEvent(id, title, path, venue, address, category string, start time.Time) collector.Event {
	return collector.Event{
		ExternalID: id, Title: title, SourceURL: path, VenueName: venue, Address: address,
		CategoryAlias: category, StartsAt: start, Observation: &collector.Observation{Status: collector.ObservedScheduled},
	}
}

func (c *StageCalendar) addTickets(ctx context.Context, result *collector.Result) {
	rules, err := c.client.Robots(ctx, c.origin, c.agent)
	if err != nil {
		result.Stats.DetailsFailed++
		for i := range result.Events {
			result.Events[i].TicketUnchecked = true
		}
		return
	}
	documents := make(map[string]*html.Node)
	for i, event := range result.Events {
		path := sourcePath(c.origin, event.SourceURL)
		result.Events[i].TicketUnchecked = true
		if rules != nil && !rules.Test(path) {
			continue
		}
		root, checked := documents[path]
		if !checked {
			body, loadErr := c.client.Get(ctx, event.SourceURL)
			if loadErr == nil {
				root, loadErr = html.Parse(bytes.NewReader(body))
			}
			if loadErr != nil {
				result.Stats.DetailsFailed++
			}
			documents[path] = root
		}
		if root != nil {
			result.Events[i].TicketURL = c.ticket(root, event)
			result.Events[i].TicketUnchecked = false
		}
	}
}

func stageTicketURL(raw string) string {
	ticket, err := url.Parse(raw)
	if err != nil || ticket.Scheme != "https" || ticket.User != nil {
		return ""
	}
	switch ticket.Host {
	case "saleframe.24afisha.by", "saleframe.bycard.by":
		if (ticket.Path == "" || ticket.Path == "/") && ticketSessionID.MatchString(ticket.Query().Get("sid")) {
			return ticket.String()
		}
	case "widget.ticketpro.by":
		if ticketProEvent.MatchString(ticket.Path) && ticketSessionID.MatchString(ticket.Query().Get("widget_id")) {
			return ticket.String()
		}
	}
	return ""
}

func stageEnd(start time.Time, text string) *time.Time {
	value := stageDuration.FindStringSubmatch(text)
	if len(value) != 3 {
		return nil
	}
	hours, _ := strconv.Atoi(value[1])
	minutes, _ := strconv.Atoi(value[2])
	duration := time.Duration(hours*60+minutes) * time.Minute
	if duration <= 0 || duration >= 24*time.Hour {
		return nil
	}
	end := start.Add(duration)
	return &end
}

func russianCalendarDate(day, month, year string, loc *time.Location) time.Time {
	number := russianGenitiveMonth[strings.ToLower(month)]
	period, err := time.ParseInLocation("2006-01", fmt.Sprintf("%s-%02d", year, number), loc)
	if err != nil {
		return time.Time{}
	}
	return localCalendarStart(period, day, month, "00:00")
}
