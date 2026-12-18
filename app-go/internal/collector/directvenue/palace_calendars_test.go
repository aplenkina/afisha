package directvenue

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"afisha/internal/collector"

	"github.com/temoto/robotstxt"
)

type sportDetailFixture map[string]string

func (f sportDetailFixture) Get(_ context.Context, address string) ([]byte, error) {
	body, exists := f[address]
	if !exists {
		return nil, fmt.Errorf("unexpected request: %s", address)
	}
	return []byte(body), nil
}

func (sportDetailFixture) Robots(context.Context, string, string) (*robotstxt.Group, error) {
	return nil, nil
}

func TestSportPalaceRejectsConflictingCalendarDateAndTicketDate(t *testing.T) {
	const listing = `<div class="bg-afisha"><div class="blog-item-text-content">
  <div class="page-header"><h2><a href="/afisha/anonsy/42-concert">Концерт группы</a></h2></div>
  <div class="b-date">09.12.2026</div>
</div></div>`
	const details = `<div class="b-announcement--more">
  <div class="announcement__icons"><img src="/images/anonsi/map.svg">
    <div class="announcement__name">Дворец спорта, Минск</div></div>
  <div class="announcement__icons"><img src="/images/anonsi/clock.svg">
    <div class="announcement__name">09 декабря 2026, 20:00</div></div>
  <div class="announcement__ticket--by">
    <a href="https://www.ticketpro.by/bilety-na-koncert/koncert-09-oktyabrya-2026/">Купить</a>
  </div>
</div>`
	loc := time.FixedZone("Minsk", 3*60*60)
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, loc)
	const origin = "https://sportpalace.by"
	pages := sportDetailFixture{
		origin + "/afisha/anonsy":            listing,
		origin + "/afisha/anonsy/42-concert": details,
		origin + "/sitemap-xml":              `<urlset><url><loc>https://sportpalace.by/afisha/anonsy/42-concert</loc></url></urlset>`,
	}
	source := NewSportPalace("Дворец спорта", "Минск", "", pages, loc)
	result, err := source.collect(context.Background(), now)
	if err != nil || len(result.Events) != 1 || result.Stats.Broken != 0 {
		t.Fatalf("unexpected schedule: %+v, %v", result, err)
	}
	session := result.Events[0]
	if session.ExternalID != "42" || session.StartsAt.Format(time.RFC3339) != "2026-12-09T20:00:00+03:00" || session.TicketURL != "" {
		t.Fatalf("unexpected session: %+v", session)
	}
	pages[origin+"/afisha/anonsy"] = strings.Replace(listing, "09.12.2026", "11.12.2026", 1)
	pages[origin+"/afisha/anonsy/42-concert"] = strings.Replace(details, "09-oktyabrya", "11-dekabrya", 1)
	const ticket = "https://ticketpro.by/ru/event/koncert-11-dekabrya-2026"
	const seller = `<script type="application/ld+json">{
		"@type":"Event", "url":"https://ticketpro.by/ru/event/koncert-11-dekabrya-2026",
		"name":"Группы", "startDate":"2026-12-11T19:30:00", "endDate":"2026-12-11T21:30:00",
		"eventStatus":"https://schema.org/EventScheduled",
		"location":{"name":"Дворец спорта","address":{"streetAddress":"пр-т Победителей, 4","addressLocality":"Минск"}},
		"offers":{"price":90,"priceCurrency":"BYN"}
	}</script>`
	pages[ticket] = seller
	result, err = source.collect(context.Background(), now)
	if err != nil || len(result.Events) != 1 || result.Stats.Broken != 0 {
		t.Fatalf("confirmed session missing: %+v, %v", result, err)
	}
	session = result.Events[0]
	if session.ExternalID != "42" || session.StartsAt.Format(time.RFC3339) != "2026-12-11T19:30:00+03:00" ||
		session.EndsAt == nil || session.EndsAt.Hour() != 21 || session.TicketURL != ticket ||
		session.Observation.StatusURL != ticket || session.Observation.DisplayedTitle != "Концерт группы" ||
		session.PriceMin == nil || *session.PriceMin != "90" {
		t.Fatalf("unexpected confirmed session: %+v", session)
	}

	for _, test := range []struct{ name, old, replacement string }{
		{"unconfirmed date", "2026-12-11T19:30", "2026-12-13T19:30"},
		{"unrelated title", "Группы", "Другого артиста"},
		{"wrong venue", "Дворец спорта", "Другая площадка"},
	} {
		t.Run(test.name, func(t *testing.T) {
			pages[ticket] = strings.Replace(seller, test.old, test.replacement, 1)
			result, err := source.collect(context.Background(), now)
			if err != nil || len(result.Events) != 0 || result.Stats.Broken != 1 {
				t.Fatalf("conflicting date was accepted: %+v, %v", result, err)
			}
		})
	}

	delete(pages, ticket)
	result, err = source.collect(context.Background(), now)
	if err != nil || len(result.Events) != 0 || result.Stats.DetailsFailed != 1 {
		t.Fatalf("unavailable seller was treated as successful: %+v, %v", result, err)
	}
}

