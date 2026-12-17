package directvenue

import (
	"strings"
	"testing"
	"time"

	"afisha/internal/collector"
)

const mooonFixture = `<script type="application/json" id="__NEXT_DATA__">
{"props":{"pageProps":{"city":{"id":1,"cityKey":"minsk"},"events":[
{"id":21,"title":"Кино: вечер","available":true,"shows":[
{"id":42,"eventId":21,"cityId":1,"cinema":"mooon в ТРЦ Palazzo","cinemaAddress":"Минск, ул. Тимирязева, 74а",
 "auditorium":{"name":"Зал 1"},"timestamp":"2026-12-02T15:30:00Z","start":"2026-12-02T18:30:00Z",
 "duration":6000,"end":"2026-12-02T20:10:00Z","noSeats":true}]},
{"id":22,"title":"Закрытый показ","available":true,"privateClub":true,"shows":[{}]}
]}}}
</script>`

func TestMooonChecksMinskClockAndIncludesAuditorium(t *testing.T) {
	loc := time.FixedZone("Minsk", 3*60*60)
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, loc)
	source := NewMooon("mooon", "Минск", "", nil, loc)
	result, err := source.parse([]byte(mooonFixture), now, collector.Result{})
	if err != nil || len(result.Events) != 1 || result.Stats.Broken != 0 || result.Coverage == nil ||
		result.Coverage.Until.Format(time.RFC3339) != "2026-12-03T00:00:00+03:00" {
		t.Fatalf("unexpected schedule: %+v, %v", result, err)
	}
	session := result.Events[0]
	if session.ExternalID != "42" || session.StartsAt.Format(time.RFC3339) != "2026-12-02T18:30:00+03:00" ||
		session.EndsAt == nil || session.EndsAt.Format(time.RFC3339) != "2026-12-02T20:10:00+03:00" ||
		session.SourceURL != "https://mooon.by/afisha/minsk" || session.TicketURL != "" || session.Observation.Status != collector.ObservedSoldOut ||
		session.Observation.Venue != "mooon в ТРЦ Palazzo, Зал 1" || session.Observation.VerifiedForPublication {
		t.Fatalf("unexpected session: %+v", session)
	}
	wrongClock := strings.Replace(mooonFixture, "18:30:00Z", "19:30:00Z", 1)
	result, err = source.parse([]byte(wrongClock), now, collector.Result{})
	if err != nil || len(result.Events) != 0 || result.Coverage != nil || result.Stats.Broken != 1 {
		t.Fatalf("contradictory time was accepted: %+v, %v", result, err)
	}
}

func TestMooonKeepsLocalDateWhenSourceMirrorsTheDisplayClock(t *testing.T) {
	loc := time.FixedZone("Minsk", 3*60*60)
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, loc)
	source := NewMooon("mooon", "Минск", "", nil, loc)
	fixture := strings.NewReplacer(
		"15:30:00Z", "22:30:00.000Z",
		"18:30:00Z", "22:30:00.000Z",
		"2026-12-02T20:10:00Z", "2026-12-03T00:10:00.000Z",
	).Replace(mooonFixture)
	result, err := source.parse([]byte(fixture), now, collector.Result{})
	if err != nil || len(result.Events) != 1 || result.Stats.Broken != 0 || result.Coverage == nil {
		t.Fatalf("unexpected schedule: %+v, %v", result, err)
	}
	session := result.Events[0]
	if session.StartsAt.Format(time.RFC3339) != "2026-12-02T22:30:00+03:00" ||
		session.EndsAt == nil || session.EndsAt.Format(time.RFC3339) != "2026-12-03T00:10:00+03:00" {
		t.Fatalf("incorrect local times: %+v", session)
	}
}
