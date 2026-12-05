package directvenue

import (
	"strings"
	"testing"
	"time"
)

const billFixture = `<div class="view view-id-bill">
<div class="rowm">
  <div class="views-field views-field-title"><a href="/ru/concert/pilot">Музыкальный вечер</a></div>
  <span class="date-display-single" content="2026-12-01T19:00:00+03:00">01.12.2026 19:00</span>
</div>
<div class="rowm">
  <div class="views-field-title"><a href="https://elsewhere.example/ru/concert/other">Чужая карточка</a></div>
  <span class="date-display-single" content="2026-12-01T19:00:00+03:00"></span>
</div>
<div class="rowm">
  <div class="views-field-title"><a href="/ru/concert/cancelled">Отменённый концерт</a></div>
  <div class="views-field-field-status">Отменен</div>
</div>
<ul class="pagination"><li class="next"><a href="/ru/bill?page=1">›</a></li></ul>
</div>`

const detailFixture = `<div class="view-id-concerto">
<div class="views-row">
  <div class="views-field-field-status-1"><span class="date-display-single" content="2026-12-01T15:00:00+03:00"></span></div>
  <div class="views-field-field-hall"><a href="/ru/bolshoy-koncertnyy-zal">Большой зал</a></div>
  <div class="views-field-field-tce-1"><a class="tce" href="https://tce.by/shows.html?data=15">tce</a></div>
</div>
<div class="views-row">
  <div class="views-field-field-status-1"><span class="date-display-single" content="2026-12-01T19:00:00+03:00"></span></div>
  <div class="views-field-field-hall"><a href="/ru/malyy-zal-imeni-gshirmy">Малый зал</a></div>
  <div class="views-field-field-tce-1"><a class="tce" href="https://tce.by/shows.html?base=hall&amp;data=19">tce</a></div>
</div>
</div>`

func TestParseBill(t *testing.T) {
	cards, broken, next, err := parseBill([]byte(billFixture))
	if err != nil || len(cards) != 2 || broken != 1 || next != "/ru/bill?page=1" {
		t.Fatalf("unexpected listing result: %#v, %d, %q, %v", cards, broken, next, err)
	}
	card := cards[0]
	if card.title != "Музыкальный вечер" || card.path != "/ru/concert/pilot" || card.start.Format(time.RFC3339) != "2026-12-01T19:00:00+03:00" {
		t.Fatalf("unexpected listing card: %#v", card)
	}
	if cards[1].status != "cancelled" || !cards[1].start.IsZero() {
		t.Fatalf("cancellation requiring detail verification was lost: %#v", cards[1])
	}
	if _, _, _, err := parseBill([]byte(`<div class="view-id-bill"></div>`)); err == nil {
		t.Fatal("empty unrecognised markup was accepted as an empty calendar")
	}
}

func TestParseDetail(t *testing.T) {
	start, err := time.Parse(time.RFC3339, "2026-12-01T19:00:00+03:00")
	if err != nil {
		t.Fatal(err)
	}
	card := listingCard{title: "Музыкальный вечер", path: "/ru/concert/pilot", start: start}
	event, ok := parseDetail([]byte(detailFixture), card, "Филармония", "Минск", start.AddDate(0, 0, -1))
	if !ok || event.TicketURL != "https://tce.by/shows.html?base=hall&data=19" || !strings.Contains(event.VenueName, "Малый") ||
		event.SourceURL != "https://www.philharmonic.by/ru/concert/pilot" || event.Observation == nil || event.Observation.VerifiedForPublication {
		t.Fatalf("unexpected detail result: %#v, %t", event, ok)
	}

	for _, detail := range []string{
		strings.Replace(detailFixture, "/ru/malyy-zal-imeni-gshirmy", "/ru/outside-hall", 1),
		strings.Replace(detailFixture, "T19:00:00", "T20:00:00", 1),
	} {
		if _, ok := parseDetail([]byte(detail), card, "Филармония", "Минск", start); ok {
			t.Fatal("accepted an unknown hall or a session that is no longer confirmed")
		}
	}
}
