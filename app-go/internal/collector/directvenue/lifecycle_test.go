package directvenue

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"afisha/internal/collector"
	"afisha/internal/store"

	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/net/html"
)

func TestDirectVenueStatusRequiresMatchingEvidence(t *testing.T) {
	loc := time.FixedZone("Minsk", 3*60*60)
	now := time.Date(2026, 12, 27, 0, 0, 0, 0, loc)
	rtbd := NewRTBD("РТБД", "Минск", "", nil, loc)
	initial := mustParseVenue(t, func() (collector.Result, error) {
		return rtbd.parse([]byte(rtbdBillFixture), now, collector.Result{})
	})[0]
	update := strings.Replace(rtbdBillFixture, `<div class="tce-event-day">02</div>`, `<div class="tce-event-status">Перанос</div>`, 1)
	postponed := mustParseVenue(t, func() (collector.Result, error) {
		return rtbd.parse([]byte(update), now, collector.Result{})
	})[0]
	if postponed.ExternalID != initial.ExternalID || postponed.Title != "" || postponed.Observation.Status != collector.ObservedPostponed {
		t.Fatalf("unexpected RTBD status: %+v", postponed)
	}

	philNow := time.Date(2026, 12, 1, 0, 0, 0, 0, loc)
	card := listingCard{path: "/ru/concert/pilot", status: collector.ObservedCancelled}
	detail := strings.Replace(detailFixture, `<div class="views-row">`, `<div class="views-row"><div class="views-field-field-status"><span class="field-content">Отменен</span></div>`, 1)
	changes, ok := philharmonicStatusUpdates([]byte(detail), card, "Филармония", philNow, philNow.AddDate(0, 0, 7))
	if !ok || len(changes) != 1 || changes[0].ExternalID != philharmonicSessionID(card.path, philNow.Add(15*time.Hour)) {
		t.Fatalf("unexpected Philharmonic status: %+v, %v", changes, ok)
	}
	if _, ok := philharmonicStatusUpdates([]byte(detailFixture), card, "Филармония", philNow, philNow.AddDate(0, 0, 7)); ok {
		t.Fatal("cancellation accepted without confirmation on the official detail page")
	}

	var result collector.Result
	updates := sessionUpdates{}
	updates.add(&result, initial)
	updates.add(&result, postponed)
	cancelled := statusUpdate(rtbd.name, initial.ExternalID, initial.SourceURL, collector.ObservedCancelled, "Отмена", now)
	updates.add(&result, cancelled)
	discardConflicts(&result)
	if len(result.Events) != 0 || result.Stats.Broken != 1 {
		t.Fatalf("contradictory status should leave the stored schedule unchanged: %+v", result)
	}
}

