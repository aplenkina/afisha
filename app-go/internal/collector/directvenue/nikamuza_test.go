package directvenue

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestNikamuzaVerifiesMinskSessionAgainstLinkedTicket(t *testing.T) {
	const origin = "https://nikamuza.by"
	const ticket = nikamuzaTicketOrigin + "/ru/event/minsk"
	const schedule = `<section><h2>РОК МЕТАЛ МЕССА</h2><ul class="rmm-list">
		<li class="rmm-row"><time datetime="2027-01-17"></time><h3 class="rmm-city">Минск</h3>
			<a href="` + ticket + `">Купить билеты</a></li>
		<li class="rmm-row"><time datetime="2027-01-21"></time><h3 class="rmm-city">Витебск</h3>
			<a href="https://ticketpro.by/ru/event/vitebsk">Купить билеты</a></li>
	</ul></section>`
	const details = `<script type="application/ld+json">{"@graph":[
		{"@type":"Event","url":"https://ticketpro.by/ru/event/other","startDate":"2027-01-17T17:00:00"},
		{"@type":"Event","url":"` + ticket + `","name":"РОК МЕТАЛ МАНИЯ",
		 "startDate":"2027-01-17T19:00:00","endDate":"2027-01-17T21:00:00",
		 "eventStatus":"https://schema.org/EventScheduled","location":{"name":"Дворец спорта",
		   "address":{"addressLocality":"Минск","streetAddress":"пр-т Победителей, 4"}},
		 "offers":{"priceCurrency":"BYN","price":"65","availability":"https://schema.org/InStock"}}
	]}</script>`
	loc := time.FixedZone("Minsk", 3*60*60)
	now := time.Date(2026, 12, 5, 14, 0, 0, 0, loc)
	fixture := scheduleDetailFixture{origin + "/concerts": schedule, ticket: details}
	source := NewNikamuza("NIKAMUZA", "Минск", "", fixture, loc)
	result, err := source.collect(context.Background(), now)
	if err != nil || len(result.Events) != 1 || result.Stats.PagesLoaded != 2 || result.Coverage != nil {
		t.Fatalf("unexpected result %+v, %v", result, err)
	}
	event := result.Events[0]
	if event.Title != "РОК МЕТАЛ МЕССА" || event.VenueName != sportPalaceVenue || event.TicketURL != ticket ||
		event.Observation.DisplayedTitle != "РОК МЕТАЛ МАНИЯ" || event.PriceMin == nil || *event.PriceMin != "65" ||
		event.StartsAt.Format(time.RFC3339) != "2027-01-17T19:00:00+03:00" {
		t.Fatalf("unexpected event %+v", event)
	}

	for _, test := range []struct{ name, old, new string }{
		{"conflicting date", "2027-01-17T19:00:00", "2027-01-19T19:00:00"},
		{"missing time", "2027-01-17T19:00:00", "2027-01-17"},
		{"wrong city", `"addressLocality":"Минск"`, `"addressLocality":"Витебск"`},
		{"different event", ticket, ticket + "-different"},
	} {
		t.Run(test.name, func(t *testing.T) {
			fixture[ticket] = strings.Replace(details, test.old, test.new, 1)
			result, err := source.collect(context.Background(), now)
			if err != nil || len(result.Events) != 0 || result.Stats.Broken != 1 || result.AllowEmpty {
				t.Fatalf("accepted unverified session: %+v, %v", result, err)
			}
		})
	}
}
