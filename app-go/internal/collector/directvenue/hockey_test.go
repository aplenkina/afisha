package directvenue

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"afisha/internal/collector"
)

func hockeyCard(id, date, place, home, away, ticket string) string {
	return fmt.Sprintf(`<td><div class="drop_body event">
	<span class="place">%s</span><time>%s</time>
	<table class="vs"><tr><td class="club_name"><span>%s</span></td>
	<td><a class="score_a" href="/matches/%s/">0:0</a></td><td class="club_name"><span>%s</span></td></tr></table>
	<a href="%s">Билеты</a></div></td>`, place, date, home, id, away, ticket)
}

func TestHockeyCalendarOnlyMinskHomeGames(t *testing.T) {
	loc := time.FixedZone("Minsk", 3*60*60)
	now := time.Date(2026, 12, 24, 0, 0, 0, 0, loc)
	source := NewHockeyCalendar("ХК Динамо-Минск", "Минск", "", nil, loc)
	official := hockeyCard("42", "28 декабря, 2026 19:20", "Минск-Арена", "Динамо-Минск", "Адмирал", "/tickets/?match=42")
	withoutTicket := hockeyCard("43", "30 декабря, 2026 19:20", "Минск-Арена", "Динамо-Минск", "Локомотив", "/tickets/?match=99")
	away := hockeyCard("44", "29 декабря, 2026 17:00", "Арена-2000", "Локомотив", "Динамо-Минск", "/tickets/?match=44")
	page := `<div class="dates_nav"><span>Декабрь 2026</span></div>
		<div id="tab_cal"><table class="matches_tab"><tr>` + official + withoutTicket + away + `</tr></table></div>`
	result, err := source.parse([]byte(page), now, collector.Result{})
	if err != nil || len(result.Events) != 2 || result.Stats.Broken != 0 || result.Coverage == nil ||
		result.Coverage.Until.Format("2006-01-02") != "2027-01-01" {
		t.Fatalf("unexpected calendar: %+v, %v", result, err)
	}
	first, second := result.Events[0], result.Events[1]
	if first.ExternalID != "42" || first.TicketURL != "https://hcdinamo.by/tickets/?match=42" ||
		first.StartsAt.Format(time.RFC3339) != "2026-12-28T19:20:00+03:00" || first.CategoryAlias != "sport" ||
		first.SourceURL != "https://hcdinamo.by/matches/42/" || first.Observation.VerifiedForPublication || second.TicketURL != "" {
		t.Fatalf("unexpected matches: %+v, %+v", first, second)
	}
	moved := strings.Replace(page, "28 декабря, 2026 19:20", "29 декабря, 2026 19:00", 1)
	result, err = source.parse([]byte(moved), now, collector.Result{})
	if err != nil || len(result.Events) != 2 || result.Events[0].ExternalID != first.ExternalID ||
		!result.Events[0].StartsAt.After(first.StartsAt) {
		t.Fatalf("match ID was not preserved on reschedule: %+v, %v", result, err)
	}
}
