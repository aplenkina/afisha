package directvenue

import (
	"context"
	"strings"
	"testing"
	"time"

	"afisha/internal/collector"
)

func TestUnionSeriesRequiresDatedTicketsAndCombinesCalendars(t *testing.T) {
	const listing = `<div class="js-card-list"><a class="card" href="/afisha/show/">
 <div class="card-title">Зимняя сказка</div><div class="card-details">
 <p>18 декабря 2026 в 10:00, 12:30</p><p>цена билета: 34.00 - 38.00 руб.</p></div></a></div>`
	const ticket = "https://ticketpro.by/ru/event/show"
	const bez = "https://bezkassira.by/show-42/"
	const place = `"location":{"name":"ДК Профсоюзов","address":{"addressLocality":"Минск"}}`
	const entry = `{"@type":"Event","name":"Театрализованное представление для всей семьи Зимняя сказка","url":"https://ticketpro.by/ru/event/show","startDate":"2026-12-19T12:30:00","eventStatus":"EventScheduled",` + place + `}`
	const calendar = `<script type="application/ld+json">{"@type":"Event","name":"Зимняя сказка","url":"https://bezkassira.by/show-42/","startDate":"2026-12-19T12:30:00+03:00","eventStatus":"EventScheduled",` + place + `}</script>
 <div class="tickets-calendar"><span class="btn-activity" data-id="1797672600">12:30</span>
 <span class="btn-activity" data-id="1798968600">12:30</span></div>`
	pages := scheduleDetailFixture{
		"https://rdkp.by/afisha/show/":               `<header class="event-header"><dl><dt>18 декабря 2026 года - 10 января 2027 года</dt></dl></header>`,
		"https://ticketpro.by/ru/bilety-v-teatr":     `<a href="/ru/event/show"><img alt="Зимняя сказка"></a>`,
		"https://bezkassira.by/events/teatry-minsk/": `<a href="/show-42/">«Зимняя сказка»</a>`,
		ticket: `<script type="application/ld+json">[` + strings.Join([]string{entry,
			strings.Replace(entry, "19T12:30", "20T10:00", 1),
			strings.NewReplacer("19T12:30", "21T10:00", "ДК Профсоюзов", "Другой зал").Replace(entry),
			strings.NewReplacer("19T12:30", "22T10:00", "EventScheduled", "EventCancelled").Replace(entry),
			strings.Replace(entry, "2026-12-19", "2027-01-11", 1)}, ",") + `]</script>`,
		bez: calendar,
	}
	loc := time.FixedZone("Minsk", 3*60*60)
	now := time.Date(2026, 12, 18, 11, 0, 0, 0, loc)
	source := NewUnionPalace("Дворец", "Минск", "", pages, loc)
	run := func() collector.Result {
		result, err := source.parse(context.Background(), []byte(listing), now, collector.Result{})
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	result := run()
	if len(result.Events) != 3 || result.Stats.Broken != 0 || result.Coverage == nil {
		t.Fatalf("unexpected series: %+v", result)
	}
	first, second, last := result.Events[0], result.Events[1], result.Events[2]
	if first.TicketURL != ticket || second.StartsAt.Format("02 15:04") != "20 10:00" || last.TicketURL != bez ||
		last.StartsAt.Format("2006-01-02 15:04") != "2027-01-03 12:30" || first.ExternalID == last.ExternalID || *last.PriceMin != "34.00" {
		t.Fatal(result.Events)
	}
	delete(pages, bez)
	result = run()
	if result.Stats.PagesFailed != 1 || result.Coverage != nil || len(result.Events) != 2 {
		t.Fatalf("failed page was ignored: %+v", result)
	}
}
