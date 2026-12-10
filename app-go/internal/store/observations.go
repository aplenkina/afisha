package store

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"time"

	"afisha/internal/collector"
	"afisha/internal/collector/eventtitle"

	"github.com/jackc/pgx/v5"
)

// KnownEventCards keeps cards under observation after they leave the listing.
func (s *Store) KnownEventCards(ctx context.Context, sourceID int, recent bool) ([]collector.KnownEventCard, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT COALESCE(e.import_observation->>'url', e.source_url),
			CASE WHEN COALESCE(e.import_observation->>'status', '') NOT IN ('postponed', 'review')
				THEN schedule.last_session_end END
		FROM event e
		CROSS JOIN LATERAL (
			SELECT max(COALESCE(se.ends_at, se.starts_at)) AS last_session_end,
				max(COALESCE(se.ends_at, se.starts_at)) FILTER (
					WHERE NOT $2 OR se.starts_at <= now() + interval '48 hours'
				) AS last_session_end_in_scope
			FROM event_session se WHERE se.event_id = e.id
		) schedule
		WHERE e.source_id = $1 AND e.source_url IS NOT NULL
		  AND e.status IN ('draft', 'published', 'duplicate')
		  AND (schedule.last_session_end_in_scope >= now() - interval '1 day'
			OR (NOT $2 AND e.import_observation->>'status' IN ('postponed', 'review')
				AND e.created_at >= now() - interval '1 year'))
		ORDER BY e.id`, sourceID, recent)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (collector.KnownEventCard, error) {
		var card collector.KnownEventCard
		err := row.Scan(&card.URL, &card.LastSessionEnd)
		return card, err
	})
}

func (s *Store) saveObservation(ctx context.Context, tx pgx.Tx, sourceID, cityID, categoryID int, source string, e collector.Event, title eventtitle.Title) (bool, error) {
	observation := *e.Observation
	var eventID int
	var eventStatus string
	var previousJSON []byte
	var savedPrice importedPrice
	err := tx.QueryRow(ctx, `
		SELECT id, status, import_observation, price_min::text, price_max::text, is_free
		FROM event WHERE source_id = $1 AND external_id = $2 FOR UPDATE`,
		sourceID, e.ExternalID).Scan(&eventID, &eventStatus, &previousJSON, &savedPrice.min, &savedPrice.max, &savedPrice.free)
	adopted := false
	if errors.Is(err, pgx.ErrNoRows) && e.LegacyExternalID != "" {
		eventID, eventStatus, previousJSON, err = findLegacyImport(ctx, tx, sourceID, e)
		adopted = err == nil
	}
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return false, err
	}
	if observation.DraftsOnly && eventStatus != "draft" {
		return false, nil
	}
	if observation.ParallelDraft && eventID != 0 && eventStatus != "draft" {
		return false, nil
	}
	if errors.Is(err, pgx.ErrNoRows) && e.Title == "" {
		return false, nil
	}
	var previous collector.Observation
	if len(previousJSON) > 0 {
		if err := json.Unmarshal(previousJSON, &previous); err != nil {
			return false, err
		}
		if observation.CheckedAt.Before(previous.CheckedAt) ||
			previous.ListingMissingSince != nil && observation.CheckedAt.Before(*previous.ListingMissingSince) {
			return false, nil
		}
	}
	if observation.ParallelDraft && e.Title == "" && !previous.DirectSchedule {
		return false, nil
	}
	if adopted {
		if _, err := tx.Exec(ctx, "UPDATE event SET external_id = $2 WHERE id = $1", eventID, e.ExternalID); err != nil {
			return false, err
		}
	}
	if observation.Status == collector.ObservedUnavailable {
		if len(previousJSON) == 0 {
			return false, nil
		}
		_, err := tx.Exec(ctx, `UPDATE event SET import_observation = import_observation ||
			jsonb_build_object('checkError', $2::text, 'failedCheckAt', $3::text) WHERE id = $1`,
			eventID, observation.CheckError, observation.CheckedAt.Format(time.RFC3339))
		return false, err
	}
	if e.Title == "" && observation.StatusURL != "" && len(previousJSON) > 0 {
		update := observation
		observation = previous
		observation.Status = update.Status
		observation.StatusURL = update.StatusURL
		observation.ListingMissingSince = nil
		observation.Notice = update.Notice
		observation.CheckedAt = update.CheckedAt
		observation.CheckError = ""
		observation.VerifiedForPublication = false
	}
	if e.Title != "" {
		observation.Title = title.Display
		if observation.DirectSchedule && observation.DisplayedTitle == "" {
			observation.DisplayedTitle = e.Title
		}
		if title.ReviewReason != "" {
			observation.Issues = append(append([]string(nil), observation.Issues...), title.ReviewReason)
		}
	}

	previousStart, _ := time.Parse(time.RFC3339, previous.StartsAt)
	venueChanged := previous.Venue != observation.Venue || previous.Address != observation.Address
	if observation.DirectSchedule || previous.DirectSchedule {
		observation.ScheduleChangedAt = previous.ScheduleChangedAt
		statusChanged := previous.Status != observation.Status &&
			(scheduleInterrupted(previous.Status) || scheduleInterrupted(observation.Status))
		sessionChanged := previous.HasConfirmedSession() && observation.HasConfirmedSession() &&
			(!previousStart.IsZero() && !previousStart.Equal(e.StartsAt) || previous.Venue != "" && venueChanged)
		if previous.Status != "" && (statusChanged || sessionChanged) {
			observation.ScheduleChangedAt = &observation.CheckedAt
		}
	}

	var venueID *int
	if e.VenueName != "" {
		id, err := ensureVenue(ctx, tx, cityID, e.VenueName, e.Address)
		if err != nil {
			return false, err
		}
		venueID = &id
	}
	updateTicket := observation.HasConfirmedSession() && (e.PriceMin != nil || observation.SourceName == "CityDog" && e.IsFree)
	updatePrice := updateTicket
	if source == "estrada-theatre" && observation.DirectSchedule {
		observation.PriceMin, observation.PriceMax, observation.PriceSource = e.PriceMin, e.PriceMax, nil
		updatePrice = updatePrice || observation.HasConfirmedSession() && e.IsFree || savedPrice.isFallback(previous)
		observedStart, _ := time.Parse(time.RFC3339, observation.StartsAt)
		if e.Title != "" && venueID != nil && observation.HasConfirmedSession() &&
			len(observation.Issues) == 0 &&
			observedStart.Equal(e.StartsAt) && e.StartsAt.After(observation.CheckedAt) &&
			e.PriceMin == nil && e.PriceMax == nil && !e.IsFree && savedPrice.canUseFallback(previous) {
			price, priceSource, err := estradaFallbackPrice(ctx, tx, eventID, cityID, *venueID, e.StartsAt, observation)
			if err != nil {
				return false, err
			}
			if priceSource != nil {
				observation.PriceMin, observation.PriceMax, observation.PriceSource = price.min, price.max, priceSource
				e.PriceMin, e.PriceMax = price.min, price.max
				updatePrice = true
			}
		}
	}
	encoded, err := json.Marshal(observation)
	if err != nil {
		return false, err
	}
	created := eventID == 0
	if created {
		slug := e.Slug
		if slug == "" {
			slug = "bezkassira-" + e.ExternalID
		}
		err := tx.QueryRow(ctx, `
			INSERT INTO event (title, slug, category_id, city_id, venue_id, price_min, price_max,
				is_free, image_url, source_url, ticket_url, status, source_id, external_id, created_at, updated_at, import_observation, title_review_reason)
			VALUES ($1, $2, $3, $4, $5, $6::numeric, $7::numeric, $8, $9, $10, $11,
				'draft', $12, $13, now(), now(), $14::jsonb, NULLIF($15, ''))
			RETURNING id`, title.Display, slug, categoryID, cityID, venueID,
			e.PriceMin, e.PriceMax, e.IsFree, nullable(e.ImageURL), e.SourceURL, nullable(e.TicketURL),
			sourceID, e.ExternalID, encoded, title.ReviewReason).Scan(&eventID)
		if err != nil {
			return false, err
		}
	} else {
		_, err := tx.Exec(ctx, `
			UPDATE event SET import_observation = $2::jsonb,
				source_url = CASE WHEN source_url IS NULL OR source_url = import_observation->>'url' THEN $3 ELSE source_url END,
				price_min = CASE WHEN $5 THEN $4::numeric ELSE price_min END,
				price_max = CASE WHEN $5 THEN $6::numeric ELSE price_max END,
				is_free = CASE WHEN $5 THEN $8 ELSE is_free END,
				ticket_url = CASE WHEN $10 AND NOT $9 THEN $7 ELSE ticket_url END,
				updated_at = now()
			WHERE id = $1`, eventID, encoded, observation.URL, e.PriceMin,
			updatePrice, e.PriceMax, nullable(e.TicketURL), e.IsFree, e.TicketUnchecked, updateTicket)
		if err != nil {
			return false, err
		}
	}

	if !observation.HasConfirmedSession() {
		if observation.Status == collector.ObservedCancelled || observation.Status == collector.ObservedPostponed {
			if _, err := tx.Exec(ctx, `UPDATE event_session SET status = 'cancelled'
				WHERE event_id = $1 AND managed_by_import AND status <> 'cancelled'
				  AND COALESCE(ends_at, starts_at) >= $2`, eventID, observation.CheckedAt); err != nil {
				return false, err
			}
		}
		// A later run must not continually reset a moderator's decision on the same observation.
		if previous.Status != observation.Status || previous.StartsAt != observation.StartsAt || previous.Notice != observation.Notice {
			_, err = tx.Exec(ctx, `UPDATE event SET status = 'draft' WHERE id = $1 AND status = 'published'`, eventID)
		}
		return created, err
	}

	status := "scheduled"
	if observation.Status == collector.ObservedSoldOut {
		status = "sold_out"
	}
	_, err = tx.Exec(ctx, `
		UPDATE event_session SET status = 'cancelled'
		WHERE event_id = $1 AND managed_by_import AND status <> 'cancelled'
		  AND COALESCE(ends_at, starts_at) >= $4
		  AND (starts_at <> $2 OR venue_id IS DISTINCT FROM $3)`,
		eventID, e.StartsAt, venueID, observation.CheckedAt)
	if err != nil {
		return false, err
	}

	titleChanged := previous.Title != "" && previous.Title != observation.Title
	if titleChanged {
		// Existing observations can still contain the full heading from the source.
		previousName := eventtitle.Extract(previous.Title, source).Display
		err = tx.QueryRow(ctx, `SELECT afisha_normalized_title($1) NOT IN
			(afisha_normalized_title($2), afisha_normalized_title($3))`,
			observation.Title, previous.Title, previousName).Scan(&titleChanged)
		if err != nil {
			return false, err
		}
	}
	sessionChanged := !previous.HasConfirmedSession() || !previousStart.Equal(e.StartsAt) || titleChanged
	if !created && (sessionChanged || venueChanged) {
		reopen := sessionChanged || eventStatus != "duplicate"
		_, err = tx.Exec(ctx, `UPDATE event SET
			status = CASE WHEN $3 THEN 'draft' ELSE status END,
			duplicate_of_id = CASE WHEN $3 THEN NULL ELSE duplicate_of_id END,
			venue_id = CASE WHEN NOT EXISTS (SELECT 1 FROM event_session
				WHERE event_id = $1 AND NOT managed_by_import AND status <> 'cancelled')
				THEN $2 ELSE venue_id END WHERE id = $1 AND status IN ('published', 'duplicate', 'draft')`, eventID, venueID, reopen)
		if err != nil {
			return false, err
		}
	}

	_, err = tx.Exec(ctx, `
		INSERT INTO event_session (event_id, starts_at, ends_at, venue_id, ticket_url, status, managed_by_import)
		SELECT $1, $2, $3, $4, $5, $6, true
		WHERE NOT EXISTS (SELECT 1 FROM event_session WHERE event_id = $1 AND NOT managed_by_import AND status <> 'cancelled')
		ON CONFLICT (event_id, starts_at, venue_id) DO UPDATE SET
			ends_at = EXCLUDED.ends_at,
			ticket_url = CASE WHEN $7 THEN event_session.ticket_url ELSE EXCLUDED.ticket_url END,
			status = EXCLUDED.status
		WHERE event_session.managed_by_import`,
		eventID, e.StartsAt, e.EndsAt, venueID, nullable(e.TicketURL), status, e.TicketUnchecked)
	if err != nil || title.ReviewReason != "" || observation.ParallelDraft {
		return created, err
	}
	if observation.DirectSchedule && source != "bezkassira" && (created || eventStatus == "draft") {
		handled, err := publishDirectImport(ctx, tx, sourceID, eventID, e, observation, created)
		if handled || err != nil {
			return created, err
		}
	}
	if !created {
		return created, nil
	}
	if source != "bezkassira" {
		return created, markImportedDuplicate(ctx, tx, eventID)
	}
	if !observation.VerifiedForPublication {
		return created, nil
	}
	var enabled bool
	if err := tx.QueryRow(ctx, `SELECT COALESCE(config @> '{"auto_publish":true}', false)
		FROM source WHERE id = $1 AND slug = 'bezkassira'`, sourceID).Scan(&enabled); err != nil {
		return false, err
	}
	if enabled {
		_, err = applyBezKassiraDecision(ctx, tx, eventID)
		return created, err
	}

	return created, markImportedDuplicate(ctx, tx, eventID)
}

func scheduleInterrupted(status string) bool {
	return status == collector.ObservedCancelled || status == collector.ObservedPostponed
}

func findLegacyImport(ctx context.Context, tx pgx.Tx, sourceID int, e collector.Event) (int, string, []byte, error) {
	var id int
	var status string
	var observation []byte
	err := tx.QueryRow(ctx, `SELECT id, status, import_observation FROM event
		WHERE source_id = $1 AND external_id = $2 FOR UPDATE`, sourceID, e.LegacyExternalID).
		Scan(&id, &status, &observation)
	if !errors.Is(err, pgx.ErrNoRows) {
		return id, status, observation, err
	}
	// An announcement with an afisha ID identifies a particular showing, unlike a repertory page.
	var sessionURL string
	if page, err := url.Parse(e.SourceURL); err == nil && page.Query().Get("afisha") != "" {
		sessionURL = e.SourceURL
	}
	rows, err := tx.Query(ctx, `SELECT id, status, import_observation FROM event
		WHERE source_id = $1 AND import_observation IS NOT NULL
		  AND ((NULLIF($2, '') IS NOT NULL AND import_observation->>'url' = $2)
		       OR (NULLIF($3, '') IS NOT NULL AND ticket_url = $3))
		LIMIT 2 FOR UPDATE`, sourceID, sessionURL, e.TicketURL)
	if err != nil {
		return 0, "", nil, err
	}
	type match struct {
		id          int
		status      string
		observation []byte
	}
	matched, err := pgx.CollectExactlyOneRow(rows, func(row pgx.CollectableRow) (match, error) {
		var found match
		err := row.Scan(&found.id, &found.status, &found.observation)
		return found, err
	})
	return matched.id, matched.status, matched.observation, err
}

func (s *Store) FlagMissingSessions(ctx context.Context, sourceID int, coverage collector.ScheduleCoverage, seen []string) (int, error) {
	return s.flagMissingSessions(ctx, sourceID, coverage, seen, false)
}

func (s *Store) FlagMissingDraftSessions(ctx context.Context, sourceID int, coverage collector.ScheduleCoverage, seen []string) (int, error) {
	return s.flagMissingSessions(ctx, sourceID, coverage, seen, true)
}

func (s *Store) flagMissingSessions(ctx context.Context, sourceID int, coverage collector.ScheduleCoverage, seen []string, draftsOnly bool) (int, error) {
	var count int
	err := s.pool.QueryRow(ctx, `WITH missing AS (
		SELECT e.id FROM event e
		WHERE e.source_id = $1 AND e.status IN ('draft', 'published', 'duplicate')
		  AND (NOT $6 OR e.status = 'draft')
		  AND NOT (e.external_id = ANY($4::text[]))
		  AND e.import_observation->>'status' IN ('scheduled', 'sold_out')
		  AND CASE WHEN pg_input_is_valid(e.import_observation->>'checkedAt', 'timestamptz')
		      THEN (e.import_observation->>'checkedAt')::timestamptz < $5::text::timestamptz ELSE false END
		  AND EXISTS (SELECT 1 FROM event_session se WHERE se.event_id = e.id
		      AND se.managed_by_import AND se.status <> 'cancelled'
		      AND se.starts_at >= $2 AND se.starts_at < $3)
		FOR UPDATE OF e
	), flagged AS (
		UPDATE event e SET import_observation = e.import_observation || jsonb_build_object('listingMissingSince', $5::text)
		FROM missing m WHERE m.id = e.id AND NOT jsonb_exists(e.import_observation, 'listingMissingSince')
	)
	SELECT count(*) FROM missing`, sourceID, coverage.From, coverage.Until, seen,
		coverage.CheckedAt.Format(time.RFC3339Nano), draftsOnly).Scan(&count)
	return count, err
}
