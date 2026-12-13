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

func TestYunostImportsHomeMatchesFromClubCalendar(t *testing.T) {
	const homeMatch = `<div class="scs-slide">
<a class="gamecenter-link" href="https://hockey.by/gamecenter/442268/">
<span class="scs-team-name">Юность</span><span class="scs-team-name">Авиатор</span>
<div class="scs-right-date">21 дек 2026</div>
<div class="scs-right-league"><span>Betera-Экстралига</span><span>Купить билет</span></div>
</a></div>`
	const details = `<div class="game-header">
<div class="game-header-number">Betera-Экстралига, игра №227</div>
<div class="game-header-place">Чижовка-Арена, г. Минск</div>
<a class="game-header-team-name">Юность</a><a class="game-header-team-name">Авиатор</a>
<div class="game-header-info-time">19:00</div>
<div class="game-header-info-date">21 декабря 2026, Понедельник</div></div>`
	secondHomeMatch := strings.NewReplacer("442268", "442282", "21 дек", "23 дек").Replace(homeMatch)
	awayMatch := strings.NewReplacer("442268", "42", "Юность", "Авиатор", "Авиатор", "Юность").Replace(homeMatch)
	listing := `<div class="slick-clubs-schedule">` + homeMatch + secondHomeMatch + awayMatch + `</div>`
	const firstPath = "https://hockey.by/gamecenter/442268/"
	const secondPath = "https://hockey.by/gamecenter/442282/"
	loc := time.FixedZone("Minsk", 3*60*60)
	now := time.Date(2026, 12, 13, 12, 0, 0, 0, loc)
	client := scheduleDetailFixture{
		"https://junost.hockey.by/": listing,
		firstPath:                   details,
		secondPath:                  strings.NewReplacer("21 декабря", "23 декабря", "Понедельник", "Среда").Replace(details),
	}
	source := NewYunost("Юность", "Минск", "", client, loc)
	result, err := source.parse(context.Background(), []byte(listing), now, nil, collector.Result{})
	if err != nil || len(result.Events) != 2 || result.Stats.Broken != 0 || result.Stats.DetailsFailed != 0 {
		t.Fatalf("unexpected schedule: %+v, %v", result, err)
	}
	for i, want := range []string{"2026-12-21T19:00:00+03:00", "2026-12-23T19:00:00+03:00"} {
		event := result.Events[i]
		if event.VenueName != chizhovkaVenue || event.StartsAt.Format(time.RFC3339) != want || event.TicketURL != "" {
			t.Fatalf("unexpected match: %+v", event)
		}
	}
	client[firstPath] = strings.NewReplacer("21 декабря", "22 декабря", "Понедельник", "Вторник").Replace(details)
	result, err = source.parse(context.Background(), []byte(listing), now, nil, collector.Result{})
	if err != nil || len(result.Events) != 1 || result.Events[0].SourceURL != secondPath || result.Stats.Broken != 1 {
		t.Fatalf("a conflicting club date was accepted: %+v, %v", result, err)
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
