package directvenue

import (
	"strings"
	"testing"
	"time"

	"afisha/internal/collector"
)

func TestPuppetUsesTicketSessionIDAcrossTimeChange(t *testing.T) {
	const page = `<div class="afisha-block-page">
<div class="afisha_listcontainer" id="item_mounth-2026-12">
<table><tr><td>12.12.2026 11:00</td>
<td><a href="https://tce.by/shows.html?base=theatre&amp;data=42">Волшебный лес</a></td></tr>
<tr><td>12.12.2026 14:00</td>
<td><a href="https://tce.by/shows.html?base=theatre&amp;data=43">Волшебный лес</a></td></tr></table>
</div></div>`
	loc := time.FixedZone("Minsk", 3*60*60)
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, loc)
	source := NewPuppet("Театр кукол", "Минск", "", nil, loc)
	result, err := source.parse([]byte(page), now, collector.Result{})
	if err != nil || len(result.Events) != 2 || result.Stats.Broken != 0 {
		t.Fatalf("unexpected schedule: %+v, %v", result, err)
	}
	first, second := result.Events[0], result.Events[1]
	if first.ExternalID == second.ExternalID || first.VenueName != puppetVenue ||
		first.TicketURL != "https://tce.by/shows.html?base=theatre&data=42" || first.Observation.VerifiedForPublication {
		t.Fatalf("unexpected sessions: %+v / %+v", first, second)
	}
	moved, err := source.parse([]byte(strings.Replace(page, "11:00", "12:00", 1)), now, collector.Result{})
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
