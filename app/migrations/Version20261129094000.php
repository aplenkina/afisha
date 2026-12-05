<?php

declare(strict_types=1);

namespace DoctrineMigrations;

use Doctrine\DBAL\Schema\Schema;
use Doctrine\Migrations\AbstractMigration;

final class Version20261129094000 extends AbstractMigration
{
    public function getDescription(): string
    {
        return 'Добавляет выключенные источники пилотного импорта с сайтов минских площадок';
    }

    public function up(Schema $schema): void
    {
        $this->addSql(<<<'SQL'
            INSERT INTO source (city_id, name, slug, source_url, available, created_at, config)
            SELECT city.id, pilot.name, pilot.slug, pilot.url, false, now(), '{}'::jsonb
            FROM city
            CROSS JOIN (VALUES
                ('Белорусская государственная филармония', 'philharmonic', 'https://www.philharmonic.by'),
                ('Купаловский театр', 'kupala', 'https://kupalauski.by')
            ) AS pilot(name, slug, url)
            WHERE city.slug = 'minsk'
              AND NOT EXISTS (SELECT 1 FROM source WHERE source.slug = pilot.slug)
            SQL);
    }

    public function down(Schema $schema): void
    {
        $this->addSql("UPDATE source SET available = false WHERE slug IN ('philharmonic', 'kupala')");
    }
}
