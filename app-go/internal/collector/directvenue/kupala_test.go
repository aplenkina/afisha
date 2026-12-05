package directvenue

import (
	"strings"
	"testing"
	"time"

	"golang.org/x/net/html"
)

func TestKupalaCalendarDateAndTicket(t *testing.T) {
	body := `<ul class="afisha__nav-wrapper">
<li class="afisha__nav-item activ"><a href="/afisha/?month=2026-12">Снежань</a></li>
<li class="afisha__nav-item"><a href="/afisha/?month=2027-01">Студзень</a></li>
</ul>
<div class="afisha__inner-item">
 <div class="afisha__item-title"><a href="/performances/spektakl/?afisha=123">Спектакль (16+)</a></div>
 <div class="afisha__time">19:00</div>
 <div class="afisha__scene">Галоўная сцэна</div>
 <div class="afisha__dates"><a href="https://tce.by/shows.html?base=stage&amp;data=123">31.12</a></div>
</div>`
	root, err := html.Parse(strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	loc := time.FixedZone("Minsk", 3*60*60)
	now := time.Date(2026, 12, 30, 19, 0, 0, 0, loc)
	month, next := kupalaMonths(root, now, now.AddDate(0, 0, 14))
	if month.Format("2006-01") != "2026-12" || len(next) != 1 || next[0] != "/afisha/?month=2027-01" {
		t.Fatalf("unexpected calendar months: %v, %v", month, next)
	}
	c := Kupala{name: "Купаловский театр", city: "Минск", location: loc}
	card := findClass(root, "afisha__inner-item")
	event, ok := c.parseCard(card, c.startTime(card, month), now)
	if !ok || event.StartsAt.Format(time.RFC3339) != "2026-12-31T19:00:00+03:00" ||
		event.Title != "Спектакль" || event.TicketURL != "https://tce.by/shows.html?base=stage&data=123" ||
		event.SourceURL != "https://kupalauski.by/performances/spektakl/?afisha=123" || event.Observation.VerifiedForPublication {
		t.Fatalf("unexpected theatre event: %#v, ok=%v", event, ok)
	}
	moved, ok := c.parseCard(card, event.StartsAt.Add(time.Hour), now)
	if !ok || event.ExternalID == "" || event.ExternalID != moved.ExternalID || event.LegacyExternalID == moved.LegacyExternalID {
		t.Fatalf("moving a known showing changed its permanent identifier: %+v, %+v", event, moved)
	}
	coverage := kupalaCoverage(map[time.Time]bool{month: true}, now, now.AddDate(0, 0, 14))
	if coverage == nil || !coverage.CheckedAt.Equal(now) || coverage.Until.Format("2006-01-02") != "2027-01-01" {
		t.Fatalf("unread January must remain outside the coverage window: %+v", coverage)
	}
}
