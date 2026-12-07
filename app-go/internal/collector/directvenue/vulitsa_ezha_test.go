package directvenue

import (
	"strings"
	"testing"
	"time"

	"afisha/internal/collector"
)

func TestVulitsaEzhaKeepsDailyHoursAndIgnoresOtherVenues(t *testing.T) {
	const page = `<a href="/photos">СЕЗОН 2026</a><a href="/tickets">Билеты</a>
	<div class="t-rec"><div class="tn-atom">12-13 декабря<br>12:00-21:00</div>
		<div class="tn-atom">дворец искусства</div></div>
	<div class="t-rec"><div class="tn-atom">19-20 декабря<br>12:00-21:00</div>
		<div class="tn-atom">другая площадка</div></div>`
	loc := time.FixedZone("Minsk", 3*60*60)
	now := time.Date(2026, 12, 7, 18, 0, 0, 0, loc)
	source := NewVulitsaEzha("VULITSA EZHA", "Минск", "", nil, loc)
	result, err := source.parse([]byte(page), now, collector.Result{})
	if err != nil || len(result.Events) != 2 || result.Coverage != nil {
		t.Fatalf("unexpected result %+v, %v", result, err)
	}
	for i, event := range result.Events {
		start := time.Date(2026, 12, 12+i, 12, 0, 0, 0, loc)
		if !event.StartsAt.Equal(start) || event.EndsAt == nil || !event.EndsAt.Equal(start.Add(9*time.Hour)) ||
			event.TicketURL != ezhaOrigin+"/tickets" || event.PriceMin != nil || !event.Observation.DirectSchedule {
			t.Fatalf("unexpected event %+v", event)
		}
	}
	noSeason := strings.Replace(page, "СЕЗОН 2026", "Архив", 1)
	if result, err := source.parse([]byte(noSeason), now, collector.Result{}); err == nil || len(result.Events) != 0 {
		t.Fatalf("accepted calendar without a verified year: %+v, %v", result, err)
	}
	if result, err := source.parse([]byte(page), now.AddDate(1, 0, 0), collector.Result{}); err != nil || !result.AllowEmpty || result.Stats.Past != 2 {
		t.Fatalf("wrong result for an expired event: %+v, %v", result, err)
	}
}
