package directvenue

import (
	"context"
	"fmt"
	"time"

	"afisha/internal/collector"

	"github.com/temoto/robotstxt"
)

type listingSource struct {
	slug, name, city, origin, path, agent string
	client                                sourceClient
}

func (s listingSource) Slug() string    { return s.slug }
func (s listingSource) Name() string    { return s.name }
func (s listingSource) BaseURL() string { return s.origin }

func (s listingSource) load(ctx context.Context, stats *collector.Stats) ([]byte, error) {
	rules, err := s.client.Robots(ctx, s.origin, s.agent)
	if err != nil {
		stats.PagesTotal++
		return nil, err
	}
	return s.loadWithRules(ctx, stats, rules)
}

func (s listingSource) loadWithRules(ctx context.Context, stats *collector.Stats, rules *robotstxt.Group) ([]byte, error) {
	stats.PagesTotal++
	if rules != nil && !rules.Test(s.path) {
		stats.PagesBlocked++
		return nil, fmt.Errorf("афиша закрыта в robots.txt: %s", s.path)
	}
	body, err := s.client.Get(ctx, s.origin+s.path)
	if err != nil {
		stats.PagesFailed++
		return nil, err
	}
	stats.PagesLoaded++
	return body, nil
}

func (s listingSource) observed(event collector.Event, hall string, checkedAt time.Time) collector.Event {
	event.CityHints = []string{s.city}
	event.Observation = &collector.Observation{
		SourceName: s.name, CheckedAt: checkedAt, URL: event.SourceURL, Title: event.Title,
		Status: collector.ObservedScheduled, StartsAt: event.StartsAt.Format(time.RFC3339),
		Venue: hall, Address: event.Address, DirectSchedule: true,
	}
	if event.EndsAt != nil {
		event.Observation.EndsAt = event.EndsAt.Format(time.RFC3339)
	}
	return event
}
