package directvenue

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestStigmataChecksDateVenueAndLinkedTicket(t *testing.T) {
	const ticket = stigmataTicketOrigin + "/stigmata-minsk-235660/"
	const tour = `<article class="concert-card"><span class="concert-card__city">Минск</span>
		<span class="concert-card__date">29 мая 2027</span><span class="concert-card__venue">375 Place</span>
		<a class="button--tickets" href="` + ticket + `">Билеты</a></article>
		<article class="concert-card"><span class="concert-card__city">Белград</span></article>`
	const details = `<script type="application/ld+json">{"@type":"Event",
		"url":"` + ticket + `","name":"Stigmata","startDate":"2027-05-29T19:00:00+03:00",
		"endDate":"2027-05-29T19:00:00+03:00","eventStatus":"EventScheduled","location":{"name":"375 Place",
		"address":{"addressLocality":"Минск","streetAddress":"пр-т Машерова, 11"}},
		"offers":{"priceCurrency":"BYN","lowPrice":"155.00","highPrice":"176.00"}}</script>`
	loc := time.FixedZone("Minsk", 3*60*60)
	now := time.Date(2026, 12, 7, 18, 0, 0, 0, loc)
	fixture := scheduleDetailFixture{"https://stigmata.ru/": tour, ticket: details}
	source := NewStigmata("Stigmata", "Минск", "", fixture, loc)
	result, err := source.collect(context.Background(), now)
	if err != nil || len(result.Events) != 1 || result.Coverage != nil {
		t.Fatalf("unexpected result %+v, %v", result, err)
	}
	event := result.Events[0]
	if event.ExternalID != "235660" || event.VenueName != "375 Place" || event.TicketURL != ticket || event.EndsAt != nil ||
		event.Observation.BezKassiraActivityID != "235660" || event.PriceMin == nil || *event.PriceMin != "155.00" ||
		event.PriceMax == nil || *event.PriceMax != "176.00" {
		t.Fatalf("unexpected session %+v", event)
	}

	for _, test := range []struct{ old, new string }{
		{"2027-05-29T19:00:00+03:00", "2027-05-30T19:00:00+03:00"},
		{"375 Place", "Другая площадка"},
	} {
		fixture[ticket] = strings.Replace(details, test.old, test.new, 1)
		result, err = source.collect(context.Background(), now)
		if err != nil || len(result.Events) != 0 || result.Stats.Broken != 1 || result.AllowEmpty {
			t.Fatalf("accepted conflicting ticket data: %+v, %v", result, err)
		}
	}
}
