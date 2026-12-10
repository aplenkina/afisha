package jsonld

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"time"

	"afisha/internal/collector"
)

var theatrePageData = regexp.MustCompile(`(?is)<script\b[^>]*\sid=["']__NUXT_DATA__["'][^>]*>(.*?)</script>`)

type theatreSessionDetails struct {
	start       time.Time
	publicClock string
	saleOpen    bool
	available   *int
	minPrice    *int
	maxPrice    *int
}

// The same public page contains the ticket figures used to render its cards.
// The JSON-LD offers can still say InStock for a sold-out session.
func theatreSessionDetailsByID(page []byte) map[string]theatreSessionDetails {
	data := theatrePageData.FindSubmatch(page)
	var nodes []json.RawMessage
	if len(data) == 0 || json.Unmarshal(data[1], &nodes) != nil || len(nodes) < 2 {
		return nil
	}

	root := theatrePageNode[map[string]int](nodes, 1)
	dataIndex := root["data"]
	wrapper := theatrePageNode[[]json.RawMessage](nodes, dataIndex)
	if len(wrapper) == 2 && string(wrapper[0]) == `"ShallowReactive"` {
		var wrappedIndex int
		if json.Unmarshal(wrapper[1], &wrappedIndex) != nil {
			return nil
		}
		dataIndex = wrappedIndex
	}
	dataNode := theatrePageNode[map[string]int](nodes, dataIndex)
	calendar := theatrePageNode[map[string]int](nodes, dataNode["afisha-all-sessions-v5"])
	indices := theatrePageNode[[]int](nodes, calendar["data"])
	sessions := make(map[string]theatreSessionDetails, len(indices))
	for _, index := range indices {
		record := theatrePageNode[map[string]int](nodes, index)
		id := theatrePageNode[int](nodes, record["id"])
		start, err := time.Parse(time.RFC3339, theatrePageNode[string](nodes, record["date_time"]))
		if id <= 0 || err != nil {
			continue
		}
		sessions["session-"+strconv.Itoa(id)] = theatreSessionDetails{
			start:       start,
			publicClock: theatrePageNode[string](nodes, record["time_str"]),
			saleOpen:    theatrePageNode[bool](nodes, record["is_sale_open"]),
			available:   theatrePageNode[*int](nodes, record["available_tickets"]),
			minPrice:    theatrePageNode[*int](nodes, record["min_price"]),
			maxPrice:    theatrePageNode[*int](nodes, record["max_price"]),
		}
	}
	return sessions
}

func theatrePageNode[T any](nodes []json.RawMessage, index int) T {
	var value T
	if index > 0 && index < len(nodes) {
		_ = json.Unmarshal(nodes[index], &value)
	}
	return value
}

func (d theatreSessionDetails) apply(event *collector.Event) {
	if event.StartsAt.IsZero() || !d.start.Equal(event.StartsAt) {
		return
	}
	observation := event.Observation
	if d.saleOpen && d.available != nil && *d.available == 0 {
		observation.Status = collector.ObservedSoldOut
		observation.Availability = "https://schema.org/SoldOut"
	}
	if d.minPrice != nil && d.maxPrice != nil && *d.minPrice > 0 && *d.maxPrice > *d.minPrice && event.PriceMin != nil {
		publishedMin, priceErr := strconv.ParseFloat(*event.PriceMin, 64)
		pageMin, _ := strconv.ParseFloat(theatrePrice(*d.minPrice), 64)
		if priceErr == nil && publishedMin == pageMin {
			price := theatrePrice(*d.maxPrice)
			event.PriceMax, observation.PriceMax = &price, &price
		}
	}
	if event.StartsAt.In(minsk).Format("15:04") != d.publicClock {
		return
	}
	// The calendar tells visitors the start minute. Some timestamps carry stray seconds.
	start := event.StartsAt.Truncate(time.Minute)
	offset := event.StartsAt.Sub(start)
	event.StartsAt, observation.StartsAt = start, start.Format(time.RFC3339)
	if event.EndsAt != nil && event.EndsAt.Sub(event.EndsAt.Truncate(time.Minute)) == offset {
		end := event.EndsAt.Truncate(time.Minute)
		event.EndsAt, observation.EndsAt = &end, end.Format(time.RFC3339)
	}
}

func theatrePrice(cents int) string {
	return fmt.Sprintf("%d.%02d", cents/100, cents%100)
}
