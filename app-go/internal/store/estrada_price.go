package store

import (
	"context"
	"errors"
	"time"

	"afisha/internal/collector"

	"github.com/jackc/pgx/v5"
)

// The theatre lists the genre separately. Older observations lack that field,
// so the comparison also recognizes genres verified against its repertoire.
const estradaGenreMatch = `
	COALESCE(d.source_title_key, d.title_key) IN (
		CASE WHEN afisha_normalized_title(split_part(replace(b.title, '«', '"'), '"', 1)) = ANY(
			CASE WHEN NULLIF(afisha_normalized_title(d.genre), '') IS NOT NULL
				THEN ARRAY[afisha_normalized_title(d.genre)]
				ELSE ARRAY['шоупрограмма', 'мистическиймюзикл', 'караокешоу', 'новогодняямузыкальнаясказка']
			END
		) THEN NULLIF(afisha_normalized_title(substring(b.title FROM '^[^"«]+["«](.+)["»][[:space:]]*$')), '') END,
		CASE WHEN NULLIF(afisha_normalized_title(d.genre), '') IS NOT NULL
			AND starts_with(lower(ltrim(b.title)), lower(d.genre))
			AND substring(ltrim(b.title) FROM char_length(d.genre) + 1) ~ '^[[:space:]:–—-]'
		THEN NULLIF(afisha_normalized_title(substring(ltrim(b.title) FROM char_length(d.genre) + 1)), '') END
	)
`

type importedPrice struct {
	min, max *string
	free     bool
}

func (p importedPrice) canUseFallback(previous collector.Observation) bool {
	return !p.free && (p.min == nil && p.max == nil || p.isFallback(previous))
}

func (p importedPrice) isFallback(previous collector.Observation) bool {
	return !p.free && previous.PriceSource != nil && previous.PriceSource.Slug == "bezkassira" &&
		p.min != nil && previous.PriceMin != nil && *p.min == *previous.PriceMin &&
		(p.max == nil && previous.PriceMax == nil ||
			p.max != nil && previous.PriceMax != nil && *p.max == *previous.PriceMax)
}

func estradaFallbackPrice(ctx context.Context, tx pgx.Tx, eventID, cityID, venueID int, startsAt time.Time, observation collector.Observation) (importedPrice, *collector.PriceSource, error) {
	rows, err := tx.Query(ctx, `
		SELECT b.price_min::text, b.price_max::text, b.is_free, b.id, COALESCE(b.source_url, ''),
			COALESCE(b.price_min > 0 AND COALESCE(b.price_max >= b.price_min, true), false)
		FROM event b
		JOIN source s ON s.id = b.source_id AND s.slug = 'bezkassira'
		CROSS JOIN (
			SELECT afisha_normalized_title($4) AS title_key,
				NULLIF(afisha_normalized_title($5), '') AS source_title_key, $6::text AS genre
		) d
		WHERE b.city_id = $1 AND b.status = 'published'
			AND EXISTS (
				SELECT 1 FROM event_session se WHERE se.event_id = b.id
					AND se.starts_at = $3 AND se.status <> 'cancelled'
					AND COALESCE(se.venue_id, b.venue_id) = $2
			)
			AND COALESCE(b.import_observation->>'status', 'scheduled') IN ('scheduled', 'sold_out')
			AND (b.import_observation->>'listingMissingSince') IS NULL
			AND NOT EXISTS (
				SELECT 1 FROM event_session manual WHERE manual.event_id = $8
					AND NOT manual.managed_by_import AND manual.status <> 'cancelled'
					AND (manual.starts_at <> $3 OR manual.venue_id IS DISTINCT FROM $2)
			)
			AND (
				NULLIF($7, '') = b.external_id
				OR (d.title_key <> '' AND d.title_key = afisha_normalized_title(b.title))
				OR d.source_title_key IN (afisha_normalized_title(b.title), afisha_normalized_title(b.import_observation->>'displayedTitle'))
				OR (`+estradaGenreMatch+`)
			)
		LIMIT 2`, cityID, venueID, startsAt, observation.Title, observation.DisplayedTitle, observation.Genre, observation.BezKassiraActivityID, eventID)
	if err != nil {
		return importedPrice{}, nil, err
	}
	type match struct {
		price  importedPrice
		source collector.PriceSource
		valid  bool
	}
	found, err := pgx.CollectExactlyOneRow(rows, func(row pgx.CollectableRow) (match, error) {
		var result match
		result.source.Slug = "bezkassira"
		err := row.Scan(&result.price.min, &result.price.max, &result.price.free,
			&result.source.EventID, &result.source.URL, &result.valid)
		return result, err
	})
	if errors.Is(err, pgx.ErrNoRows) || errors.Is(err, pgx.ErrTooManyRows) {
		return importedPrice{}, nil, nil
	}
	if err != nil {
		return importedPrice{}, nil, err
	}
	if !found.valid || found.price.free || !sameOfficialHost(found.source.URL, "https://bezkassira.by") {
		return importedPrice{}, nil, nil
	}
	return found.price, &found.source, nil
}
