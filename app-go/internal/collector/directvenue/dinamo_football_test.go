package directvenue

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestDinamoFootballChecksVenueOnOfficialMatchCard(t *testing.T) {
	const origin = "https://dinamo-minsk.by"
	const matchPath = "/2026/dekabr9/kubok-belarusi-202627.-18-finala"
	const row = `<div class="match-item">
		<div class="date">4.12.2026</div><div class="time">Пт. 18.00</div>
		<div class="tour">Динамо-Минск — МЛ Витебск</div>
		<a class="link1" onclick="window.open('https://widget.ticketpro.by/event/51723?widget_id=9')"></a>
		<a class="link2" href="2026/dekabr9/kubok-belarusi-202627.-18-finala"></a>
	</div>`
	const details = `<div class="match-head-info">
		<div class="tour">Динамо-Минск — МЛ Витебск</div>
		<div class="place-name">Минск. Стадион "Динамо-Юни"</div>
	</div>`
	loc := time.FixedZone("Minsk", 3*60*60)
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, loc)
	pages := sportDetailFixture{
		origin + "/match-calendar": `<div class="match-calendar-bx">` + row + `</div>`,
		origin + matchPath:         details,
	}
	source := NewDinamoFootball("ФК «Динамо-Минск»", "Минск", "", pages, loc)
	result, err := source.collect(context.Background(), now)
	if err != nil || len(result.Events) != 1 || result.Coverage != nil {
		t.Fatalf("unexpected result: %+v, %v", result, err)
	}
	if event := result.Events[0]; event.ExternalID != sessionHash(matchPath) || event.SourceURL != origin+matchPath ||
		event.VenueName != dinamoYuniVenue || event.StartsAt.Format(time.RFC3339) != "2026-12-04T18:00:00+03:00" ||
		event.TicketURL != "https://widget.ticketpro.by/event/51723?widget_id=9" {
		t.Fatalf("unexpected event: %+v", event)
	}

	pages[origin+matchPath] = strings.Replace(details, "Динамо-Юни", "Динамо", 1)
	result, err = source.collect(context.Background(), now)
	if err != nil || len(result.Events) != 0 || !result.AllowEmpty {
		t.Fatalf("unexpected event at another stadium: %+v, %v", result, err)
	}
}