func TestMusicalImportLifecycle(t *testing.T) {
	const fixtureSlug = "integration-direct-lifecycle"
	ctx, db, sourceID, cityID, categoryID := directVenueDatabase(t, fixtureSlug, "https://musicaltheatre.by")

	loc := time.FixedZone("Minsk", 3*60*60)
	now := time.Date(2026, 12, 1, 9, 0, 0, 0, loc)
	source := NewMusical("Музыкальный театр", "Минск", "", nil, loc)
	const opening = `<ul class="accordion_square"><li><a href="#">ДЕКАБРЬ 2026</a><table class="table2">`
	const closing = `</table></li></ul>`
	row := func(day int, notice string) string {
		return fmt.Sprintf(`<tr><td><strong>%d</strong><br>начало: 19.00</td><td></td>
		<td><a href="/solovej">Соловей</a><a href="https://tce.by/shows.html?base=theatre&amp;data=4242">Билеты</a></td><td>%s</td></tr>`, day, notice)
	}
	st := store.New(db)
	imported := func(checkedAt time.Time, content string) {
		t.Helper()
		result, err := source.parse([]byte(opening+content+closing), checkedAt, collector.Result{})
		if err != nil || result.Stats.Broken != 0 {
			t.Fatalf("parse failed: %+v, %v", result.Stats, err)
		}
		for _, event := range result.Events {
			if event.Slug != "" {
				event.Slug = fixtureSlug + "-" + event.ExternalID
			}
			if _, err := st.Save(ctx, sourceID, cityID, categoryID, event); err != nil {
				t.Fatal(err)
			}
		}
	}
	assertState := func(status, observation string, scheduled, cancelled int) {
		t.Helper()
		var actualStatus, actualObservation, sourceURL string
		var activeCount, cancelledCount int
		err := db.QueryRow(ctx, `SELECT e.status, e.import_observation->>'status', e.source_url,
			count(*) FILTER (WHERE es.status='scheduled'), count(*) FILTER (WHERE es.status='cancelled')
			FROM event e JOIN event_session es ON es.event_id=e.id WHERE e.source_id=$1 GROUP BY e.id`, sourceID).
			Scan(&actualStatus, &actualObservation, &sourceURL, &activeCount, &cancelledCount)
		if err != nil || actualStatus != status || actualObservation != observation || activeCount != scheduled ||
			cancelledCount != cancelled || sourceURL != "https://musicaltheatre.by/solovej" {
			t.Fatalf("status=%s observation=%s url=%s scheduled=%d cancelled=%d err=%v",
				actualStatus, actualObservation, sourceURL, activeCount, cancelledCount, err)
		}
		var cards int
		if err := db.QueryRow(ctx, "SELECT count(*) FROM event WHERE source_id=$1", sourceID).Scan(&cards); err != nil || cards != 1 {
			t.Fatalf("expected one persisted card: count=%d, err=%v", cards, err)
		}
	}

	imported(now, row(5, ""))
	if _, err := db.Exec(ctx, "UPDATE event SET status='published' WHERE source_id=$1", sourceID); err != nil {
		t.Fatal(err)
	}
	imported(now.Add(time.Hour), "")
	assertState("published", "scheduled", 1, 0)
	checkedAt := now.Add(time.Hour)
	coverage := collector.ScheduleCoverage{CheckedAt: checkedAt, From: checkedAt, Until: checkedAt.AddDate(0, 0, 7)}
	if missing, err := st.FlagMissingSessions(ctx, sourceID, coverage, []string{}); err != nil || missing != 1 {
		t.Fatalf("expected one flagged session, got %d: %v", missing, err)
	}
	var flagged bool
	if err := db.QueryRow(ctx, `SELECT jsonb_exists(import_observation, 'listingMissingSince') FROM event WHERE source_id=$1`, sourceID).
		Scan(&flagged); err != nil || !flagged {
		t.Fatalf("missing-session flag not saved: %t, %v", flagged, err)
	}
	imported(now.Add(30*time.Minute), row(5, ""))
	if err := db.QueryRow(ctx, `SELECT jsonb_exists(import_observation, 'listingMissingSince') FROM event WHERE source_id=$1`, sourceID).
		Scan(&flagged); err != nil || !flagged {
		t.Fatalf("stale observation removed review flag: %t, %v", flagged, err)
	}
	assertState("published", "scheduled", 1, 0)
	imported(now.Add(2*time.Hour), row(5, "Перенос")+row(6, ""))
	assertState("draft", "scheduled", 1, 1)
	if err := db.QueryRow(ctx, `SELECT jsonb_exists(import_observation, 'listingMissingSince') FROM event WHERE source_id=$1`, sourceID).
		Scan(&flagged); err != nil || flagged {
		t.Fatalf("confirmed schedule did not clear review flag: %t, %v", flagged, err)
	}
	imported(now.Add(3*time.Hour), row(6, "Отменён"))
	imported(now.Add(4*time.Hour), row(6, "Отменён"))
	assertState("draft", "cancelled", 0, 2)
}

