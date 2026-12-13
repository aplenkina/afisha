package directvenue

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"

	"afisha/internal/collector"

	"golang.org/x/net/html"
)

const (
	minskConcertAlisaPath = "/afisha/detyam/priklyuchenie-alisy-v-kosmose-missiya-novyy-god/"
	alisaOrigin           = "https://sparkle.by"
	alisaProgramPath      = "/alisa/"
)

var (
	alisaDays      = regexp.MustCompile(`(?ms)^[ \t]*const days\s*=\s*\[(.*?)^[ \t]*\];`)
	alisaDayRow    = regexp.MustCompile(`^\s*\["(\d{4}-\d{2}-\d{2})",\s*(\[[^\[\]]+\])(?:,\s*\{[^{}]*\})?\s*\],?\s*$`)
	alisaTicketpro = regexp.MustCompile(`(?m)^\s*const TICKETPRO_EVENTS\s*=\s*(\{[^{}]*\})\s*;`)
)

type alisaSession struct {
	start    time.Time
	ticketID string
}

func (c *MinskConcert) readAlisa(ctx context.Context, title string, rows concertCardMetadata, now time.Time, result *collector.Result, updates sessionUpdates) {
	venue, address := minskConcertVenue(rows.venue)
	if title == "" || venue == "" {
		result.Stats.Broken++
		return
	}

	promoter := listingSource{origin: alisaOrigin, path: alisaProgramPath, agent: c.agent, client: c.client}
	rules, err := promoter.client.Robots(ctx, promoter.origin, promoter.agent)
	if err != nil {
		result.Stats.DetailsFailed++
		return
	}
	page, err := promoter.loadWithRules(ctx, &result.Stats, rules)
	if err != nil {
		return
	}
	promoter.path = alisaScriptPath(page)
	if promoter.path == "" {
		result.Stats.Broken++
		return
	}
	script, err := promoter.loadWithRules(ctx, &result.Stats, rules)
	if err != nil {
		return
	}
	sessions, err := parseAlisaSchedule(script, c.location)
	if err != nil {
		result.Stats.Broken++
		return
	}

	priceMin, priceMax := concertPrice(rows.price)
	for _, session := range sessions {
		if !inStageWindow(session.start, now, &result.Stats) {
			continue
		}
		id := sessionHash(minskConcertAlisaPath + "|ticketpro:" + session.ticketID)
		event := collector.Event{
			ExternalID: id, Slug: c.slug + "-" + id, Title: title,
			SourceURL:     alisaOrigin + alisaProgramPath + "#schedule",
			TicketURL:     "https://ticketpro.by/ru/widget-entry/event/" + session.ticketID,
			CategoryAlias: "theatre", VenueName: venue, Address: address, StartsAt: session.start,
			PriceMin: priceMin, PriceMax: priceMax,
		}
		event = c.observed(event, rows.venue, now)
		event.Observation.PriceMin = priceMin
		event.Observation.PriceMax = priceMax
		updates.add(result, event)
	}
}

func alisaScriptPath(body []byte) string {
	root, err := html.Parse(bytes.NewReader(body))
	if err != nil {
		return ""
	}
	for node := range root.Descendants() {
		if node.Type != html.ElementNode || node.Data != "script" {
			continue
		}
		path := sourcePath(alisaOrigin+alisaProgramPath, attribute(node, "src"))
		parsed, err := url.Parse(path)
		if err == nil && parsed.Path == alisaProgramPath+"app.js" {
			return path
		}
	}
	return ""
}

// Read the two data literals that drive the published programme without executing the script.
func parseAlisaSchedule(script []byte, loc *time.Location) ([]alisaSession, error) {
	grid, mapping := alisaDays.FindSubmatch(script), alisaTicketpro.FindSubmatch(script)
	var ticketIDs map[string]json.Number
	if len(grid) != 2 || len(mapping) != 2 || json.Unmarshal(mapping[1], &ticketIDs) != nil {
		return nil, fmt.Errorf("не найдены расписание «Приключения Алисы» и билеты Ticketpro")
	}
	var sessions []alisaSession
	seen := map[string]bool{}
	for _, line := range strings.Split(strings.TrimSpace(string(grid[1])), "\n") {
		row := alisaDayRow.FindStringSubmatch(line)
		var clocks []string
		if len(row) != 3 || json.Unmarshal([]byte(row[2]), &clocks) != nil || len(clocks) == 0 {
			return nil, fmt.Errorf("не распознана строка расписания «Приключения Алисы»")
		}
		for _, clock := range clocks {
			key := row[1] + " " + clock
			start, err := time.ParseInLocation(time.DateOnly+" 15:04", key, loc)
			ticketID := ticketIDs[key].String()
			if err != nil || !ticketSessionID.MatchString(ticketID) || ticketID == "0" || seen[ticketID] {
				return nil, fmt.Errorf("некорректный сеанс или билет Ticketpro для %q", key)
			}
			seen[ticketID] = true
			sessions = append(sessions, alisaSession{start: start, ticketID: ticketID})
		}
	}
	return sessions, nil
}
