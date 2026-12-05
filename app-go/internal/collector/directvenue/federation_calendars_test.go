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

type scheduleDetailFixture map[string]string

func (f scheduleDetailFixture) Get(_ context.Context, address string) ([]byte, error) {
	body, found := f[address]
	if !found {
		return nil, fmt.Errorf("unexpected detail path %s", address)
	}
	return []byte(body), nil
}

func (scheduleDetailFixture) Robots(context.Context, string, string) (*robotstxt.Group, error) {
	return nil, nil
}

func TestYunostConfirmsStartAndVenueBeforeImport(t *testing.T) {
	const listing = `<div class="slick-new-schedule">
<div class="hsc-item" data-time="03.12.26"><a class="hsc-link" href="/gamecenter/42/">
<div class="hsc-league">Betera-Экстралига</div><span class="hsc-team-name">Юность</span>
<span class="hsc-team-name">Гомель</span><div class="hsc-match-time">17:55</div>
</a></div>
<div class="hsc-item" data-time="03.12.26"><a class="hsc-link" href="/gamecenter/43/">
<div class="hsc-league">Betera-Экстралига</div><span class="hsc-team-name">Гомель</span>
<span class="hsc-team-name">Юность</span><div class="hsc-match-time">18:30</div>
</a></div></div>`
	const details = `<div class="game-header">
<div class="game-header-number">Betera-Экстралига, игра №10</div>
<div class="game-header-place">Чижовка-Арена, г. Минск</div>
<a class="game-header-team-name">Юность</a><a class="game-header-team-name">Гомель</a>
<div class="game-header-info-time">17:55</div>
<div class="game-header-info-date">3 декабря 2026, Четверг</div></div>`
	const path = "https://hockey.by/gamecenter/42/"
	loc := time.FixedZone("Minsk", 3*60*60)
	now := time.Date(2026, 12, 2, 18, 30, 0, 0, loc)
	client := scheduleDetailFixture{path: details}
	source := NewYunost("Юность", "Минск", "", client, loc)
	result, err := source.parse(context.Background(), []byte(listing), now, nil, collector.Result{})
	if err != nil || len(result.Events) != 1 || result.Stats.Broken != 0 || result.Stats.DetailsFailed != 0 {
		t.Fatalf("unexpected schedule: %+v, %v", result, err)
	}
	event := result.Events[0]
	if event.ExternalID != "42" || event.VenueName != chizhovkaVenue || event.StartsAt.Format("15:04") != "17:55" || event.TicketURL != "" {
		t.Fatalf("unexpected match: %+v", event)
	}
	client[path] = strings.Replace(details, "17:55", "19:00", 1)
	result, err = source.parse(context.Background(), []byte(listing), now, nil, collector.Result{})
	if err != nil || len(result.Events) != 0 || result.Stats.Broken != 1 {
		t.Fatalf("a conflicting time was accepted: %+v, %v", result, err)
	}
}

func TestRGUORBasketballKeepsDivisionsAndIgnoresCeremonies(t *testing.T) {
	const intro = `С 4 по 6 декабря 2026 года в Минске на базе спортивного комплекса РГУОР (ул. Филимонова, 51Б) состоятся международные соревнования по баскетболу.`
	const listing = `<div class="big-news"><a href="/novosti/raznoe/42-turnir"><p>` + intro + `</p></a></div>`
	const details = `<div itemprop="articleBody"><p>` + intro + `</p>
<p><strong>Расписание матчей турнира</strong>:</p>
<p><strong>1-й день. 4 декабря 2026 года</strong></p>
<p><span>9:00 Беларусь – Россия (девушки)</span><br><span>14:00 Беларусь – Россия (юноши)</span>
<br><span>18:00 – Церемония открытия</span></p>
<p><strong>Прямые трансляции</strong></p>
</div>`
	loc := time.FixedZone("Minsk", 3*60*60)
	now := time.Date(2026, 12, 2, 18, 30, 0, 0, loc)
	client := scheduleDetailFixture{"https://belarus.basketball/novosti/raznoe/42-turnir": details}
	source := NewRGUORBasketball("РГУОР", "Минск", "", client, loc)
	result, err := source.parse(context.Background(), []byte(listing), now, nil, collector.Result{})
	if err != nil || len(result.Events) != 2 || result.Stats.Broken != 0 {
		t.Fatalf("unexpected schedule: %+v, %v", result, err)
	}
	first, second := result.Events[0], result.Events[1]
	if first.ExternalID == second.ExternalID || first.StartsAt.Format(time.RFC3339) != "2026-12-04T09:00:00+03:00" ||
		first.VenueName != rguorVenue || first.Address != rguorAddress || second.Observation.Notice != "турнира" {
		t.Fatalf("unexpected matches: %+v / %+v", first, second)
	}
}
