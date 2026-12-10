package store

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"

	"afisha/internal/collector"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestDirectImportPublication(t *testing.T) {
	databaseURL := os.Getenv("AFISHA_IMPORT_TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("AFISHA_IMPORT_TEST_DATABASE_URL is required for the PostgreSQL integration test")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)

	var cityID, categoryID int
	if err := pool.QueryRow(ctx, `SELECT city.id, category.id FROM city CROSS JOIN category
		WHERE city.slug = 'minsk' AND category.alias = 'concert'`).Scan(&cityID, &categoryID); err != nil {
		t.Fatal(err)
	}
	const prefix = "integration-direct-publication-"
	addSource := func(name string) int {
		t.Helper()
		var id int
		if err := pool.QueryRow(ctx, `INSERT INTO source (city_id, name, slug, source_url, available, created_at, config)
			VALUES ($1, $2, $3, 'https://venue.example', false, now(), '{}'::jsonb) RETURNING id`,
			cityID, name, prefix+name).Scan(&id); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if _, err := pool.Exec(ctx, "DELETE FROM source WHERE id = $1", id); err != nil {
				t.Error(err)
			}
		})
		return id
	}
	directID, otherID := addSource("direct"), addSource("other")
	t.Cleanup(func() {
		if _, err := pool.Exec(ctx, "DELETE FROM event WHERE slug LIKE $1", prefix+"%"); err != nil {
			t.Error(err)
		}
	})

	now := time.Now().UTC().Truncate(time.Second)
	start := now.Add(24 * time.Hour)
	buildEvent := func(id, title string, starts time.Time) collector.Event {
		page := "https://venue.example/" + id
		address := "Test address " + id
		return collector.Event{
			ExternalID: id, Slug: prefix + id, Title: title, SourceURL: page,
			VenueName: "Test venue " + id, Address: address, StartsAt: starts,
			Observation: &collector.Observation{
				DirectSchedule: true, Status: collector.ObservedScheduled, CheckedAt: now,
				StartsAt: starts.Format(time.RFC3339), URL: page, Venue: "Test venue " + id, Address: address,
			},
		}
	}

	store := New(pool)
	save := func(sourceID int, event collector.Event, wantCreated bool) {
		t.Helper()
		created, err := store.Save(ctx, sourceID, cityID, categoryID, event)
		if err != nil || created != wantCreated {
			t.Fatalf("Save(%q) created=%v err=%v, expected created=%v", event.ExternalID, created, err, wantCreated)
		}
	}
	assertStatus := func(id, want string) {
		t.Helper()
		var status string
		if err := pool.QueryRow(ctx, "SELECT status FROM event WHERE slug = $1", prefix+id).Scan(&status); err != nil || status != want {
			t.Fatalf("%s status=%q err=%v, expected %q", id, status, err, want)
		}
	}

	disabled := buildEvent("disabled", "Проверка отключённой публикации", start)
	save(directID, disabled, true)
	assertStatus("disabled", "draft")
	original := buildEvent("original", "Проверка: свет, тень", start)
	original.TicketURL = "https://tickets.example/410"
	save(otherID, original, true)
	var originalID int
	if err := pool.QueryRow(ctx, "UPDATE event SET status = 'published' WHERE slug = $1 RETURNING id", original.Slug).Scan(&originalID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE source SET config = '{"auto_publish_direct":true,"direct_schedule":true}' WHERE id = $1`, directID); err != nil {
		t.Fatal(err)
	}

	t.Run("published duplicate ignores punctuation and venue", func(t *testing.T) {
		duplicate := buildEvent("duplicate", "ПРОВЕРКА СВЕТ ТЕНЬ", start)
		save(directID, duplicate, true)
		assertStatus("duplicate", "duplicate")
		var primaryID int
		if err := pool.QueryRow(ctx, "SELECT duplicate_of_id FROM event WHERE slug = $1", duplicate.Slug).
			Scan(&primaryID); err != nil || primaryID != originalID {
			t.Fatalf("original=%d expected=%d err=%v", primaryID, originalID, err)
		}
	})

	t.Run("verified session keeps display punctuation", func(t *testing.T) {
		event := buildEvent("verified", "ПРОВЕРКА: СВЕТ, ТЕНЬ", start.Add(time.Hour))
		save(directID, event, true)
		save(directID, event, false)
		assertStatus("verified", "published")
		var display, raw string
		if err := pool.QueryRow(ctx, `SELECT title, import_observation->>'displayedTitle'
			FROM event WHERE slug = $1`, event.Slug).Scan(&display, &raw); err != nil ||
			display != "Проверка: свет, тень" || raw != event.Title {
			t.Fatalf("display=%q raw=%q err=%v", display, raw, err)
		}
	})

	t.Run("conflicting ticket link stays under review", func(t *testing.T) {
		event := buildEvent("conflict", "Другое название", start.Add(2*time.Hour))
		event.TicketURL = original.TicketURL
		save(directID, event, true)
		assertStatus("conflict", "draft")
		save(directID, event, false)
		assertStatus("conflict", "draft")
		var issue string
		if err := pool.QueryRow(ctx, `SELECT import_observation->'issues'->>0 FROM event WHERE slug = $1`, event.Slug).
			Scan(&issue); err != nil || issue == "" {
			t.Fatalf("issue=%q err=%v", issue, err)
		}
	})

	t.Run("existing drafts remain under editorial control", func(t *testing.T) {
		save(directID, disabled, false)
		assertStatus("disabled", "draft")
	})

	t.Run("separate draft run never changes public cards or marks a new draft duplicate", func(t *testing.T) {
		event := buildEvent("parallel", original.Title, start)
		event.Observation.ParallelDraft = true
		save(directID, event, true)
		save(directID, event, false)
		assertStatus("parallel", "draft")

		published := buildEvent("shadow-protected", "Опубликованная карточка прямого источника", start)
		save(directID, published, true)
		assertStatus("shadow-protected", "published")
		save(directID, collector.Event{ExternalID: published.ExternalID, Observation: &collector.Observation{
			ParallelDraft: true, Status: collector.ObservedCancelled, CheckedAt: now.Add(time.Second),
			StatusURL: published.SourceURL, URL: published.SourceURL,
		}}, false)

		coverage := collector.ScheduleCoverage{From: start.Add(-time.Hour), Until: start.Add(time.Hour), CheckedAt: now.Add(time.Minute)}
		if _, err := store.FlagMissingDraftSessions(ctx, directID, coverage, []string{disabled.ExternalID}); err != nil {
			t.Fatal(err)
		}
		assertStatus("shadow-protected", "published")
		for slug, expected := range map[string]bool{published.Slug: false, event.Slug: true} {
			var missing bool
			if err := pool.QueryRow(ctx, `SELECT jsonb_exists(import_observation, 'listingMissingSince')
				FROM event WHERE slug = $1`, slug).Scan(&missing); err != nil || missing != expected {
				t.Fatalf("slug=%q missing=%v expected=%v err=%v", slug, missing, expected, err)
			}
		}
	})

	t.Run("comparison uses normalized title and time and keeps baseline scope visible", func(t *testing.T) {
		var aggregatorID int
		if err := pool.QueryRow(ctx, "SELECT id FROM source WHERE slug = 'bezkassira'").Scan(&aggregatorID); err != nil {
			t.Fatal(err)
		}
		date := start.AddDate(0, 0, 10)
		reference := buildEvent("compare-match", "Сверка: Первый, концерт", date)
		reference.Observation.ParallelDraft = true
		save(directID, reference, true)
		additional := buildEvent("compare-extra", "Прямой показ", date.Add(time.Hour))
		additional.Observation.ParallelDraft = true
		save(directID, additional, true)
		byTicket := buildEvent("compare-ticket", "Официальное название вечера", date.Add(3*time.Hour))
		byTicket.Observation.ParallelDraft = true
		const activityID = "993000111"
		byTicket.Observation.BezKassiraActivityID = activityID
		save(directID, byTicket, true)

		addBaseline := func(event collector.Event) {
			t.Helper()
			event.Observation.DirectSchedule = false
			save(aggregatorID, event, true)
			if _, err := pool.Exec(ctx, "UPDATE event SET status = 'published' WHERE slug = $1", event.Slug); err != nil {
				t.Fatal(err)
			}
		}
		addBaseline(buildEvent("baseline-match", "Сверка первый концерт", date))
		missing := buildEvent("baseline-missing", "Выступление только в агрегаторе", date.Add(2*time.Hour))
		missing.VenueName = reference.VenueName
		addBaseline(missing)
		alias := buildEvent("baseline-ticket", "Другое название того же вечера", date.Add(3*time.Hour))
		alias.ExternalID = activityID
		addBaseline(alias)
		addBaseline(buildEvent("baseline-unrelated", "Площадка вне сверки", date.Add(4*time.Hour)))

		rows, err := store.CompareDirect(ctx, prefix+"direct", date, date.Add(5*time.Hour))
		if err != nil || len(rows) != 4 {
			t.Fatalf("comparison returned %+v, %v", rows, err)
		}
		for i, state := range []string{"matched", "direct_only", "aggregator_only", "matched_ticket"} {
			if rows[i].State != state || !rows[i].PriceMissing || !rows[i].TicketMissing {
				t.Fatalf("unexpected row %d: %+v", i, rows[i])
			}
		}
	})

	t.Run("Sport Palace comparison matches the full source title only at the same venue and time", func(t *testing.T) {
		var palaceID, bezKassiraID int
		if err := pool.QueryRow(ctx, `
			SELECT palace.id, bez.id FROM source palace CROSS JOIN source bez
			WHERE palace.slug = 'sportpalace-minsk' AND bez.slug = 'bezkassira'`).Scan(&palaceID, &bezKassiraID); err != nil {
			t.Fatal(err)
		}
		date := start.AddDate(0, 0, 25)
		const title = "Шоу Уральские пельмени «Новогоднее»"
		direct := buildEvent("palace-direct", "Новогоднее", date)
		direct.Observation.ParallelDraft = true
		direct.Observation.DisplayedTitle = title
		save(palaceID, direct, true)

		sameShow := buildEvent("palace-baseline", title, date)
		sameShow.Observation.DisplayedTitle = title + " в Минске"
		sameShow.VenueName, sameShow.Address = direct.VenueName, direct.Address
		otherShow := buildEvent("palace-baseline-other-time", title, date.Add(time.Hour))
		otherShow.VenueName, otherShow.Address = direct.VenueName, direct.Address
		otherVenue := buildEvent("palace-baseline-other-venue", title, date)
		for _, baseline := range []collector.Event{sameShow, otherShow, otherVenue} {
			baseline.Observation.DirectSchedule = false
			save(bezKassiraID, baseline, true)
			if _, err := pool.Exec(ctx, "UPDATE event SET title = $1, status = 'published' WHERE slug = $2", title, baseline.Slug); err != nil {
				t.Fatal(err)
			}
		}
		rows, err := store.CompareDirect(ctx, "sportpalace-minsk", date, date.Add(2*time.Hour))
		if err != nil || len(rows) != 2 || rows[0].State != "matched_source_title" || rows[1].State != "aggregator_only" {
			t.Fatalf("comparison returned %+v, %v", rows, err)
		}
	})

	t.Run("Estrada borrows only a confirmed BezKassira price", func(t *testing.T) {
		var estradaID, bezKassiraID int
		if err := pool.QueryRow(ctx, `
			SELECT estrada.id, bez.id FROM source estrada CROSS JOIN source bez
			WHERE estrada.slug = 'estrada-theatre' AND bez.slug = 'bezkassira'`).Scan(&estradaID, &bezKassiraID); err != nil {
			t.Fatal(err)
		}
		low, high := "55.00", "65.00"
		date := start.AddDate(0, 0, 15)
		const priceURL = "https://bezkassira.by/test-event/"
		addBaseline := func(id, title string, showing collector.Event) int {
			t.Helper()
			baseline := buildEvent(id, title, showing.StartsAt)
			baseline.VenueName, baseline.Address = showing.VenueName, showing.Address
			baseline.PriceMin, baseline.PriceMax, baseline.SourceURL = &low, &high, priceURL
			baseline.Observation = nil
			save(bezKassiraID, baseline, true)
			var eventID int
			if err := pool.QueryRow(ctx, `UPDATE event SET title = $2, status = 'published'
				WHERE slug = $1 RETURNING id`, baseline.Slug, title).Scan(&eventID); err != nil {
				t.Fatal(err)
			}
			return eventID
		}
		assertPrice := func(event collector.Event, expectedMin, expectedMax string, expectedSourceID int) {
			t.Helper()
			var min, max, ticket string
			var data []byte
			if err := pool.QueryRow(ctx, `SELECT COALESCE(price_min::text, ''), COALESCE(price_max::text, ''),
				COALESCE(ticket_url, ''), import_observation FROM event WHERE slug = $1`, event.Slug).
				Scan(&min, &max, &ticket, &data); err != nil {
				t.Fatal(err)
			}
			var observation collector.Observation
			if err := json.Unmarshal(data, &observation); err != nil {
				t.Fatal(err)
			}
			wantSource := collector.PriceSource{Slug: "bezkassira", URL: priceURL, EventID: expectedSourceID}
			if min != expectedMin || max != expectedMax || ticket != event.TicketURL ||
				expectedSourceID == 0 && observation.PriceSource != nil ||
				expectedSourceID != 0 && (observation.PriceSource == nil || *observation.PriceSource != wantSource ||
					observation.PriceMin == nil || *observation.PriceMin != expectedMin ||
					observation.PriceMax == nil || *observation.PriceMax != expectedMax) {
				t.Fatalf("%s price=%s–%s ticket=%s source=%+v", event.Slug, min, max, ticket, observation.PriceSource)
			}
		}
		direct := buildEvent("estrada-master", "Мастер и Маргарита", date)
		direct.TicketURL = "https://saleframe.24afisha.by/?sid=1"
		direct.Observation.ParallelDraft = true
		direct.Observation.Genre = "Мистический мюзикл"
		save(estradaID, direct, true)
		assertPrice(direct, "", "", 0)
		bezID := addBaseline("estrada-master-bez", "Мистический мюзикл «Мастер и Маргарита»", direct)
		save(estradaID, direct, false)
		assertPrice(direct, low, high, bezID)
		assertStatus(direct.ExternalID, "draft")

		legacy := buildEvent("estrada-prime", "Новогодняя вечеринка", date.Add(time.Hour))
		legacy.Observation.ParallelDraft = true
		addBaseline("estrada-prime-bez", `Шоу-программа "Новогодняя вечеринка"`, legacy)
		save(estradaID, legacy, true)
		rows, err := store.CompareDirect(ctx, "estrada-theatre", date, date.Add(2*time.Hour))
		if err != nil || len(rows) != 2 || rows[0].State != "matched_source_title" ||
			rows[1].State != "matched_source_title" || rows[0].PriceMissing || rows[1].PriceMissing {
			t.Fatalf("comparison returned %+v, %v", rows, err)
		}

		unquoted := buildEvent("estrada-hits", "Новогодние хиты", date.Add(2*time.Hour))
		unquoted.Observation.ParallelDraft = true
		unquoted.Observation.Genre = "Караоке-шоу"
		unquotedID := addBaseline("estrada-hits-bez", "Караоке-шоу: Новогодние хиты", unquoted)
		save(estradaID, unquoted, true)
		assertPrice(unquoted, low, high, unquotedID)

		for i, mismatch := range []string{"venue", "time", "genre", "ambiguous"} {
			t.Run(mismatch, func(t *testing.T) {
				show := buildEvent("estrada-"+mismatch, "Отдельный спектакль", date.Add(time.Duration(i+3)*time.Hour))
				show.Observation.ParallelDraft = true
				show.Observation.Genre = "Мюзикл-биография"
				candidate := show
				title := "Мюзикл-биография «Отдельный спектакль»"
				switch mismatch {
				case "venue":
					candidate.VenueName = "Другой зал"
				case "time":
					candidate.StartsAt = candidate.StartsAt.Add(time.Minute)
				case "genre":
					title = "Караоке-шоу «Отдельный спектакль»"
				case "ambiguous":
					addBaseline(show.ExternalID+"-extra", title, candidate)
				}
				addBaseline(show.ExternalID+"-bez", title, candidate)
				save(estradaID, show, true)
				assertPrice(show, "", "", 0)
			})
		}

		if _, err := pool.Exec(ctx, "UPDATE event SET price_min = 48 WHERE id = $1", bezID); err != nil {
			t.Fatal(err)
		}
		save(estradaID, direct, false)
		assertPrice(direct, "48.00", high, bezID)
		if _, err := pool.Exec(ctx, "UPDATE event_session SET status = 'cancelled' WHERE event_id = $1", bezID); err != nil {
			t.Fatal(err)
		}
		save(estradaID, direct, false)
		assertPrice(direct, "", "", 0)
		if _, err := pool.Exec(ctx, "UPDATE event_session SET status = 'scheduled' WHERE event_id = $1", bezID); err != nil {
			t.Fatal(err)
		}
		save(estradaID, direct, false)
		assertPrice(direct, "48.00", high, bezID)
		direct.PriceMin = &low
		save(estradaID, direct, false)
		assertPrice(direct, low, "", 0)
		direct.PriceMin = nil
		save(estradaID, direct, false)
		assertPrice(direct, low, "", 0)
	})

	t.Run("missing and failed checks remain separate from confirmed changes", func(t *testing.T) {
		event := buildEvent("monitored", "Проверка истории изменений", start)
		save(directID, event, true)
		coverage := collector.ScheduleCoverage{From: start.Add(-time.Hour), Until: start.Add(time.Hour), CheckedAt: now.Add(time.Second)}
		if _, err := store.FlagMissingSessions(ctx, directID, coverage, []string{}); err != nil {
			t.Fatal(err)
		}
		save(directID, collector.Event{ExternalID: event.ExternalID, Observation: &collector.Observation{
			Status: collector.ObservedUnavailable, URL: event.SourceURL, CheckedAt: now.Add(2 * time.Second), CheckError: "timeout",
		}}, false)

		check := func(status string, missing, failed bool, changedAt string) {
			t.Helper()
			var gotStatus string
			var gotMissing, gotFailed bool
			var gotChange string
			if err := pool.QueryRow(ctx, `
				SELECT import_observation->>'status', jsonb_exists(import_observation, 'listingMissingSince'),
					jsonb_exists(import_observation, 'checkError'), COALESCE(import_observation->>'scheduleChangedAt', '')
				FROM event WHERE slug = $1`, event.Slug).
				Scan(&gotStatus, &gotMissing, &gotFailed, &gotChange); err != nil || gotStatus != status ||
				gotMissing != missing || gotFailed != failed || gotChange != changedAt {
				t.Fatalf("status=%q missing=%v failed=%v changed=%q err=%v", gotStatus, gotMissing, gotFailed, gotChange, err)
			}
		}
		check(collector.ObservedScheduled, true, true, "")
		event.StartsAt = start.Add(3 * time.Hour)
		event.Observation.StartsAt = event.StartsAt.Format(time.RFC3339)
		event.Observation.CheckedAt = now.Add(3 * time.Second)
		save(directID, event, false)
		changedAt := event.Observation.CheckedAt.Format(time.RFC3339)
		check(collector.ObservedScheduled, false, false, changedAt)

		event.Observation.CheckedAt = now.Add(4 * time.Second)
		save(directID, event, false)
		check(collector.ObservedScheduled, false, false, changedAt)
	})

	for _, test := range []struct {
		id     string
		change func(*collector.Event)
	}{
		{"stale", func(e *collector.Event) { e.Observation.CheckedAt = now.Add(-31 * time.Hour) }},
		{"unknown-source", func(e *collector.Event) { e.SourceURL = "https://other.example/event"; e.Observation.URL = e.SourceURL }},
		{"missing-start", func(e *collector.Event) { e.Observation.StartsAt = "" }},
		{"missing-address", func(e *collector.Event) { e.Address = "" }},
		{"unknown-provenance", func(e *collector.Event) { e.Observation.DirectSchedule = false }},
		{"title-review", func(e *collector.Event) { e.Title = "Концерт для скрипки" }},
	} {
		t.Run(test.id, func(t *testing.T) {
			event := buildEvent(test.id, "Карточка для проверки "+test.id, start)
			test.change(&event)
			save(directID, event, true)
			assertStatus(test.id, "draft")
		})
	}
}
