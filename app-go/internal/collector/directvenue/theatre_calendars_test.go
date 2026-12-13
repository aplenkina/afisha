package directvenue

import (
	"context"
	"strings"
	"testing"
	"time"

	"afisha/internal/collector"
)

func TestPuppetMatchesNewAfishaToIndividualTCEPerformances(t *testing.T) {
	const path = "/spektakli/spektakli-dlya-detej/item/148-krasnaya-shapochka"
	const card = `<div class="afisha_item">
<p class="afisha-day">12 Декабря, Сб</p><p class="afisha-time">11:00</p>
<p class="afisha-title">Красная Шапочка</p>
<a class="afisha_item-hover" href="` + path + `#tickets">Купить</a></div>`
	page := `<div class="afisha-block-page"><div class="afisha_listcontainer item_mounth-2026-12">` +
		card + strings.Replace(card, "11:00", "14:00", 1) + `</div></div>`
	const details = `<div class="dates-wrapper">
<div class="date-item"><p class="date-time">12 Декабря, Суббота, 14:00</p>
<div class="performance-buy-ticket"><a href="https://tce.by/shows.html?base=theatre&amp;data=43">Купить у нас</a></div></div>
<div class="date-item"><p class="date-time">12 Декабря, Суббота, 11:00</p>
<div class="performance-buy-ticket"><a href="https://tce.by/shows.html?base=theatre&amp;data=42">Купить у нас</a></div></div>
</div>`
	loc := time.FixedZone("Minsk", 3*60*60)
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, loc)
	const detailURL = "https://puppet-minsk.by" + path
	client := scheduleDetailFixture{detailURL: details}
	source := NewPuppet("Театр кукол", "Минск", "", client, loc)
	result, err := source.parse(context.Background(), []byte(page), now, nil, collector.Result{})
	if err != nil || len(result.Events) != 2 || result.Stats.Broken != 0 || result.Stats.PagesLoaded != 1 {
		t.Fatalf("unexpected schedule: %+v, %v", result, err)
	}
	first, second := result.Events[0], result.Events[1]
	if first.ExternalID == second.ExternalID || first.VenueName != puppetVenue || first.SourceURL != detailURL ||
		first.TicketURL != "https://tce.by/shows.html?base=theatre&data=42" ||
		second.TicketURL != "https://tce.by/shows.html?base=theatre&data=43" || first.Observation.VerifiedForPublication {
		t.Fatalf("unexpected sessions: %+v / %+v", first, second)
	}

	movedPage := []byte(strings.Replace(page, "11:00", "12:00", 1))
	mismatch, err := source.parse(context.Background(), movedPage, now, nil, collector.Result{})
	if err != nil || len(mismatch.Events) != 1 || mismatch.Stats.Broken != 1 {
		t.Fatalf("mismatched detail was accepted: %+v, %v", mismatch, err)
	}
	client[detailURL] = strings.Replace(details, "11:00", "12:00", 1)
	moved, err := source.parse(context.Background(), movedPage, now, nil, collector.Result{})
	if err != nil || len(moved.Events) != 2 || moved.Events[0].ExternalID != first.ExternalID ||
		!moved.Events[0].StartsAt.Equal(first.StartsAt.Add(time.Hour)) {
		t.Fatalf("move changed session identity: %+v, %v", moved, err)
	}
}

func TestArmyTheatreSeparatesTimesWithSharedTicketLink(t *testing.T) {
	const page = `<main id="workarea">
<div><b><a name="122026"></a>Декабрь</b><b>&nbsp;2026 г.</b></div>
<table><thead><tr><td>ДАТА</td><td>НАЗВАНИЕ</td><td>ПРОДОЛЖИТЕЛЬНОСТЬ</td></tr></thead>
<tbody><tr>
<td><p>12 декабря</p><p>Суббота</p><p>11:00, 14:00</p></td>
<td><p>ПРЕМЬЕРА</p><p><b>«Новогоднее путешествие»</b></p>
<p><a href="https://24afisha.by/ru/minsk/event/novogodnee-puteshestvie">КУПИТЬ БИЛЕТ</a></p></td>
<td><p>1 час 30 минут</p></td></tr></tbody></table>
</main>`
	loc := time.FixedZone("Minsk", 3*60*60)
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, loc)
	source := NewArmyTheatre("Театр", "Минск", "", nil, loc)
	result, err := source.parse([]byte(page), now, collector.Result{})
	if err != nil || len(result.Events) != 2 || result.Stats.Broken != 0 {
		t.Fatalf("unexpected schedule: %+v, %v", result, err)
	}
	first, second := result.Events[0], result.Events[1]
	if first.ExternalID == second.ExternalID || first.Title != "Новогоднее путешествие" || first.VenueName != armyTheatreVenue ||
		first.TicketURL == "" || first.TicketURL != second.TicketURL || first.EndsAt == nil ||
		!first.EndsAt.Equal(first.StartsAt.Add(90*time.Minute)) {
		t.Fatalf("unexpected sessions: %+v / %+v", first, second)
	}
	wrongDay, err := source.parse([]byte(strings.Replace(page, "Суббота", "Пятница", 1)), now, collector.Result{})
	if err != nil || len(wrongDay.Events) != 0 || wrongDay.Stats.Broken != 2 {
		t.Fatalf("contradictory weekday accepted: %+v, %v", wrongDay, err)
	}
}
