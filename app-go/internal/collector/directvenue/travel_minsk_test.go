package directvenue

import (
	"testing"
	"time"

	"afisha/internal/collector"
)

func TestTravelMinskKeepsCityDeparturesAndTheirMeetingPoints(t *testing.T) {
	const page = `<main><h1>Календарь</h1>
	<h3><a href="` + travelRoutePrefix + `obzornaya_ekskursiya_minsk_stolica_respubliki_belarus.html">Обзорная экскурсия по Минску</a></h3>
	<p><b>Дата:</b> 18.12.2026</p>
	<p>Место отправления: 10:00 Минск, ул. Сторожовская 15, гостиница Беларусь</p>
	<p>Место отправления: 12:00, 15:00 г. Минск, Площадь Свободы, 2А</p>
	<b>Продолжительность:</b> 3,5 ч.<br><b>Стоимость для взрослых:</b> 65.00 руб.<br>
	<b>Стоимость для детей:</b> 55.00 руб.
	<h3><a href="/exsb/dukorskiy_maentak.html">Дукорский маёнтак</a></h3>
	<p><b>Дата:</b> 18.12.2026</p><p>Начало экскурсии: 10.00, Минск, ул. Сторожовская 15</p>
	</main>`
	loc := time.FixedZone("Minsk", 3*60*60)
	day := time.Date(2026, 12, 18, 0, 0, 0, 0, loc)
	source := NewTravelMinsk("ТРЭВЕЛ", "Минск", "", nil, loc)
	var result collector.Result
	err := source.readDay([]byte(page), day, day, "/kalendar/18-12-2026.html", &result, sessionUpdates{})
	if err != nil || len(result.Events) != 3 || result.Stats.Broken != 0 {
		t.Fatalf("unexpected result %+v, %v", result, err)
	}
	for i, startHour := range []int{10, 12, 15} {
		event := result.Events[i]
		venue := "Площадь Свободы"
		if i == 0 {
			venue = "Гостиница «Беларусь»"
		}
		if event.StartsAt.Hour() != startHour || event.VenueName != venue || event.EndsAt == nil ||
			event.EndsAt.Sub(event.StartsAt) != 210*time.Minute || event.PriceMin == nil || *event.PriceMin != "55.00" ||
			event.PriceMax == nil || *event.PriceMax != "65.00" || event.TicketURL != "" {
			t.Fatalf("unexpected session %+v", event)
		}
	}
	var mismatch collector.Result
	err = source.readDay([]byte(page), day.AddDate(0, 0, 1), day, "/kalendar/19-12-2026.html", &mismatch, sessionUpdates{})
	if err != nil || len(mismatch.Events) != 0 || mismatch.Stats.Broken != 1 {
		t.Fatalf("accepted calendar for wrong date: %+v, %v", mismatch, err)
	}
}
