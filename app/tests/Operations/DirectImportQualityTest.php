<?php

declare(strict_types=1);

namespace App\Tests\Operations;

use App\Operations\HealthChecks;
use Doctrine\DBAL\DriverManager;
use Doctrine\DBAL\Tools\DsnParser;
use PHPUnit\Framework\TestCase;

final class DirectImportQualityTest extends TestCase
{
    public function testSeparatesMissingSessionsFromSourceConfirmedChanges(): void
    {
        $url = getenv('AFISHA_OPERATIONS_TEST_DATABASE_URL');
        if (!$url) {
            self::markTestSkipped('AFISHA_OPERATIONS_TEST_DATABASE_URL is required for the PostgreSQL integration test.');
        }

        $database = DriverManager::getConnection(new DsnParser(['postgresql' => 'pdo_pgsql'])->parse($url));
        $database->beginTransaction();

        try {
            $city = (int) $database->fetchOne("SELECT id FROM city WHERE slug = 'minsk'");
            $category = (int) $database->fetchOne("SELECT id FROM category WHERE alias = 'concert'");
            $source = (int) $database->fetchOne(<<<'SQL'
                INSERT INTO source (name, slug, source_url, city_id, available, created_at, config, last_run_at, last_run_status)
                VALUES ('Прямая афиша · тест', 'integration-direct-monitor', 'https://venue.example', ?, true,
                    now(), '{"direct_schedule":true}'::jsonb, now() - interval '31 hours', 'partial')
                RETURNING id
                SQL, [$city]);

            $startsAt = (string) $database->fetchOne("SELECT now() + interval '1 day'");
            $checkedAt = (string) $database->fetchOne('SELECT now()');
            foreach ([
                'missing' => ['status' => 'scheduled', 'checkedAt' => 'invalid timestamp', 'listingMissingSince' => $checkedAt],
                'review' => ['status' => 'scheduled', 'checkedAt' => $checkedAt, 'checkError' => 'timeout'],
                'unconfirmed' => ['status' => 'review', 'checkedAt' => $checkedAt],
                'cancelled' => ['status' => 'cancelled', 'checkedAt' => $checkedAt, 'scheduleChangedAt' => $checkedAt],
                'postponed' => ['status' => 'postponed', 'checkedAt' => $checkedAt, 'scheduleChangedAt' => $checkedAt],
            ] as $key => $observation) {
                $id = (int) $database->fetchOne(<<<'SQL'
                    INSERT INTO event (title, slug, category_id, city_id, source_id, status, is_free, created_at, updated_at, import_observation)
                    VALUES (?, ?, ?, ?, ?, 'draft', false, now(), now(), CAST(? AS jsonb)) RETURNING id
                    SQL, [$key, 'integration-direct-monitor-'.$key, $category, $city, $source,
                    json_encode($observation + ['startsAt' => $startsAt], JSON_THROW_ON_ERROR)]);
                if ('scheduled' === $observation['status']) {
                    $database->executeStatement(<<<'SQL'
                        INSERT INTO event_session (event_id, starts_at, status, managed_by_import)
                        VALUES (?, CAST(? AS timestamptz), 'scheduled', true)
                        SQL, [$id, $startsAt]);
                }
            }

            $rows = new HealthChecks($database)->directImportQuality();
            self::assertNotNull($rows);
            $byID = array_column($rows, null, 'id');
            self::assertArrayHasKey($source, $byID);
            $monitor = $byID[$source];
            self::assertSame('partial', $monitor['runStatus']);
            self::assertTrue($monitor['runStale']);
            self::assertTrue($monitor['enabled']);
            self::assertSame(2, $monitor['upcoming']);
            self::assertSame(1, $monitor['stale']);
            self::assertSame(1, $monitor['missing']);
            self::assertSame(2, $monitor['review']);
            self::assertSame(2, $monitor['changed']);
            self::assertSame(1, $monitor['cancelled']);
            self::assertSame(1, $monitor['postponed']);

            $byName = array_column($rows, null, 'name');
            self::assertArrayHasKey('Музей истории города Минска', $byName);
            self::assertNull($byName['Музей истории города Минска']['runAt']);
            self::assertFalse($byName['Музей истории города Минска']['enabled']);
            self::assertArrayNotHasKey('BezKassira', $byName);
        } finally {
            $database->rollBack();
        }
    }
}
