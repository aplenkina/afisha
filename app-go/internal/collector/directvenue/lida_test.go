package directvenue

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestLidaRequiresTicketTimeToMatchArtistAnnouncement(t *testing.T) {
	const ticket = lidaTicketOrigin + "/ru/event/bilety-na-lida-19-dekabrya-2026"
	const post = `<div class="tgme_widget_message" data-post="mudotalida/9186">
		<div class="tgme_widget_message_text">МИНСК | <mark>375</mark> <mark>PLACE</mark><br>
		19 декабря 2026<br>Начало в 20:00<br><a href="` + ticket + `">Билеты</a></div></div>`
	const details = `<script type="application/ld+json">{"@graph":[{"@type":"Event",
		"url":"` + ticket + `","name":"LIDA","startDate":"2026-12-19T20:00:00",
		"eventStatus":"https://schema.org/EventScheduled","location":{"name":"Клуб 375",
		"address":{"addressLocality":"Минск","streetAddress":"проспект Машерова, 11"}},
		"offers":{"priceCurrency":"BYN","price":"35"}}]}</script>`
	loc := time.FixedZone("Minsk", 3*60*60)
	now := time.Date(2026, 12, 7, 18, 0, 0, 0, loc)
	fixture := scheduleDetailFixture{"https://t.me/s/mudotalida?q=375+PLACE": post, ticket: details}
	source := NewLida("LIDA", "Минск", "", fixture, loc)
	result, err := source.collect(context.Background(), now)
	if err != nil || len(result.Events) != 1 || result.Coverage != nil {
		t.Fatalf("unexpected result %+v, %v", result, err)
	}
	event := result.Events[0]
	if event.VenueName != "375 Place" || event.SourceURL != "https://t.me/mudotalida/9186" || event.TicketURL != ticket ||
		event.PriceMin == nil || *event.PriceMin != "35" || event.StartsAt.Format(time.RFC3339) != "2026-12-19T20:00:00+03:00" {
		t.Fatalf("unexpected event %+v", event)
	}

	fixture[ticket] = strings.Replace(details, "20:00:00", "19:00:00", 1)
	result, err = source.collect(context.Background(), now)
	if err != nil || len(result.Events) != 0 || result.Stats.Broken != 1 || result.AllowEmpty {
		t.Fatalf("accepted conflicting time: %+v, %v", result, err)
	}
}
