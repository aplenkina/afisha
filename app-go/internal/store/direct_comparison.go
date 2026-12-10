package store

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

type DirectComparisonRow struct {
	State         string    `json:"state"`
	EventID       int       `json:"eventId"`
	Title         string    `json:"title"`
	StartsAt      time.Time `json:"startsAt"`
	Venue         string    `json:"venue"`
	Source        string    `json:"source"`
	PriceMissing  bool      `json:"priceMissing"`
	TicketMissing bool      `json:"ticketMissing"`
}

// CompareDirect compares local observations with the public aggregator catalogue.
// Baseline-only sessions are scoped to venues that the chosen source observed in the interval.
func (s *Store) CompareDirect(ctx context.Context, slug string, from, until time.Time) ([]DirectComparisonRow, error) {
	var sourceID, cityID int
	if err := s.pool.QueryRow(ctx, `
		SELECT id, city_id FROM source WHERE slug = $1 AND config @> '{"direct_schedule":true}'`, slug).
		Scan(&sourceID, &cityID); err != nil {
		return nil, fmt.Errorf("прямой источник %q: %w", slug, err)
	}

	rows, err := s.pool.Query(ctx, `
		WITH sessions AS (
			SELECT e.id, e.title, afisha_normalized_title(e.title) AS title_key, se.starts_at,
				NULLIF(afisha_normalized_title(e.import_observation->>'displayedTitle'), '') AS source_title_key,
				e.import_observation->>'genre' AS genre,
				COALESCE(se.venue_id, e.venue_id) AS venue_id, COALESCE(v.name, '') AS venue, s.slug,
				e.external_id, e.import_observation->>'bezKassiraActivityId' AS bezkassira_activity_id,
				e.price_min IS NULL AND NOT e.is_free AS price_missing,
				NOT e.is_free AND COALESCE(NULLIF(se.ticket_url, ''), NULLIF(e.ticket_url, '')) IS NULL AS ticket_missing,
				e.source_id = $1 AS is_direct
			FROM event_session se
			JOIN event e ON e.id = se.event_id
			JOIN source s ON s.id = e.source_id
			LEFT JOIN venue v ON v.id = COALESCE(se.venue_id, e.venue_id)
			WHERE e.city_id = $2 AND se.starts_at >= $3 AND se.starts_at < $4 AND se.status <> 'cancelled'
			  AND (
				(e.source_id = $1 AND e.status IN ('draft', 'published', 'duplicate')
				 AND e.import_observation @> '{"directSchedule":true}')
				OR (s.slug IN ('bezkassira', 'ticketpro', 'citydog', 'hubl') AND e.status = 'published')
			  )
		), direct AS (
			SELECT * FROM sessions WHERE is_direct
		), baseline AS (
			SELECT * FROM sessions WHERE NOT is_direct
		), matches AS (
			SELECT d.id AS direct_id, b.id AS baseline_id, d.starts_at,
				match.kind
			FROM direct d
			JOIN baseline b ON b.starts_at = d.starts_at
			CROSS JOIN LATERAL (
				SELECT CASE
					WHEN d.title_key <> '' AND b.title_key = d.title_key THEN 'matched'
					WHEN b.slug = 'bezkassira' AND b.external_id = NULLIF(d.bezkassira_activity_id, '') THEN 'matched_ticket'
					WHEN b.slug = 'bezkassira' AND d.venue_id = b.venue_id AND (
						(d.slug IN ('estrada-theatre', 'sportpalace-minsk')
							AND d.source_title_key IN (b.title_key, b.source_title_key))
						OR (d.slug = 'estrada-theatre' AND (`+estradaGenreMatch+`))
					) THEN 'matched_source_title'
				END AS kind
			) match
			WHERE match.kind IS NOT NULL
		)
		SELECT CASE
			WHEN EXISTS (SELECT 1 FROM matches m WHERE m.direct_id = d.id AND m.starts_at = d.starts_at AND m.kind = 'matched') THEN 'matched'
			WHEN EXISTS (SELECT 1 FROM matches m WHERE m.direct_id = d.id AND m.starts_at = d.starts_at AND m.kind = 'matched_ticket') THEN 'matched_ticket'
			WHEN EXISTS (SELECT 1 FROM matches m WHERE m.direct_id = d.id AND m.starts_at = d.starts_at AND m.kind = 'matched_source_title') THEN 'matched_source_title'
			ELSE 'direct_only' END,
			d.id, d.title, d.starts_at, d.venue, d.slug, d.price_missing, d.ticket_missing
		FROM direct d
		UNION ALL
		SELECT 'aggregator_only', b.id, b.title, b.starts_at, b.venue, b.slug, b.price_missing, b.ticket_missing
		FROM baseline b
		WHERE EXISTS (SELECT 1 FROM direct d WHERE d.venue_id = b.venue_id)
		  AND NOT EXISTS (SELECT 1 FROM matches m WHERE m.baseline_id = b.id AND m.starts_at = b.starts_at)
		ORDER BY 4, 1, 2`, sourceID, cityID, from, until)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (DirectComparisonRow, error) {
		var item DirectComparisonRow
		err := row.Scan(&item.State, &item.EventID, &item.Title, &item.StartsAt, &item.Venue, &item.Source,
			&item.PriceMissing, &item.TicketMissing)
		return item, err
	})
}
