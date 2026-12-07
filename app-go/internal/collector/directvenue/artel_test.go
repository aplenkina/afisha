package directvenue

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestArtelSeparatesSessionsAndRejectsMismatchedWeekday(t *testing.T) {
	const page = `<title>Выставка «` + artelShowTitle + `» в Минске</title>
	<div class="tn-atom">Вт, 8 декабря 18:00<br>
		Сб, 12 декабря 14:00/16:00/18:00<br>
		Сб, 13 декабря 13:00<br><strong>Как попасть на экскурсию: </strong>
		<br><strong>Продолжительность экскурсии: 1 час</strong></div>
	<div class="t774__content"><div class="t-card__title"><a href="` + artelTicketPage + `">Взрослый билет</a></div>
		<div class="t-card__descr"><strong>25 BYN</strong></div></div>
	<div class="t774__content"><div class="t-card__title"><a href="` + artelTicketPage + `">Льготный билет</a></div>
		<div class="t-card__descr"><strong>20 BYN</strong></div></div>`
	loc := time.FixedZone("Minsk", 3*60*60)
	now := time.Date(2026, 12, 7, 18, 0, 0, 0, loc)
	source := NewArtel("VEKARTA", "Минск", "", scheduleDetailFixture{"https://vekarta.org/": page}, loc)
	result, err := source.collect(context.Background(), now)
	if err != nil || len(result.Events) != 4 || result.Stats.Broken != 1 || result.Coverage != nil {
		t.Fatalf("unexpected result %+v, %v", result, err)
	}
	for i, start := range []string{"202612081800", "202612121400", "202612121600", "202612121800"} {
		event := result.Events[i]
		if !strings.HasSuffix(event.ExternalID, start) || event.EndsAt == nil || event.EndsAt.Sub(event.StartsAt) != time.Hour ||
			event.SourceURL != "https://vekarta.org/#2" || event.TicketURL != "" || !event.TicketUnchecked || event.IsFree ||
			event.PriceMin == nil || *event.PriceMin != "20" || event.PriceMax == nil || *event.PriceMax != "25" {
			t.Fatalf("unexpected session %+v", event)
		}
	}
	result, err = source.collect(context.Background(), now.AddDate(1, 0, 0))
	if err != nil || len(result.Events) != 0 || !result.AllowEmpty || result.Stats.PagesTotal != 0 {
		t.Fatalf("resurrected an old schedule: %+v, %v", result, err)
	}
}