func TestSportPalaceReadsUpcomingCardsFromSitemap(t *testing.T) {
	const origin = "https://sportpalace.by"
	const card = `<div class="page-header-title"><h1>Концерт группы</h1></div>
	<div class="b-announcement--more">
	<div class="announcement__icons"><img src="/images/anonsi/map.svg">
	<div class="announcement__name">Дворец спорта, Минск</div></div>
	<div class="announcement__icons"><img src="/images/anonsi/clock.svg">
	<div class="announcement__name">09 декабря 2026, 20:00</div></div></div>`
	pages := sportDetailFixture{
		origin + "/afisha/anonsy": `<div class="bg-afisha"><a href="/afisha/anonsy?start=6">Вперед</a></div>`,
		origin + "/sitemap-xml": `<urlset xmlns="https://www.sitemaps.org/schemas/sitemap/0.9">
		<url><loc>https://sportpalace.by/afisha/anonsy/42-concert</loc></url>
		<url><loc>https://sportpalace.by/afisha/anonsy/43-past</loc></url>
		<url><loc>https://other.invalid/afisha/anonsy/44-other</loc></url>
		<url><loc>https://sportpalace.by/afisha/provedjonnye-meropriyatiya/45-archive</loc></url></urlset>`,
		origin + "/afisha/anonsy/42-concert": card,
		origin + "/afisha/anonsy/43-past":    strings.Replace(card, "09 декабря", "01 декабря", 1),
	}
	loc := time.FixedZone("Minsk", 3*60*60)
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, loc)
	source := NewSportPalace("Дворец спорта", "Минск", "", pages, loc)
	result, err := source.collect(context.Background(), now)
	if err != nil || len(result.Events) != 1 || result.Stats.PagesLoaded != 2 || result.Stats.Past != 1 ||
		result.Stats.DetailsFailed != 0 || result.Coverage != nil {
		t.Fatalf("unexpected schedule: %+v, %v", result, err)
	}
	if event := result.Events[0]; event.ExternalID != "42" || event.Title != "Концерт группы" || event.StartsAt.Day() != 9 {
		t.Fatalf("unexpected session: %+v", event)
	}
}

func TestUnionPalaceSeparatesShowtimesAndKeepsExplicitDuration(t *testing.T) {
	const listing = `<div class="js-card-list">
  <a class="card" href="/afisha/family-show/">
    <div class="card-title">Зимняя сказка</div>
    <div class="card-details"><p>10 декабря 2026 в 10:00, 12:30</p><p>цена билета: 35.00, 22.00, 40.00 руб.</p></div>
  </a>
  <a class="card" href="/afisha/koncert%21/">
    <div class="card-title">Концерт «Зимний вечер»</div>
    <div class="card-details"><p>11 декабря 2026 в 18:00-21:00</p></div>
  </a>
</div>`
	loc := time.FixedZone("Minsk", 3*60*60)
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, loc)
	pages := scheduleDetailFixture{
		"https://rdkp.by/afisha/family-show/": `<header class="event-header"><dl><dt>10 декабря 2026 года</dt></dl></header>`,
		"https://rdkp.by/afisha/koncert%21/":  `<header class="event-header"><dl><dt>11 декабря 2026 год</dt></dl></header>`,
	}
	source := NewUnionPalace("Дворец культуры профсоюзов", "Минск", "", pages, loc)
	result, err := source.parse(context.Background(), []byte(listing), now, collector.Result{})
	if err != nil || len(result.Events) != 3 || result.Stats.Broken != 0 {
		t.Fatalf("unexpected schedule: %+v, %v", result, err)
	}
	first, second, concert := result.Events[0], result.Events[1], result.Events[2]
	if first.ExternalID == second.ExternalID || first.VenueName != unionPalaceVenue || first.PriceMin == nil ||
		*first.PriceMin != "22.00" || first.PriceMax == nil || *first.PriceMax != "40.00" || concert.EndsAt == nil ||
		concert.EndsAt.Format(time.RFC3339) != "2026-12-11T21:00:00+03:00" || concert.CategoryAlias != "concert" {
		t.Fatalf("unexpected sessions: %+v / %+v / %+v", first, second, concert)
	}
}
