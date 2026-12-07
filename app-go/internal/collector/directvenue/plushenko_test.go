package directvenue

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestPlushenkoCollectsDistinctSessionsForVerifiedEdition(t *testing.T) {
	const page = "https://plushenko.show/afisha/belosnezhka.html"
	const calendar = `<div class="schedule__list">
		<div class="schedule__card"><div class="schedule__card-date">12 декабря</div><div class="schedule__card-time">13:00</div>
		<div class="schedule__card-location">Минск</div><div class="schedule__card-location">Минск-Арена</div><a href="` + snowWhiteArenaTicket + `"></a></div>
		<div class="schedule__card"><div class="schedule__card-date">12 декабря</div><div class="schedule__card-time">18:00</div>
		<div class="schedule__card-location">Минск</div><div class="schedule__card-location">Минск-Арена</div><a href="` + snowWhiteArenaTicket + `"></a></div>
		<div class="schedule__card"><div class="schedule__card-date">13 декабря</div><div class="schedule__card-time">13:00</div>
		<div class="schedule__card-location">Минск</div><div class="schedule__card-location">Минск-Арена</div><a href="` + snowWhiteArenaTicket + `"></a></div>
		<div class="schedule__card"><div class="schedule__card-date">27 декабря</div><div class="schedule__card-time">12:00</div>
		<div class="schedule__card-location">Тула</div><div class="schedule__card-location">Ледовый дворец</div><a href="https://other.example"></a></div>
	</div>`
	loc := time.FixedZone("Minsk", 3*60*60)
	now := time.Date(2026, 12, 6, 14, 0, 0, 0, loc)
	fixture := scheduleDetailFixture{page: calendar}
	source := NewPlushenko("Белоснежка", "Минск", "", fixture, loc)
	result, err := source.collect(context.Background(), now)
	if err != nil || len(result.Events) != 3 || result.Stats.Broken != 0 || result.Coverage != nil {
		t.Fatalf("unexpected result %+v, %v", result, err)
	}
	starts := []string{"2026-12-12T13:00:00+03:00", "2026-12-12T18:00:00+03:00", "2026-12-13T13:00:00+03:00"}
	for i, event := range result.Events {
		if event.StartsAt.Format(time.RFC3339) != starts[i] || event.TicketURL != snowWhiteArenaTicket ||
			event.VenueName != "Минск-Арена" || event.PriceMin != nil || event.IsFree || !event.Observation.DirectSchedule {
			t.Fatalf("unexpected session %+v", event)
		}
	}
	fixture[page] = strings.ReplaceAll(calendar, "id=277", "id=999")
	result, err = source.collect(context.Background(), now)
	if err != nil || len(result.Events) != 0 || result.Stats.Broken != 3 || result.AllowEmpty {
		t.Fatalf("accepted an unverified edition: %+v, %v", result, err)
	}
	result, err = source.collect(context.Background(), now.AddDate(1, 0, 0))
	if err != nil || len(result.Events) != 0 || !result.AllowEmpty || result.Stats.PagesTotal != 0 {
		t.Fatalf("resurrected an old edition: %+v, %v", result, err)
	}
}
