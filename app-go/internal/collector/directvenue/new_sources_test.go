package directvenue

import (
	"strings"
	"testing"
	"time"

	"afisha/internal/collector"
)

func TestMusicalCalendar(t *testing.T) {
	const body = `<ul class="accordion_square"><li><a href="#">ДЕКАБРЬ 2026</a><table class="table2">
<tr><td><strong>2</strong><br>Среда<br>начало: 19.00</td><td></td>
<td><a href="/solovej">Соловей</a><a href="https://tce.by/shows.html?base=theatre&amp;data=42">Билеты</a></td><td></td></tr>
<tr><td><strong>3</strong><br>начало: 19.00</td><td></td>
<td><a href="/other">Другой спектакль</a></td><td>Отменён</td></tr>
<tr><td><strong>4</strong><br>начало: 19.00</td><td></td>
<td><p><strong>Ах, этот вечер!</strong><br>концерт, посвящённый театру</p><a href="https://tce.by/shows.html?data=43">Билеты</a></td><td></td></tr>
<tr><td><strong>5</strong><br>начало: 11.00</td><td></td>
<td><p><strong>В. Баскин, Е. Муравьёв<br>Снегурочка</strong><br>мюзикл в одном действии</p>
<p><a href="https://tce.by/shows.html?base=theatre&amp;data=44">Билеты</a></p></td><td><img alt="премьера"></td></tr>
<tr><td><strong>5</strong><br>начало: 14.00</td><td></td>
<td><p><strong>В. Баскин, Е. Муравьёв<br>Снегурочка</strong><br>мюзикл в одном действии</p>
<p><a href="https://tce.by/shows.html?base=theatre&amp;data=45">Билеты</a></p></td><td></td></tr>
</table></li></ul>`
	loc := time.FixedZone("Minsk", 3*60*60)
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, loc)
	result, err := NewMusical("Музыкальный театр", "Минск", "", nil, loc).parse([]byte(body), now, collector.Result{})
	if err != nil || len(result.Events) != 4 || result.Stats.Broken != 1 {
		t.Fatalf("unexpected listing: %+v, error %v", result, err)
	}
	event := result.Events[0]
	if event.Title != "Соловей" || event.StartsAt.Format(time.RFC3339) != "2026-12-02T19:00:00+03:00" ||
		event.TicketURL != "https://tce.by/shows.html?base=theatre&data=42" || event.SourceURL != "https://musicaltheatre.by/solovej" ||
		event.Observation == nil || event.Observation.VerifiedForPublication {
		t.Fatalf("unexpected event: %+v", event)
	}
	if concert := result.Events[1]; concert.Title != "Ах, этот вечер!" || concert.SourceURL != "https://musicaltheatre.by/afisha" {
		t.Fatalf("unexpected concert without a separate announcement page: %+v", concert)
	}

	first, second := result.Events[2], result.Events[3]
	if first.Title != "Снегурочка" || second.Title != first.Title || first.SourceURL != "https://musicaltheatre.by/afisha" ||
		first.ExternalID == second.ExternalID || first.TicketURL == second.TicketURL ||
		first.StartsAt.Hour() != 11 || second.StartsAt.Hour() != 14 {
		t.Fatalf("unlinked performances were not imported separately: %+v, %+v", first, second)
	}
}

func TestSkylineSessions(t *testing.T) {
	const body = `<a href="/afisha/film%25d1%259e/">Название фильма</a><script type="application/json" id="__NUXT_DATA__">
[["ShallowReactive",1],{"pinia":2},["Reactive",3],{"mainStore":4},{"films":5},["Ref",6],[7],
{"name":8,"slug":9,"sessions":10},"Кино  &#8212; &laquo;A &amp; B&raquo;","film%d1%9e",[11,11],{"id":12,"hall":13,"fullDate":14},
"session-id","Зал 6","2027-01-15T14:35:00+03:00"]
</script>`
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	result, err := NewSkyline("SKYLINE", "Минск", "", nil).parse([]byte(body), now, collector.Result{})
	if err != nil || len(result.Events) != 1 || result.Stats.Broken != 0 {
		t.Fatalf("unexpected listing: %+v, error %v", result, err)
	}
	event := result.Events[0]
	if event.StartsAt.Format(time.RFC3339) != "2027-01-15T14:35:00+03:00" || event.ExternalID != "session-id" ||
		event.SourceURL != "https://skyline.by/afisha/film%25d1%259e/" || event.TicketURL != "" ||
		event.Observation == nil || event.Observation.Venue != skylineVenue+", Зал 6" ||
		event.Title != "Кино — «A & B»" || event.Observation.Title != event.Title {
		t.Fatalf("unexpected event: %+v", event)
	}
	moved := strings.Replace(body, "T14:35:00", "T15:35:00", 1)
	result, err = NewSkyline("SKYLINE", "Минск", "", nil).parse([]byte(moved), now, collector.Result{})
	if err != nil || len(result.Events) != 1 || result.Events[0].ExternalID != event.ExternalID ||
		!result.Events[0].StartsAt.Equal(event.StartsAt.Add(time.Hour)) || result.Coverage == nil ||
		result.Coverage.Until.Format(time.RFC3339) != "2027-01-16T00:00:00+03:00" {
		t.Fatalf("unexpected rescheduled showing or coverage: %+v, error %v", result, err)
	}
}
