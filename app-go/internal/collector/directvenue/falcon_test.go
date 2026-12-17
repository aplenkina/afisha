package directvenue

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"afisha/internal/collector"
)

const falconTestOrigin = "https://falconclub.by"

func falconCard(title string, slots ...string) string {
	return `<h1>` + title + ` <span>Original title</span></h1>
<div id="b-table-calendar" class="b-table-wrapper">` + strings.Join(slots, "") + `</div>`
}

func falconSlot(day, clock, hall string) string {
	return fmt.Sprintf(`<div class="time"><a class="b-show" data-eventname="%s" data-date="%s" data-time="%s:00">%s</a><span>2D</span></div>`,
		hall, day, clock, clock)
}

func TestFalconReadsOfficialFilmAndSpecialScreeningCards(t *testing.T) {
	const (
		film    = "/butik-kino/repertuar/film/"
		special = "/butik-kino/repertuar/special_/"
	)
	pages := scheduleDetailFixture{
		falconTestOrigin + "/butik-kino/": `<a href="` + film + `"></a>
<a href="https://falconclub.by` + special + `"></a>
<a href="/butik-kino/repertuar/na-yazyke-originala/"></a>
<a href="https://example.com/butik-kino/repertuar/other/"></a>`,
		falconTestOrigin + falconRepertory: `<a href="` + film + `"></a>`,
		falconTestOrigin + film: falconCard("Человек с мешком",
			falconSlot("2026-12-17", "10:00", "Зал № 2"),
			falconSlot("2026-12-17", "16:20", "Зал № 2 (Реклайнеры)"),
			falconSlot("2026-12-20", "17:15", "Зал № 2")),
		falconTestOrigin + special: falconCard("Иоланта и Щелкунчик",
			falconSlot("2026-12-31", "17:00", "Зал № 3 (Dolby Atmos)"),
			falconSlot("2027-01-01", "17:00", "Зал № 3")),
	}
	loc := time.FixedZone("MSK", 3*60*60)
	now := time.Date(2026, 12, 17, 11, 0, 0, 0, loc)
	source := NewFalcon("Falcon", "Минск", "", pages, loc)
	result, err := source.collect(context.Background(), now, nil, collector.Result{})
	if err != nil || len(result.Events) != 3 || result.Stats.Broken != 0 || result.Stats.DetailsFailed != 0 || result.Stats.Past != 1 {
		t.Fatalf("unexpected schedule: %+v, %v", result, err)
	}
	first, last := result.Events[0], result.Events[2]
	if first.Title != "Человек с мешком" || first.SourceURL != falconTestOrigin+film ||
		first.ExternalID != sessionHash("Зал №2|2026-12-17T16:20:00+03:00") ||
		first.Observation.Venue != falconVenue+", Зал №2" || first.Observation.Notice != "2D" {
		t.Fatalf("unexpected regular screening: %+v", first)
	}
	if last.Title != "Иоланта и Щелкунчик" || last.StartsAt.Format(time.RFC3339) != "2026-12-31T17:00:00+03:00" ||
		last.SourceURL != falconTestOrigin+special {
		t.Fatalf("unexpected special screening: %+v", last)
	}
}

func TestFalconRejectsConflictingAndInvalidSlots(t *testing.T) {
	loc := time.FixedZone("MSK", 3*60*60)
	now := time.Date(2026, 12, 31, 11, 0, 0, 0, loc)
	source := NewFalcon("Falcon", "Минск", "", nil, loc)
	result := collector.Result{}
	updates := sessionUpdates{}

	sameSlot := falconSlot("2027-01-01", "15:20", "Зал № 2")
	until := now.AddDate(0, 0, 3)
	source.readFilm([]byte(falconCard("Первый фильм", sameSlot, sameSlot)), falconTestOrigin+"/first", now, until, &result, updates)
	if len(result.Events) != 1 || result.Stats.Broken != 0 {
		t.Fatalf("repeated markup changed the schedule: %+v", result)
	}
	badSlot := strings.Replace(sameSlot, ">15:20<", ">18:20<", 1)
	source.readFilm([]byte(falconCard("Второй фильм", sameSlot, badSlot)), falconTestOrigin+"/second", now, until, &result, updates)
	discardConflicts(&result)
	if len(result.Events) != 0 || result.Stats.Broken != 2 {
		t.Fatalf("conflicting or malformed slots were accepted: %+v", result)
	}
}
