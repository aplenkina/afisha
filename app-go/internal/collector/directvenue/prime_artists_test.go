package directvenue

import (
	"testing"
	"time"

	"afisha/internal/collector"
)

func TestPrimeArtistsRequireConfirmedMinskVenueAndExactStart(t *testing.T) {
	const tour = `<div id="allrecords">
	  <div><a name="concerts"></a></div>
	  <div><div class="tn-atom">Тур 2026</div></div>
	  <div id="rec420"><div class="tn-atom">5 ДЕКАБРЯ<br>20:00</div>
	  <div class="tn-atom">минск<br><span>прайм холл</span></div>
	  <a href="https://ticketpro.by/ru/event/xcho-05-dekabrya-2026">Билеты</a></div>
	  <div id="rec421"><div class="tn-atom">6 ДЕКАБРЯ<br>20:00</div>
	  <div class="tn-atom">минск<br>другой зал</div></div>
	  <div><a name="music"></a></div>
	  <div id="rec422"><div class="tn-atom">7 ДЕКАБРЯ<br>20:00</div>
	  <div class="tn-atom">минск<br>прайм холл</div></div>
	</div>`
	const channel = `<div class="tgme_widget_message" data-post="gruppasova/542">
	  <div class="tgme_widget_message_text">Минск!<br><b>Дата и время:</b> 11.12.26, 19:00<br>
	  <b>Место:</b> Prime Hall, проспект Победителей, 65<br>
	  <a href="https://www.ticketpro.by/bilety-na-koncert/koncert-gruppy-sova-11-dekabrya-2026/">Билеты</a></div></div>
	<div class="tgme_widget_message" data-post="gruppasova/560">
	  <div class="tgme_widget_message_forwarded_from">Другой канал</div>
	  <div class="tgme_widget_message_text">Дата и время: 12.12.2026, 19:00<br>
	  Место: Prime Hall, проспект Победителей, 65<br>
	  <a href="https://ticketpro.by/ru/event/other-band">Билеты</a></div></div>
	<div class="tgme_widget_message" data-post="gruppasova/561">
	  <div class="tgme_widget_message_text">Дата и время: 13.12.2026, 19:00<br>
	  Место: Prime Hall, проспект Победителей, 650<br>
	  <a href="https://ticketpro.by/ru/event/other-hall">Билеты</a></div></div>`

	loc := time.FixedZone("Minsk", 3*60*60)
	now := time.Date(2026, 12, 5, 14, 0, 0, 0, loc)
	for _, test := range []struct {
		source            *PrimeArtistCalendar
		html, when, title string
	}{
		{NewXchoTour("Тур XCHO", "Минск", "", nil, loc), tour, "2026-12-05T20:00:00+03:00", "XCHO"},
		{NewSovaTour("Группа Сова", "Минск", "", nil, loc), channel, "2026-12-11T19:00:00+03:00", "Сова"},
	} {
		t.Run(test.title, func(t *testing.T) {
			result, err := test.source.parse([]byte(test.html), now, collector.Result{})
			if err != nil || len(result.Events) != 1 || result.Stats.Broken != 0 || result.Coverage != nil {
				t.Fatalf("unexpected result %+v, %v", result, err)
			}
			event := result.Events[0]
			if event.Title != test.title || event.VenueName != primeHallVenue || event.Address != primeHallAddress ||
				event.StartsAt.Format(time.RFC3339) != test.when || event.TicketURL == "" ||
				!event.Observation.DirectSchedule || event.PriceMin != nil || event.PriceMax != nil {
				t.Fatalf("unexpected event %+v", event)
			}
		})
	}
}
