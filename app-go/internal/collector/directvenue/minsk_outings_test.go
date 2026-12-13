package directvenue

import (
	"context"
	"strings"
	"testing"
	"time"

	"afisha/internal/collector"
)

func TestMinskConcertUsesExactTimeAndOfficialTicketAction(t *testing.T) {
	const page = `<div class="afisha-list"><section class="month-group">
<header class="month-head"><h2>Декабрь <span>2026</span></h2></header>
<article class="event-card" data-url="/afisha/vokalnye/show/">
  <h3>Голоса города</h3>
  <div class="date-badge"><div class="d">04</div><div class="m">декабря</div></div>
  <div class="event-meta"><div class="row">19:00</div>
    <div class="row">Большой зал , ул. Маяковского, 129-1</div><div class="row">от 120,00 до 180,50 BYN</div>
  </div>
  <div class="event-actions"><a class="btn-more" href="/afisha/vokalnye/show/#buy">Купить билет</a></div>
</article>
<article class="event-card" data-url="/afisha/detyam/uncertain/">
  <h3>Зимнее шоу</h3>
  <div class="date-badge"><div class="d">08–09</div><div class="m">декабря</div></div>
  <div class="event-meta"><div class="row">19:00 · 8–9 декабря 2026</div></div>
</article></section></div>`
	loc := time.FixedZone("Minsk", 3*60*60)
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, loc)
	source := NewMinskConcert("Минскконцерт", "Минск", "", nil, loc)
	result, err := source.parse(context.Background(), []byte(page), now, collector.Result{})
	if err != nil || len(result.Events) != 1 || result.Stats.Broken != 0 {
		t.Fatalf("unexpected schedule: %+v, %v", result, err)
	}
	session := result.Events[0]
	if session.StartsAt.Format(time.RFC3339) != "2026-12-04T19:00:00+03:00" || session.Address != "ул. Маяковского, 129-1" ||
		session.TicketURL != "https://minskconcert.by/afisha/vokalnye/show/#buy" ||
		session.PriceMin == nil || *session.PriceMin != "120.00" || session.PriceMax == nil || *session.PriceMax != "180.50" {
		t.Fatalf("unexpected session: %+v", session)
	}
}

func TestMinskMuseumKeepsBranchAndSkipsDateRanges(t *testing.T) {
	const page = `<div class="vystavka">
  <img src="/images/afisha_vystavka42.jpg">
  <h3>Концерт «Времена года».</h3>
  <h4>Место проведения: Минская городская ратуша</h4>
  <h4>Адрес: пл. Свободы, 2А</h4>
  <h4>Время проведения:10 января 2027 г. в 17.00.</h4>
  <p><button onclick="TicketX.open('42')">Купить билет</button></p>
  <p><button class="bk-button bk-button-green" onclick="BK.Widgets.basket({width: '90%', open_in: 'popup' },{form_only: 0, activity_id: 236061});">Купить билеты BezKassira.by</button></p>
  <p>Входной билет:<br>25,00 руб. (включает посещение выставки).</p>
</div>
<div class="vystavka">
  <h3>Выставочный проект</h3>
  <h4>Время проведения: с 10 декабря 2026 по 10 января 2027.</h4>
  <h4>Время работы: 10:00–19:00</h4>
</div>`
	loc := time.FixedZone("Minsk", 3*60*60)
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, loc)
	source := NewMinskMuseum("Музей истории города Минска", "Минск", "", nil, loc, "")
	result, err := source.parse([]byte(page), now, collector.Result{})
	if err != nil || len(result.Events) != 1 || result.Stats.Broken != 0 {
		t.Fatalf("unexpected schedule: %+v, %v", result, err)
	}
	session := result.Events[0]
	if session.ExternalID != "42" || session.VenueName != "Минская городская ратуша" || session.Address != "пл. Свободы, 2А" ||
		session.CategoryAlias != "concert" || session.StartsAt.Format(time.RFC3339) != "2027-01-10T17:00:00+03:00" ||
		session.TicketURL != "" || !session.TicketUnchecked || session.Observation.VerifiedForPublication ||
		session.Observation.BezKassiraActivityID != "236061" ||
		session.PriceMin == nil || *session.PriceMin != "25.00" || session.PriceMax == nil || *session.PriceMax != "25.00" {
		t.Fatalf("unexpected session: %+v", session)
	}
}

func TestMinskMuseumKeepsTheSessionWhenNoSeatsAreAvailable(t *testing.T) {
	const page = `<div class="vystavka">
  <img src="/images/afisha_vystavka1285.jpg">
  <h3>Концерт «Новогодний дивертисмент».</h3>
  <h4>Место проведения: ХУДОЖЕСТВЕННАЯ ГАЛЕРЕЯ МИХАИЛА САВИЦКОГО</h4>
  <h4>Адрес: пл. Свободы, 15</h4>
  <h4>Время проведения: 19 декабря 2026 года в 15:00.</h4>
  <h4>СВОБОДНЫХ МЕСТ НЕТ.</h4>
  <p>Входной билет: 10 руб. – для взрослых.<br>5 руб. – для студентов.</p>
</div>`
	loc := time.FixedZone("Minsk", 3*60*60)
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, loc)
	source := NewMinskMuseum("Музей истории города Минска", "Минск", "", nil, loc, "")
	result, err := source.parse([]byte(page), now, collector.Result{})
	if err != nil || len(result.Events) != 1 || result.Stats.Broken != 0 {
		t.Fatalf("unexpected schedule: %+v, %v", result, err)
	}
	event := result.Events[0]
	if event.VenueName != "Художественная галерея Михаила Савицкого" ||
		event.StartsAt.Format(time.RFC3339) != "2026-12-19T15:00:00+03:00" ||
		event.Observation.Status != collector.ObservedSoldOut ||
		event.Observation.DisplayedDate != "19 декабря 2026 года в 15:00." ||
		event.Observation.Notice != "СВОБОДНЫХ МЕСТ НЕТ." || event.PriceMin != nil || event.PriceMax != nil {
		t.Fatalf("unexpected session: %+v / %+v", event, event.Observation)
	}
}

