package directvenue

import (
	"strings"
	"testing"
	"time"

	"afisha/internal/collector"

	"golang.org/x/net/html"
)

func TestKinoActorKeepsOfficialSessionIDAndTourVenue(t *testing.T) {
	const page = `<div class="tribe-events-list">
<span class="ist-separator-month">Январь 2027</span>
<div class="cmsmasters_events_list_event_wrap">
  <div class="cmsmasters_event_big_date">
    <div class="cmsmasters_event_big_day">2</div><div class="cmsmasters_event_big_month">Января</div>
    <div class="cmsmasters_event_big_week">Суббота</div><div class="cmsmasters_event">19:00</div>
  </div>
  <h2 class="tribe-events-list-event-title"><a href="/events/play?sid=321">Показ (ЦДО)</a></h2>
  <div class="tribe-events-event-cost"><i>Центральный Дом офицеров</i></div>
  <div class="tribe-events-event-cost">Стоимость: от 40.00 руб. до 45.00 руб.</div>
</div></div>`
	loc := time.FixedZone("Minsk", 3*60*60)
	now := time.Date(2026, 12, 27, 12, 0, 0, 0, loc)
	source := NewKinoActor("Театр", "Минск", "", nil, loc)
	result, err := source.parse([]byte(page), now, collector.Result{})
	if err != nil || len(result.Events) != 1 || result.Stats.Broken != 0 {
		t.Fatalf("unexpected schedule: %+v, %v", result, err)
	}
	session := result.Events[0]
	if session.ExternalID != "321" || session.Title != "Показ" || session.VenueName != "Центральный дом офицеров" ||
		session.StartsAt.Format(time.RFC3339) != "2027-01-02T19:00:00+03:00" || session.PriceMin == nil ||
		*session.PriceMin != "40.00" || session.PriceMax == nil || *session.PriceMax != "45.00" {
		t.Fatalf("unexpected session: %+v", session)
	}
	moved, err := source.parse([]byte(strings.Replace(page, ">19:00", ">18:00", 1)), now, collector.Result{})
	if err != nil || len(moved.Events) != 1 || moved.Events[0].ExternalID != session.ExternalID ||
		!moved.Events[0].StartsAt.Equal(session.StartsAt.Add(-time.Hour)) {
		t.Fatalf("unexpected reschedule: %+v, %v", moved, err)
	}
}

func TestEstradaMatchesTicketToEachShowing(t *testing.T) {
	const page = `<div class="afisha"><div class="container-item"><div class="show">
  <div class="age">PRIME HALL</div>
  <div class="date"><span class="day">02</span><span class="other-month">января</span>
    <span class="other-day">Суббота</span>
    <div class="time"><span class="other-time">15:00</span><span class="other-time">18:00</span></div>
  </div>
  <div class="performance-text"><span class="performance-author">Мистический мюзикл</span><a href="/repertuar/play/">Два показа</a></div>
  <div class="performance-time">Продолжительность 1 час 30 минут</div>
</div></div></div>`
	const details = `<div class="tickets-bilet">
  <div class="title-bilet"><span class="date">02&nbsp;января</span><span class="week">Суббота</span>
    <span class="time">18:00</span><div class="check"><a href="https://saleframe.24afisha.by/?sid=999">Билет</a></div>
  </div>
</div>`
	loc := time.FixedZone("Minsk", 3*60*60)
	now := time.Date(2026, 12, 27, 12, 0, 0, 0, loc)
	source := NewEstrada("Театр эстрады", "Минск", "", nil, loc)
	result, err := source.parse([]byte(page), now, collector.Result{})
	if err != nil || len(result.Events) != 2 || result.Stats.Broken != 0 {
		t.Fatalf("unexpected schedule: %+v, %v", result, err)
	}
	first, second := result.Events[0], result.Events[1]
	if first.ExternalID == second.ExternalID || first.VenueName != "Prime hall" || first.EndsAt == nil ||
		!first.EndsAt.Equal(first.StartsAt.Add(90*time.Minute)) || second.StartsAt.Format(time.RFC3339) != "2027-01-02T18:00:00+03:00" ||
		first.Observation.Genre != "Мистический мюзикл" {
		t.Fatalf("unexpected sessions: %+v / %+v", first, second)
	}
	root, err := html.Parse(strings.NewReader(details))
	if err != nil || estradaTicket(root, first) != "" ||
		estradaTicket(root, second) != "https://saleframe.24afisha.by/?sid=999" {
		t.Fatalf("tickets associated with the wrong session: %v", err)
	}
}
