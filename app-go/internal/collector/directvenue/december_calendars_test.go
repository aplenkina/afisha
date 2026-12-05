package directvenue

import (
	"context"
	"strings"
	"testing"
	"time"

	"afisha/internal/collector"
)

func TestPrizmaAnchorsRelativeDatesToCurrentOfficialListing(t *testing.T) {
	const listing = `<input class="filter__dateinput" value="2026-12-31">
<div class="films__row"><div class="films__item"><div class="films__overlay">
<a class="films__link" href="example.-film/"></a><div class="films__title">Субтитры</div>
</div></div></div>`
	const details = `<div class="card__toptext"><h1>Субтитры</h1></div>
<div class="card__time">
<div class="card__time-block"><div class="card__time-day">Сегодня</div>
<div class="card__time-item" data-seance-id="111111111111111111111111" data-current-cinema-id="9679">20:15</div></div>
<div class="card__time-block"><div class="card__time-day">Завтра</div>
<div class="card__time-item" data-seance-id="222222222222222222222222" data-current-cinema-id="9679">19:00</div></div>
<div class="card__time-block"><div class="card__time-day">Пятница, 2 января</div>
<div class="card__time-item" data-seance-id="333333333333333333333333" data-current-cinema-id="9679">19:00</div></div>
</div>`
	const path = "https://prizmacinema.by/example.-film/"
	loc := time.FixedZone("Minsk", 3*60*60)
	now := time.Date(2026, 12, 31, 18, 30, 0, 0, loc)
	source := NewPrizma("Prizma", "Минск", "", scheduleDetailFixture{path: details}, loc)
	result, err := source.parse(context.Background(), []byte(listing), now, nil, collector.Result{})
	if err != nil || len(result.Events) != 2 || result.Stats.Broken != 1 {
		t.Fatalf("unexpected schedule: %+v, %v", result, err)
	}
	first, second := result.Events[0], result.Events[1]
	if first.ExternalID != "111111111111111111111111" || second.StartsAt.Format(time.RFC3339) != "2027-01-01T19:00:00+03:00" ||
		first.SourceURL != path || first.TicketURL != "" || first.Observation.VerifiedForPublication {
		t.Fatalf("unexpected sessions: %+v / %+v", first, second)
	}
	stale := strings.Replace(listing, "2026-12-31", "2026-12-30", 1)
	result, err = source.parse(context.Background(), []byte(stale), now, nil, collector.Result{})
	if err == nil || len(result.Events) != 0 {
		t.Fatalf("stale schedule was accepted: %+v, %v", result, err)
	}
}

func TestBogdanovichMuseumImportsOnlyMuseumAuthoredEvents(t *testing.T) {
	const author = `<div class="submitted__user"><a class="username" href="http://bagdanovich.museum.by/" about="/user/38">Музей</a></div>`
	const date = `<span class="date-display-single" content="2026-12-05T15:00:00+03:00">5 декабря, 2026 - 15:00</span>`
	const listing = `<div class="view-id-afisha">
<div class="node-event-calendar" about="/node/42"><h2 class="node-title"><a href="/node/42">Літаратурны вечар</a></h2>` + date + author + `</div>
<div class="node-event-calendar" about="/node/43"><h2 class="node-title"><a href="/node/43">Другой музей</a></h2>` + date +
		`<div class="submitted__user"><a class="username" href="http://another.museum.by/" about="/user/39">Музей</a></div></div></div>`
	const details = `<div class="node-event-calendar" about="/node/42">` + date + author +
		`<div class="field-name-field-profile-adres">Республика Беларусь, 220029, г. Минск, ул. М. Богдановича, д. 7а</div></div>`
	const path = "https://bagdanovich.museum.by/node/42"
	loc := time.FixedZone("Minsk", 3*60*60)
	now := time.Date(2026, 12, 2, 18, 30, 0, 0, loc)
	client := scheduleDetailFixture{path: details}
	source := NewBogdanovichMuseum("Музей Богдановича", "Минск", "", client, loc)
	result, err := source.parse(context.Background(), []byte(listing), now, nil, collector.Result{})
	if err != nil || len(result.Events) != 1 || result.Stats.Broken != 0 || result.Stats.DetailsFailed != 0 {
		t.Fatalf("unexpected schedule: %+v, %v", result, err)
	}
	event := result.Events[0]
	if event.ExternalID != "42" || event.VenueName != bogdanovichVenue || event.StartsAt.Format("15:04") != "15:00" {
		t.Fatalf("unexpected notice: %+v", event)
	}
	client[path] = strings.Replace(details, "ул. М. Богдановича, д. 7а", "ул. Другая, д. 1", 1)
	result, err = source.parse(context.Background(), []byte(listing), now, nil, collector.Result{})
	if err != nil || len(result.Events) != 0 || result.Stats.Broken != 1 {
		t.Fatalf("a conflicting venue was accepted: %+v, %v", result, err)
	}
}