func TestMinskMuseumImportsOnlyConfiguredBranch(t *testing.T) {
	const page = `<div class="vystavka">
		<img src="/images/afisha_vystavka42.jpg">
		<h3>Зимние сны</h3>
		<h4>Место проведения: МУЗЕЙ "ЛОШИЦКАЯ  УСАДЬБА".</h4>
		<h4>Адрес: проезд Чижевских, д. 8-2, 10</h4>
		<h4>Время проведения: 12 декабря 2026 г. в 16:00.</h4>
		<p>Входной билет: 30 руб.</p>
	</div>
	<div class="vystavka">
		<h3>Концерт в ратуше</h3>
		<h4>Место проведения: Минская городская ратуша</h4>
		<h4>Время проведения: 12 декабря 2026 г. в 17:00.</h4>
	</div>`
	loc := time.FixedZone("Minsk", 3*60*60)
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, loc)
	const venue = "Музей «Лошицкая усадьба»"
	source := NewMinskMuseum("Музей истории города Минска", "Минск", "", nil, loc, venue)
	result, err := source.parse([]byte(page), now, collector.Result{})
	if err != nil || len(result.Events) != 1 || result.Stats.Broken != 0 {
		t.Fatalf("unexpected schedule: %+v, %v", result, err)
	}
	session := result.Events[0]
	if session.VenueName != venue || session.ExternalID != "42" || session.PriceMin == nil || *session.PriceMin != "30" {
		t.Fatalf("unexpected session: %+v", session)
	}
}

func TestMinskConcertUsesExactAlisaPerformancesAndTicketproIDs(t *testing.T) {
	const bill = `<div class="afisha-list"><section class="month-group">
	<div class="month-head"><h2>Декабрь 2026</h2></div>
	<article class="event-card" data-url="` + minskConcertAlisaPath + `">
	<h3>Приключение Алисы в космосе: Миссия Новый год</h3>
	<div class="event-meta"><div class="row">Время уточняется</div>
	<div class="row">Большой зал , ул. Маяковского, 129-1</div>
	<div class="row">от 45,00 до 60,00 BYN</div></div></article></section></div>`
	const script = `(function buildShows() {
  const days = [
    ["2026-12-19", ["11:00", "15:00"], { premiere: true }],
    ["2027-01-02", ["11:00"]]
  ];
})();
const TICKETPRO_EVENTS = {
  "2026-12-19 11:00": 52306,
  "2026-12-19 15:00": 52308,
  "2027-01-02 11:00": 52339
};`
	const scriptURL = "https://sparkle.by/alisa/app.js?v=fixture"
	client := scheduleDetailFixture{
		"https://sparkle.by/alisa/": `<script src="https://elsewhere.invalid/alisa/app.js"></script><script src="app.js?v=fixture"></script>`,
		scriptURL:                   script,
	}
	loc := time.FixedZone("Minsk", 10800)
	now := time.Date(2026, 12, 13, 12, 0, 0, 0, loc)
	source := NewMinskConcert("Минскконцерт", "Минск", "", client, loc)
	result, err := source.parse(context.Background(), []byte(bill), now, collector.Result{})
	if err != nil || len(result.Events) != 2 || result.Stats.Broken != 0 {
		t.Fatalf("unexpected schedule: %+v, %v", result, err)
	}
	first, second := result.Events[0], result.Events[1]
	if first.ExternalID == second.ExternalID || first.StartsAt.Format(time.RFC3339) != "2026-12-19T11:00:00+03:00" ||
		second.StartsAt.Format(time.RFC3339) != "2026-12-19T15:00:00+03:00" ||
		first.TicketURL != "https://ticketpro.by/ru/widget-entry/event/52306" ||
		second.TicketURL != "https://ticketpro.by/ru/widget-entry/event/52308" ||
		first.PriceMin == nil || *first.PriceMin != "45.00" || first.PriceMax == nil || *first.PriceMax != "60.00" {
		t.Fatalf("unexpected performances: %+v / %+v", first, second)
	}

	client[scriptURL] = strings.Replace(script, "52308", "52306", 1)
	result, err = source.parse(context.Background(), []byte(bill), now, collector.Result{})
	if err != nil || len(result.Events) != 0 || result.Stats.Broken != 1 || result.AllowEmpty {
		t.Fatalf("duplicate Ticketpro ID was accepted: %+v, %v", result, err)
	}
}
