package directvenue

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestMusicTherapyUsesOfficialPrimeHallTimeAndTicketData(t *testing.T) {
	const origin = "https://musictherapy.by"
	const calendar = `<article id="post-6263" class="event__item">
		<div class="event__title">Медитативный концерт “Рождественская мечта”(Минск, 30 декабря 2026г)</div>
		<div class="event__time">19:00</div><div class="event__weekday">Среда</div>
		<div class="event__place">Prime Hall</div><div class="event__address">Минск, проспект Победителей, 65</div>
		<a class="event__button" href="https://primehall.mut.by/261230.html">Подробнее</a>
	</article>`
	const details = `<h1>Рождественская<br>мечта</h1>
	<div class="hero-date"><time datetime="2026-12-30T19:00:00+03:00"></time><span>Prime Hall · Минск</span></div>
	<section class="details"><div><dt>Стоимость</dt><dd>70–150 BYN</dd></div></section>
	<a href="https://widget.ticketpro.by/event/51040?widget_id=9">Купить билеты</a>
	<a href="https://bezkassira.by/rozhdestvenskaya-mechta-minsk-234158/">Купить билеты на BezKassira</a>`
	loc := time.FixedZone("Minsk", 3*60*60)
	now := time.Date(2026, 12, 5, 14, 0, 0, 0, loc)
	fixture := scheduleDetailFixture{
		origin + "/category/raspisanie/":         calendar,
		musicTherapyPrimeOrigin + "/261230.html": details,
	}
	source := NewMusicTherapy("Центр музыкотерапии", "Минск", "", fixture, loc)
	result, err := source.collect(context.Background(), now)
	if err != nil || len(result.Events) != 1 || result.Coverage != nil {
		t.Fatalf("unexpected result %+v, %v", result, err)
	}
	event := result.Events[0]
	if event.ExternalID != "6263" || event.Title != "Рождественская мечта" || event.VenueName != primeHallVenue ||
		event.StartsAt.Format(time.RFC3339) != "2026-12-30T19:00:00+03:00" ||
		event.PriceMin == nil || *event.PriceMin != "70" || event.PriceMax == nil || *event.PriceMax != "150" ||
		event.Observation.BezKassiraActivityID != "234158" || event.TicketURL != "https://widget.ticketpro.by/event/51040?widget_id=9" {
		t.Fatalf("unexpected event %+v", event)
	}

	fixture[musicTherapyPrimeOrigin+"/261230.html"] = strings.Replace(details, "19:00:00", "16:00:00", 1)
	result, err = source.collect(context.Background(), now)
	if err != nil || len(result.Events) != 0 || result.Stats.Broken != 1 {
		t.Fatalf("accepted conflicting time: %+v, %v", result, err)
	}
}

func TestJazzClubAcceptsMinskFromCardAndSkipsForeignCity(t *testing.T) {
	const origin = "https://www.jazzclub.by"
	const calendar = `<div class="nnear"><div class="ndate">29 декабря 2026</div>
	<a class="nreadmore" href="/concerts/minsk">Подробнее</a></div>
	<div class="nnear"><div class="ndate">30 декабря 2026</div>
	<a class="nreadmore" href="/concerts/brest">Подробнее</a></div>`
	const minsk = `<body class="single-concerts postid-46467"><h1>29 декабря 2026! Шэрон Кларк</h1>
	<div class="content"><h2>Премьера<br>29 декабря | 19:00 | Prime Hall (Прайм-Холл)</h2></div></body>`
	const brest = `<body class="single-concerts postid-46468"><h1>30 декабря 2026! Шэрон Кларк</h1>
	<div class="content"><p>30 декабря | 19:00 | Брест, Филармония</p>
	<p>30 января | 19:00 | Prime Hall</p></div></body>`
	loc := time.FixedZone("Minsk", 3*60*60)
	now := time.Date(2026, 12, 5, 14, 0, 0, 0, loc)
	source := NewJazzClub("Джаз-клуб", "Минск", "", scheduleDetailFixture{
		origin + "/":               calendar,
		origin + "/concerts/minsk": minsk,
		origin + "/concerts/brest": brest,
	}, loc)
	result, err := source.collect(context.Background(), now)
	if err != nil || len(result.Events) != 1 || result.Stats.Broken != 0 || result.Coverage != nil {
		t.Fatalf("unexpected result %+v, %v", result, err)
	}
	event := result.Events[0]
	if event.ExternalID != "46467" || event.VenueName != primeHallVenue || event.Title != "Шэрон Кларк" ||
		event.StartsAt.Format(time.RFC3339) != "2026-12-29T19:00:00+03:00" || event.TicketURL != "" {
		t.Fatalf("unexpected event %+v", event)
	}
}
