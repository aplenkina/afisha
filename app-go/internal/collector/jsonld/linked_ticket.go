package jsonld

import (
	"fmt"
	"strings"

	"afisha/internal/collector"
)

// ParseLinkedTicket reads the event at an exact URL selected by an official schedule.
func ParseLinkedTicket(page []byte, ticketURL string) (collector.Event, string, error) {
	var match *ldEvent
	for _, block := range ldJSON.FindAllSubmatch(page, -1) {
		for _, node := range eventNodes(graphNodes(block[1])) {
			raw, err := decode(string(node))
			if err != nil || raw.URL != ticketURL || (raw.Type != "Event" && raw.Type != "MusicEvent") {
				continue
			}
			if match != nil {
				return collector.Event{}, "", fmt.Errorf("несколько событий по билетной ссылке")
			}
			match = &raw
		}
	}
	if match == nil || !strings.Contains(match.StartDate, "T") {
		return collector.Event{}, "", fmt.Errorf("нет события с точным временем по билетной ссылке")
	}
	event, err := toEvent(*match, nil)
	if err != nil {
		return collector.Event{}, "", err
	}
	if event.EndsAt != nil && !event.EndsAt.After(event.StartsAt) {
		event.EndsAt = nil
	}
	event.TicketURL = ticketURL
	event.CityHints = []string{strings.TrimSpace(match.Location.Address.Locality)}
	if match.Offers.Currency != "BYN" {
		event.PriceMin, event.PriceMax, event.IsFree = nil, nil, false
	}
	switch strings.TrimPrefix(match.Status, "https://schema.org/") {
	case "EventScheduled", "EventRescheduled":
		if match.Offers.Availability == "https://schema.org/SoldOut" {
			return event, collector.ObservedSoldOut, nil
		}
		return event, collector.ObservedScheduled, nil
	case "EventCancelled":
		return event, collector.ObservedCancelled, nil
	case "EventPostponed":
		return event, collector.ObservedPostponed, nil
	default:
		return collector.Event{}, "", fmt.Errorf("не подтверждён статус события по билетной ссылке")
	}
}
