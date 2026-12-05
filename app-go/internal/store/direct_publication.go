package store

import (
	"context"
	"net/url"
	"strings"
	"time"

	"afisha/internal/collector"

	"github.com/jackc/pgx/v5"
)

func publishDirectImport(ctx context.Context, tx pgx.Tx, sourceID, eventID int, event collector.Event, observation collector.Observation, created bool) (bool, error) {
	var enabled bool
	var origin string
	var now time.Time
	err := tx.QueryRow(ctx, `
		SELECT COALESCE(config @> '{"auto_publish_direct":true}', false), source_url, now()
		FROM source WHERE id = $1`, sourceID).Scan(&enabled, &origin, &now)
	if err != nil || !enabled {
		return false, err
	}
	if !hasDirectPublicationEvidence(event, observation, origin, now) {
		return true, nil
	}
	if created {
		if err := markImportedDuplicate(ctx, tx, eventID); err != nil {
			return true, err
		}
	}

	// Ticket URLs can also point to several sessions. A shared link only holds
	// the draft for review; the duplicate matcher compares the actual schedule.
	_, err = tx.Exec(ctx, `
		WITH decision AS (
			SELECT candidate.id, $2 <> '' AND EXISTS (
				SELECT 1
				FROM event other
				JOIN event_session se ON se.event_id = other.id
				WHERE other.id <> candidate.id AND other.city_id = candidate.city_id
				  AND other.source_id IS DISTINCT FROM candidate.source_id
				  AND other.status IN ('draft', 'published')
				  AND se.status <> 'cancelled' AND se.starts_at >= now()
				  AND (other.ticket_url = NULLIF($2, '') OR se.ticket_url = NULLIF($2, ''))
			) AS ticket_conflict
			FROM event candidate WHERE candidate.id = $1 AND candidate.status = 'draft'
		)
		UPDATE event SET
			status = CASE WHEN $3 AND NOT decision.ticket_conflict THEN 'published' ELSE event.status END,
			import_observation = CASE WHEN decision.ticket_conflict
				THEN jsonb_set(import_observation, '{issues}', jsonb_build_array(
					'Ссылка на покупку совпадает с другой карточкой. Проверьте название и время сеанса.'::text))
				ELSE import_observation END,
			updated_at = now()
		FROM decision WHERE event.id = decision.id AND ($3 OR decision.ticket_conflict)`, eventID, event.TicketURL, created)
	return true, err
}

func hasDirectPublicationEvidence(event collector.Event, observation collector.Observation, sourceURL string, now time.Time) bool {
	if !observation.HasConfirmedSession() || len(observation.Issues) > 0 ||
		observation.CheckError != "" || observation.ListingMissingSince != nil ||
		observation.CheckedAt.Before(now.Add(-30*time.Hour)) || observation.CheckedAt.After(now.Add(5*time.Minute)) {
		return false
	}
	confirmed, err := time.Parse(time.RFC3339, observation.StartsAt)
	if err != nil || !event.StartsAt.Equal(confirmed) || !confirmed.After(now) ||
		strings.TrimSpace(event.VenueName) == "" || strings.TrimSpace(event.Address) == "" ||
		strings.TrimSpace(observation.Venue) == "" || strings.TrimSpace(observation.Address) == "" {
		return false
	}
	return event.SourceURL == observation.URL && sameOfficialHost(event.SourceURL, sourceURL)
}

func sameOfficialHost(pageURL, sourceURL string) bool {
	page, pageErr := url.Parse(pageURL)
	source, sourceErr := url.Parse(sourceURL)
	return pageErr == nil && sourceErr == nil && page.Scheme == "https" && source.Scheme == "https" &&
		page.User == nil && source.User == nil && page.Host != "" && strings.EqualFold(page.Host, source.Host)
}