func directVenueDatabase(t *testing.T, fixtureSlug, baseURL string) (context.Context, *pgxpool.Pool, int, int, int) {
	t.Helper()
	databaseURL := os.Getenv("AFISHA_IMPORT_TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("AFISHA_IMPORT_TEST_DATABASE_URL is required for the PostgreSQL integration test")
	}
	ctx := context.Background()
	db, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)

	var sourceID, cityID, categoryID int
	err = db.QueryRow(ctx, `INSERT INTO source (city_id, name, slug, source_url, available, created_at)
		SELECT id, 'Lifecycle test', $1, $2, false, now() FROM city WHERE slug='minsk'
		RETURNING id, city_id`, fixtureSlug, baseURL).Scan(&sourceID, &cityID)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := db.Exec(ctx, "DELETE FROM event WHERE source_id=$1", sourceID); err != nil {
			t.Error(err)
		}
		if _, err := db.Exec(ctx, "DELETE FROM source WHERE id=$1", sourceID); err != nil {
			t.Error(err)
		}
	})
	if err := db.QueryRow(ctx, "SELECT id FROM category WHERE alias='theatre'").Scan(&categoryID); err != nil {
		t.Fatal(err)
	}

	return ctx, db, sourceID, cityID, categoryID
}

func TestKupalaMoveAdoptsLegacyCard(t *testing.T) {
	const fixtureSlug = "integration-kupala-move"
	ctx, db, sourceID, cityID, categoryID := directVenueDatabase(t, fixtureSlug, kupalaOrigin)
	loc := time.FixedZone("Minsk", 3*60*60)
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, loc)
	at := now.AddDate(0, 0, 2).Add(19 * time.Hour)
	source := NewKupala("Купаловский театр", "Минск", "", nil, loc)
	root, err := html.Parse(strings.NewReader(`<article>
		<div class="afisha__item-title"><a href="/performances/test/?afisha=175">Купалавы вечар</a></div>
		<div class="afisha__scene">Галоўная сцэна</div>
		<div class="afisha__dates"><a href="https://tce.by/shows.html?base=stage&amp;data=176">03.12</a></div>
	</article>`))
	if err != nil {
		t.Fatal(err)
	}
	card := findElement(root, "article")
	first, ok := source.parseCard(card, at, now)
	if !ok || first.LegacyExternalID == "" {
		t.Fatal("expected a known native performance and legacy identity")
	}
	first.ExternalID, first.LegacyExternalID, first.Slug = first.LegacyExternalID, "", fixtureSlug
	st := store.New(db)
	if created, err := st.Save(ctx, sourceID, cityID, categoryID, first); err != nil || !created {
		t.Fatalf("legacy import: created=%t, %v", created, err)
	}
	var eventID int
	if err := db.QueryRow(ctx, "UPDATE event SET status='published' WHERE source_id=$1 RETURNING id", sourceID).Scan(&eventID); err != nil {
		t.Fatal(err)
	}
	moved, ok := source.parseCard(card, at.Add(time.Hour), now.Add(time.Hour))
	if !ok || moved.LegacyExternalID == first.ExternalID {
		t.Fatal("expected a different legacy key when the time moved")
	}
	if created, err := st.Save(ctx, sourceID, cityID, categoryID, moved); err != nil || created {
		t.Fatalf("moved import: created=%t, %v", created, err)
	}
	var id, active, cancelled int
	var externalID, status string
	err = db.QueryRow(ctx, `SELECT e.id, e.external_id, e.status,
		count(*) FILTER (WHERE es.status='scheduled'), count(*) FILTER (WHERE es.status='cancelled')
		FROM event e JOIN event_session es ON es.event_id=e.id WHERE e.source_id=$1 GROUP BY e.id`, sourceID).
		Scan(&id, &externalID, &status, &active, &cancelled)
	if err != nil || id != eventID || externalID != moved.ExternalID || status != "draft" || active != 1 || cancelled != 1 {
		t.Fatalf("unexpected move: id=%d status=%q active=%d cancelled=%d err=%v", id, status, active, cancelled, err)
	}
	var cards int
	if err := db.QueryRow(ctx, "SELECT count(*) FROM event WHERE source_id=$1", sourceID).Scan(&cards); err != nil || cards != 1 {
		t.Fatalf("move duplicated the card: count=%d, error=%v", cards, err)
	}
}

func mustParseVenue(t *testing.T, parse func() (collector.Result, error)) []collector.Event {
	t.Helper()
	result, err := parse()
	if err != nil || len(result.Events) != 1 || result.Stats.Broken != 0 {
		t.Fatalf("unexpected result: %+v, %v", result, err)
	}
	return result.Events
}
