<?php

declare(strict_types=1);

namespace DoctrineMigrations;

use Doctrine\DBAL\Schema\Schema;
use Doctrine\Migrations\AbstractMigration;

final class Version20261129100500 extends AbstractMigration
{
    public function getDescription(): string
    {
        return 'Добавляет выключенные источники Музыкального театра и SKYLINE Cinema';
    }

    public function up(Schema $schema): void
    {
        $this->addSql(<<<'SQL'
            INSERT INTO source (city_id, name, slug, source_url, available, created_at, config)
            SELECT city.id, pilot.name, pilot.slug, pilot.url, false, now(), '{}'::jsonb
            FROM city
            CROSS JOIN (VALUES
                ('Белорусский государственный музыкальный театр', 'musical-theatre', 'https://musicaltheatre.by'),
                ('SKYLINE Cinema, Galileo', 'skyline', 'https://skyline.by')
            ) AS pilot(name, slug, url)
            WHERE city.slug = 'minsk'
              AND NOT EXISTS (SELECT 1 FROM source WHERE source.slug = pilot.slug)
            SQL);
    }

    public function down(Schema $schema): void
    {
        $this->addSql("UPDATE source SET available = false WHERE slug IN ('musical-theatre', 'skyline')");
    }
}
