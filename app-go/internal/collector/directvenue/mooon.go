package directvenue

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"afisha/internal/collector"

	"golang.org/x/net/html"
)

const mooonOrigin = "https://mooon.by"

type Mooon struct {
	listingSource
	location *time.Location
}

func NewMooon(name, city, agent string, client sourceClient, location *time.Location) *Mooon {
	return &Mooon{listingSource: listingSource{
		slug: "mooon-minsk", name: name, city: city, origin: mooonOrigin, path: "/afisha/minsk", agent: agent, client: client,
	}, location: location}
}

type mooonShow struct {
	ID            int64
	EventID       int64
	CityID        int
	Cinema        string
	CinemaAddress string
	Start         string
	Timestamp     string
	End           string
	Duration      int
	NoSeats       bool
	Auditorium    struct{ Name string }
}

type mooonProgram struct {
	ID          int64
	Title       string
	Available   bool
	PrivateClub bool
	Business    bool
	Shows       []mooonShow
}

type mooonPage struct {
	Props struct {
		PageProps struct {
			City struct {
				ID      int
				CityKey string
			}
			Events []mooonProgram
		}
	}
}

func (c *Mooon) Collect(ctx context.Context) (collector.Result, error) {
	var result collector.Result
	body, err := c.load(ctx, &result.Stats)
	if err != nil {
		return result, err
	}
	return c.parse(body, time.Now(), result)
}

func (c *Mooon) parse(body []byte, now time.Time, result collector.Result) (collector.Result, error) {
	root, err := html.Parse(bytes.NewReader(body))
	if err != nil {
		return result, err
	}
	var page mooonPage
	for node := range root.Descendants() {
		if node.Type == html.ElementNode && node.Data == "script" && attribute(node, "id") == "__NEXT_DATA__" && node.FirstChild != nil {
			if err := json.Unmarshal([]byte(node.FirstChild.Data), &page); err != nil {
				return result, fmt.Errorf("данные афиши mooon: %w", err)
			}
			break
		}
	}
	props := page.Props.PageProps
	if props.City.CityKey != "minsk" || props.City.ID <= 0 || props.Events == nil {
		return result, fmt.Errorf("в данных mooon не найдена афиша Минска")
	}

	local := now.In(c.location)
	tonight := time.Date(local.Year(), local.Month(), local.Day()+1, 0, 0, 0, 0, c.location)
	until := local.AddDate(0, 0, 14)
	updates := sessionUpdates{}
	todayFound := false
	for _, program := range props.Events {
		if !program.Available || program.PrivateClub {
			continue
		}
		for _, show := range program.Shows {
			if show.CityID != props.City.ID || show.EventID != program.ID {
				result.Stats.Broken++
				continue
			}
			start, ok := c.showStart(show)
			switch {
			case !ok:
				result.Stats.Broken++
			case start.Before(now):
				result.Stats.Past++
			case start.Before(until):
				event, ok := c.showEvent(program, show, start, now)
				if !ok {
					result.Stats.Broken++
					continue
				}
				updates.add(&result, event)
				todayFound = todayFound || start.Before(tonight)
			}
		}
	}
	discardConflicts(&result)
	if todayFound && result.Stats.Broken == 0 {
		result.Coverage = &collector.ScheduleCoverage{CheckedAt: now, From: now, Until: tonight}
	}
	result.AllowEmpty = len(result.Events) == 0 && result.Stats.Broken == 0
	return result, nil
}

func (c *Mooon) showStart(show mooonShow) (time.Time, bool) {
	instant, err := time.Parse(time.RFC3339, show.Timestamp)
	if err != nil {
		return time.Time{}, false
	}
	wallClock, err := time.Parse(time.RFC3339, show.Start)
	if err != nil {
		return time.Time{}, false
	}
	// The mirrored UTC fields can both contain the cinema's displayed local clock.
	if instant.Equal(wallClock) && strings.HasSuffix(show.Timestamp, "Z") && strings.HasSuffix(show.Start, "Z") {
		return time.Date(wallClock.Year(), wallClock.Month(), wallClock.Day(), wallClock.Hour(),
			wallClock.Minute(), wallClock.Second(), wallClock.Nanosecond(), c.location), true
	}

	start := instant.In(c.location)
	// The older format sends the instant separately from the displayed local clock.
	const clock = "2006-01-02T15:04:05"
	return start, start.Format(clock) == wallClock.Format(clock)
}

func (c *Mooon) showEvent(program mooonProgram, show mooonShow, start, now time.Time) (collector.Event, bool) {
	title := strings.TrimSpace(program.Title)
	venue := strings.TrimSpace(show.Cinema)
	address := strings.TrimSpace(show.CinemaAddress)
	hall := strings.TrimSpace(show.Auditorium.Name)
	if show.ID <= 0 || title == "" || venue == "" || address == "" || hall == "" {
		return collector.Event{}, false
	}

	category := "cinema"
	if program.Business {
		category = "business"
	}
	var ends *time.Time
	if show.Duration > 0 && show.Duration < 24*60*60 {
		end := start.Add(time.Duration(show.Duration) * time.Second)
		if wallEnd, err := time.Parse(time.RFC3339, show.End); err == nil &&
			end.Format("2006-01-02T15:04:05") == wallEnd.Format("2006-01-02T15:04:05") {
			ends = &end
		}
	}
	id := strconv.FormatInt(show.ID, 10)
	event := c.observed(collector.Event{
		ExternalID: id, Slug: c.slug + "-" + id, Title: title,
		SourceURL: c.origin + c.path, CategoryAlias: category, VenueName: venue, Address: address,
		StartsAt: start, EndsAt: ends,
	}, venue+", "+hall, now)
	if show.NoSeats {
		event.Observation.Status = collector.ObservedSoldOut
	}
	return event, true
}
