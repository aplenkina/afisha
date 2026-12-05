package directvenue

import (
	"strings"
	"testing"
	"time"

	"afisha/internal/collector"
)

const falconScheduleFixture = `<section class="b-services-item">
<table>
<tr><td rowspan="3">31 ДЕКАБРЯ</td><td>ЗАЛ №2</td><td>ЗАЛ №1</td></tr>
<tr><td>18 мест</td><td>18 мест</td></tr><tr><td>Comfort</td><td>Comfort</td></tr>
<tr><td>Вечер кино</td><td><nobr><b>19:00</b> <span>2D</span><br><b>21:00</b> <span>SUB</span><br></nobr></td><td><nobr></nobr></td></tr>
</table>
<table>
<tr><td rowspan="3">1 ЯНВАРЯ</td><td>ЗАЛ №2</td><td>ЗАЛ №1</td></tr>
<tr><td>18 мест</td><td>18 мест</td></tr><tr><td>Comfort</td><td>Comfort</td></tr>
<tr><td>Вечер кино</td><td><nobr></nobr></td><td><nobr><b>20:00</b> <span>D-BOX</span></nobr></td></tr>
</table></section>`

func TestFalconReadsSeveralTimesInOneCellAndCrossesYearBoundary(t *testing.T) {
	loc := time.FixedZone("Minsk", 3*60*60)
	now := time.Date(2026, 12, 31, 18, 30, 0, 0, loc)
	source := NewFalcon("Falcon", "Минск", "", nil, loc)
	result, err := source.parse([]byte(falconScheduleFixture), now, collector.Result{})
	if err != nil || len(result.Events) != 3 || result.Stats.Broken != 0 {
		t.Fatalf("unexpected schedule: %+v, %v", result, err)
	}
	first, second, third := result.Events[0], result.Events[1], result.Events[2]
	if first.ExternalID == second.ExternalID || first.Observation.Notice != "2D" || second.Observation.Notice != "SUB" ||
		second.Observation.Venue != falconVenue+", Зал №2" || third.Observation.Venue != falconVenue+", Зал №1" ||
		third.StartsAt.Format(time.RFC3339) != "2027-01-01T20:00:00+03:00" || third.TicketURL != "" {
		t.Fatalf("unexpected sessions: %+v / %+v / %+v", first, second, third)
	}
}

func TestFalconRejectsOldListingsAndConflictingScreenSlots(t *testing.T) {
	loc := time.FixedZone("Minsk", 3*60*60)
	now := time.Date(2026, 12, 31, 18, 30, 0, 0, loc)
	source := NewFalcon("Falcon", "Минск", "", nil, loc)
	conflict := strings.Replace(falconScheduleFixture, "</table>",
		"<tr><td>Другое кино</td><td><nobr><b>19:00</b> <span>2D</span></nobr></td><td></td></tr></table>", 1)
	result, err := source.parse([]byte(conflict), now, collector.Result{})
	if err != nil || len(result.Events) != 2 || result.Stats.Broken != 1 {
		t.Fatalf("conflicting slot was kept: %+v, %v", result, err)
	}
	result, err = source.parse([]byte(falconScheduleFixture), now.AddDate(0, 0, 3), collector.Result{})
	if err == nil || len(result.Events) != 0 {
		t.Fatalf("stale schedule was accepted: %+v, %v", result, err)
	}
}
