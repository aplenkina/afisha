package jsonld

import (
	"fmt"
	"testing"
	"time"

	"afisha/internal/collector"
)

func theatreFixture(id, start, end, status, availability string) string {
	address := "https://newtheatre.by/repertoire/vecher#session-" + id
	return fmt.Sprintf(`{"@type":"Event","@id":%q,"url":%q,"name":"Вечер","startDate":%q,"endDate":%q,
		"eventStatus":%q,"location":{"name":"Новый драматический театр","address":{"streetAddress":"ул. Лизы Чайкиной, 16","addressLocality":"Минск"}},
		"offers":{"url":"https://saleframe.24afisha.by/?sid=1","price":35,"priceCurrency":"BYN","availability":%q}}`,
		address, address, start, end, "https://schema.org/"+status, "https://schema.org/"+availability)
}

func TestTheatreCalendarSessionIdentityAndStatus(t *testing.T) {
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	source := NewTheatreCalendar("Театр", "", nil)
	parse := func(events string) collector.Result {
		t.Helper()
		page := []byte(`<script type="application/ld+json">{"@graph":[{"@type":"WebPage"},{"@type":["Organization","LocalBusiness"]},` + events + `]}</script>`)
		result, err := source.parse(page, now, collector.Result{})
		if err != nil || result.Stats.Broken != 0 {
			t.Fatalf("unexpected parse result: %+v, %v", result, err)
		}
		return result
	}
	initial := theatreFixture("500", "2026-12-02T19:00:00+03:00", "2026-12-02T21:00:00+03:00", "EventScheduled", "InStock")
	other := theatreFixture("501", "2026-12-03T19:00:00+03:00", "2026-12-03T21:00:00+03:00", "EventScheduled", "OutOfStock")
	result := parse(initial + "," + other)
	if len(result.Events) != 2 || result.Coverage == nil || result.Coverage.Until.Format(time.RFC3339) != "2026-12-04T00:00:00+03:00" {
		t.Fatalf("unexpected session count or coverage: %+v", result)
	}
	first, second := result.Events[0], result.Events[1]
	if first.ExternalID != "session-500" || second.ExternalID != "session-501" ||
		first.Observation.VerifiedForPublication || second.Observation.Status != collector.ObservedSoldOut ||
		first.PriceMin == nil || *first.PriceMin != "35" || first.Observation.EndsAt != "2026-12-02T21:00:00+03:00" {
		t.Fatalf("unexpected source events: %+v, %+v", first, second)
	}
	moved := parse(theatreFixture("500", "2026-12-04T19:00:00+03:00", "2026-12-04T21:00:00+03:00", "EventRescheduled", "InStock"))
	if len(moved.Events) != 1 || moved.Events[0].ExternalID != first.ExternalID ||
		!moved.Events[0].StartsAt.Equal(first.StartsAt.AddDate(0, 0, 2)) {
		t.Fatalf("move didn't preserve session identity: %+v", moved)
	}
	cancelled := parse(theatreFixture("500", "", "", "EventCancelled", "OutOfStock"))
	if len(cancelled.Events) != 1 || cancelled.Events[0].ExternalID != first.ExternalID || cancelled.Events[0].Title != "" ||
		cancelled.Events[0].Observation.Status != collector.ObservedCancelled || cancelled.Events[0].Observation.StatusURL != first.SourceURL {
		t.Fatalf("explicit cancellation was lost: %+v", cancelled)
	}
}

func TestTheatreCalendarUsesPublicTicketInventory(t *testing.T) {
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	source := NewTheatreCalendar("Театр", "", nil)
	// The second session is present in the page data with a different time.
	const inventory = `<script type="application/json" id="__NUXT_DATA__">[
		["ShallowReactive",1], {"data":18}, {"afisha-all-sessions-v5":3}, {"data":4}, [5,15],
		{"id":6,"date_time":7,"time_str":8,"is_sale_open":9,"available_tickets":10,"min_price":11,"max_price":12},
		500,"2026-12-02T16:00:10Z","19:00",true,0,3500,4500,null,null,
		{"id":16,"date_time":17,"time_str":8,"is_sale_open":9,"available_tickets":10,"min_price":11,"max_price":12},
		501,"2026-12-04T16:00:10Z",["ShallowReactive",2]
	]</script>`
	first := theatreFixture("500", "2026-12-02T19:00:10+03:00", "2026-12-02T21:00:10+03:00", "EventScheduled", "InStock")
	second := theatreFixture("501", "2026-12-03T19:00:00+03:00", "2026-12-03T21:00:00+03:00", "EventScheduled", "InStock")
	body := []byte(`<script type="application/ld+json">{"@graph":[` + first + "," + second + `]}</script>` + inventory)
	result, err := source.parse(body, now, collector.Result{})
	if err != nil || len(result.Events) != 2 || result.Stats.Broken != 0 {
		t.Fatalf("unexpected result: %+v, %v", result, err)
	}
	soldOut, unchanged := result.Events[0], result.Events[1]
	if soldOut.Observation.Status != collector.ObservedSoldOut || soldOut.Observation.Availability != "https://schema.org/SoldOut" ||
		soldOut.StartsAt.Format(time.RFC3339) != "2026-12-02T19:00:00+03:00" || soldOut.Observation.StartsAt != soldOut.StartsAt.Format(time.RFC3339) ||
		soldOut.EndsAt == nil || soldOut.Observation.EndsAt != "2026-12-02T21:00:00+03:00" ||
		soldOut.PriceMax == nil || *soldOut.PriceMax != "45.00" || soldOut.Observation.PriceMax != soldOut.PriceMax {
		t.Fatalf("unexpected sold-out session: %+v, %+v", soldOut, soldOut.Observation)
	}
	if unchanged.Observation.Status != collector.ObservedScheduled || unchanged.PriceMax != nil {
		t.Fatalf("mismatched inventory affected session: %+v, %+v", unchanged, unchanged.Observation)
	}
}
