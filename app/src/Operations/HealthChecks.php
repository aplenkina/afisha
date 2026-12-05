<?php

declare(strict_types=1);

namespace App\Operations;

use Doctrine\DBAL\Connection;
use Doctrine\DBAL\Exception;

final readonly class HealthChecks
{
    public function __construct(private Connection $database)
    {
    }

    public function database(): bool
    {
        try {
            return 1 === (int) $this->database->fetchOne('SELECT 1');
        } catch (Exception) {
            return false;
        }
    }

    /** @return array{total: int, complete: int, stale: int, review: int}|null */
    public function bezKassiraQuality(): ?array
    {
        try {
            $counts = $this->database->fetchAssociative(<<<'SQL'
                SELECT count(*) AS total,
                    count(*) FILTER (WHERE e.import_observation->>'status' IN ('scheduled', 'sold_out')
                        AND e.import_observation->>'startsAt' IS NOT NULL
                        AND e.import_observation->>'venue' <> ''
                        AND e.import_observation->>'address' <> '') AS complete,
                    count(*) FILTER (WHERE (e.import_observation->>'checkedAt')::timestamptz
                        < now() - CASE WHEN next_session.starts_at <= now() + interval '48 hours'
                            THEN interval '4 hours' ELSE interval '30 hours' END) AS stale,
                    count(*) FILTER (WHERE jsonb_exists(e.import_observation, 'issues') OR jsonb_exists(e.import_observation, 'checkError')
                        OR e.import_observation->>'status' IN ('review', 'postponed', 'cancelled')) AS review
                FROM event e
                JOIN source s ON s.id = e.source_id AND s.slug = 'bezkassira'
                LEFT JOIN LATERAL (
                    SELECT min(starts_at) AS starts_at FROM event_session
                    WHERE event_id = e.id AND status <> 'cancelled' AND COALESCE(ends_at, starts_at) >= now()
                ) next_session ON true
                WHERE e.import_observation IS NOT NULL AND e.status IN ('draft', 'published', 'duplicate')
                  AND (next_session.starts_at IS NOT NULL OR e.import_observation->>'status' IN ('review', 'postponed'))
                SQL);

            return $counts ? array_map('intval', $counts) : null;
        } catch (Exception) {
            return null;
        }
    }

    /**
     * @return list<array{
     *     id: int, name: string, enabled: bool, runAt: ?string, runStatus: ?string, runSummary: ?string, runStale: bool,
     *     upcoming: int, stale: int, missing: int, review: int, changed: int, cancelled: int, postponed: int
     * }>|null
     */
    public function directImportQuality(): ?array
    {
        try {
            $rows = $this->database->fetchAllAssociative(<<<'SQL'
                SELECT s.id, s.name, s.available::int AS enabled, s.last_run_at, s.last_run_status, s.last_run_summary,
                    COALESCE(s.last_run_at < now() - interval '30 hours', false)::int AS run_stale,
                    counts.*
                FROM source s
                CROSS JOIN LATERAL (
                    SELECT count(*) FILTER (WHERE upcoming) AS upcoming,
                        count(*) FILTER (WHERE upcoming AND (checked_at IS NULL OR checked_at < now() - interval '30 hours')) AS stale,
                        count(*) FILTER (WHERE upcoming AND jsonb_exists(observation, 'listingMissingSince')) AS missing,
                        count(*) FILTER (WHERE (
                            upcoming AND (title_review_reason IS NOT NULL OR jsonb_exists(observation, 'issues')
                                OR jsonb_exists(observation, 'checkError'))
                        ) OR (observation->>'status' = 'review'
                            AND (upcoming OR checked_at >= now() - interval '30 hours'))) AS review,
                        count(*) FILTER (WHERE changed_at >= now() - interval '24 hours') AS changed,
                        count(*) FILTER (WHERE observation->>'status' = 'cancelled'
                            AND (announced_start >= now() OR changed_at >= now() - interval '24 hours')) AS cancelled,
                        count(*) FILTER (WHERE observation->>'status' = 'postponed'
                            AND (announced_start >= now() OR changed_at >= now() - interval '24 hours')) AS postponed
                    FROM (
                        SELECT e.title_review_reason, o.observation,
                            CASE WHEN pg_input_is_valid(o.observation->>'checkedAt', 'timestamptz')
                                THEN (o.observation->>'checkedAt')::timestamptz END AS checked_at,
                            CASE WHEN pg_input_is_valid(o.observation->>'scheduleChangedAt', 'timestamptz')
                                THEN (o.observation->>'scheduleChangedAt')::timestamptz END AS changed_at,
                            CASE WHEN pg_input_is_valid(o.observation->>'startsAt', 'timestamptz')
                                THEN (o.observation->>'startsAt')::timestamptz END AS announced_start,
                            EXISTS (
                                SELECT 1 FROM event_session se WHERE se.event_id = e.id AND se.status <> 'cancelled'
                                    AND COALESCE(se.ends_at, se.starts_at) >= now()
                            ) AS upcoming
                        FROM event e
                        CROSS JOIN LATERAL (SELECT e.import_observation AS observation) o
                        WHERE e.source_id = s.id AND e.import_observation IS NOT NULL
                            AND e.status IN ('draft', 'published', 'duplicate')
                    ) cards
                ) counts
                WHERE s.config @> '{"direct_schedule":true}'::jsonb
                ORDER BY s.available DESC, s.name, s.id
                SQL);
        } catch (Exception) {
            return null;
        }

        return array_map(static fn (array $row): array => [
            'id' => (int) $row['id'],
            'name' => (string) $row['name'],
            'enabled' => 1 === (int) $row['enabled'],
            'runAt' => $row['last_run_at'],
            'runStatus' => $row['last_run_status'],
            'runSummary' => $row['last_run_summary'],
            'runStale' => 1 === (int) $row['run_stale'],
            'upcoming' => (int) $row['upcoming'],
            'stale' => (int) $row['stale'],
            'missing' => (int) $row['missing'],
            'review' => (int) $row['review'],
            'changed' => (int) $row['changed'],
            'cancelled' => (int) $row['cancelled'],
            'postponed' => (int) $row['postponed'],
        ], $rows);
    }

    public function import(): bool
    {
        try {
            $unhealthy = $this->database->fetchOne(<<<'SQL'
                SELECT CASE WHEN count(*) = 0 OR count(*) FILTER (
                    WHERE last_run_status IS DISTINCT FROM 'ok'
                       OR last_run_at IS NULL
                       OR last_run_at < now() - interval '30 hours'
                ) > 0 THEN 1 ELSE 0 END
                FROM source
                WHERE available
                SQL);

            return 0 === (int) $unhealthy;
        } catch (Exception) {
            return false;
        }
    }
}
