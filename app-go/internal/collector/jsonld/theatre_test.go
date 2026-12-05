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
