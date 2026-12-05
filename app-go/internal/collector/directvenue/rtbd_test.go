package directvenue

import (
	"strings"
	"testing"
	"time"

	"afisha/internal/collector"
)

const rtbdBillFixture = `<div class="tce-event-grid"><div class="tce-event-card">
<div class="tce-event-day">02</div><div class="tce-event-month">сту</div>
<div class="tce-event-weekday">Сбт</div><div class="tce-event-time">19:00 - 21:30</div>
<a class="tce-event-title__link" href="/spectacles/kaleka/">Калека з вострава Інішман</a>
<a class="tce-buy-tickets-link" href="https://tce.by/shows.html?base=theatre&amp;data=42">Набыць квіткі</a>
</div></div>`

func TestRTBDChecksWeekdayAcrossYearBoundary(t *testing.T) {
	loc := time.FixedZone("Minsk", 3*60*60)
	now := time.Date(2026, 12, 27, 0, 0, 0, 0, loc)
	source := NewRTBD("РТБД", "Минск", "", nil, loc)

	result, err := source.parse([]byte(rtbdBillFixture), now, collector.Result{})
	if err != nil || len(result.Events) != 1 || result.Stats.Broken != 0 {
		t.Fatalf("unexpected result: %+v, %v", result, err)
	}
	event := result.Events[0]
	if event.StartsAt.Format(time.RFC3339) != "2027-01-02T19:00:00+03:00" || event.EndsAt == nil ||
		event.EndsAt.Format(time.RFC3339) != "2027-01-02T21:30:00+03:00" ||
		event.Observation.EndsAt != "2027-01-02T21:30:00+03:00" || event.Observation.VerifiedForPublication ||
		event.TicketURL != "https://tce.by/shows.html?base=theatre&data=42" {
		t.Fatalf("unexpected event: %+v", event)
	}

	malformed := strings.Replace(rtbdBillFixture, "Сбт", "Няд", 1)
	result, err = source.parse([]byte(malformed), now, collector.Result{})
	if err != nil || len(result.Events) != 0 || result.Stats.Broken != 1 || result.AllowEmpty {
		t.Fatalf("calendar mismatch was accepted: %+v, %v", result, err)
	}
}
