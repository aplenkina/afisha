package directvenue

import (
	"crypto/sha256"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"

	"afisha/internal/collector"
)

func announcedStatus(label string) string {
	switch strings.ToLower(strings.TrimSpace(label)) {
	case "отмена", "отменен", "отменён", "отменено", "адмена", "адменены", "адменена":
		return collector.ObservedCancelled
	case "перенос", "перенесен", "перенесён", "перенесено", "перанос", "перанесены", "перанесена":
		return collector.ObservedPostponed
	}
	return ""
}

func statusUpdate(source, id, officialURL, status, notice string, now time.Time) collector.Event {
	return collector.Event{
		ExternalID: id, SourceURL: officialURL,
		Observation: &collector.Observation{
			SourceName: source, URL: officialURL, StatusURL: officialURL, Status: status,
			Notice: notice, CheckedAt: now,
		},
	}
}

func tceTicket(raw string) *url.URL {
	ticket, err := url.Parse(raw)
	if err != nil || ticket.Scheme != "https" || ticket.Host != "tce.by" ||
		ticket.User != nil || ticket.Path != "/shows.html" || ticket.Query().Get("data") == "" {
		return nil
	}
	return ticket
}

func sessionHash(key string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(key)))
}

type sessionUpdates map[string]int

func (updates sessionUpdates) add(result *collector.Result, event collector.Event) {
	position, found := updates[event.ExternalID]
	if !found {
		updates[event.ExternalID] = len(result.Events)
		result.Events = append(result.Events, event)
		return
	}
	if position < 0 {
		return
	}
	previous := result.Events[position]
	if previous.Observation.Status == event.Observation.Status && previous.StartsAt.Equal(event.StartsAt) && previous.VenueName == event.VenueName {
		return
	}
	if previous.Observation.Status == collector.ObservedPostponed && event.Observation.HasConfirmedSession() {
		result.Events[position] = event
		return
	}
	if previous.Observation.HasConfirmedSession() && event.Observation.Status == collector.ObservedPostponed {
		return
	}
	result.Events[position] = collector.Event{}
	updates[event.ExternalID] = -1
	result.Stats.Broken++
}

func discardConflicts(result *collector.Result) {
	result.Events = slices.DeleteFunc(result.Events, func(event collector.Event) bool { return event.ExternalID == "" })
}
