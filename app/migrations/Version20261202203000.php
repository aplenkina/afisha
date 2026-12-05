<?php

declare(strict_types=1);

namespace DoctrineMigrations;

use Doctrine\DBAL\Schema\Schema;
use Doctrine\Migrations\AbstractMigration;

final class Version20261202203000 extends AbstractMigration
{
    public function getDescription(): string
    {
        return 'Добавляет выключенные афиши Prizma Cinema и Литературного музея Максима Богдановича';
    }

    public function up(Schema $schema): void
    {
        $this->addSql(<<<'SQL'
            INSERT INTO source (city_id, name, slug, source_url, available, created_at, config)
            SELECT city.id, pilot.name, pilot.slug, pilot.url, false, now(), '{}'::jsonb
            FROM city
            CROSS JOIN (VALUES
                ('Prizma Cinema', 'prizma-cinema', 'https://prizmacinema.by'),
                ('Литературный музей Максима Богдановича', 'bogdanovich-museum', 'https://bagdanovich.museum.by')
            ) AS pilot(name, slug, url)
            WHERE city.slug = 'minsk'
              AND NOT EXISTS (SELECT 1 FROM source WHERE source.slug = pilot.slug)
            SQL);
    }

    public function down(Schema $schema): void
    {
        $this->addSql("UPDATE source SET available = false WHERE slug IN ('prizma-cinema', 'bogdanovich-museum')");
    }
}
