<?php

declare(strict_types=1);

namespace DoctrineMigrations;

use Doctrine\DBAL\Schema\Schema;
use Doctrine\Migrations\AbstractMigration;

final class Version20261202200000 extends AbstractMigration
{
    public function getDescription(): string
    {
        return 'Добавляет выключенный сбор домашних матчей «Юности» и баскетбольных турниров РГУОР';
    }

    public function up(Schema $schema): void
    {
        $this->addSql(<<<'SQL'
            INSERT INTO source (city_id, name, slug, source_url, available, created_at, config)
            SELECT city.id, pilot.name, pilot.slug, pilot.url, false, now(), '{}'::jsonb
            FROM city
            CROSS JOIN (VALUES
                ('Федерация хоккея Беларуси — Юность', 'yunost-minsk', 'https://hockey.by'),
                ('Федерация баскетбола Беларуси — РГУОР', 'rguor-basketball', 'https://belarus.basketball')
            ) AS pilot(name, slug, url)
            WHERE city.slug = 'minsk'
              AND NOT EXISTS (SELECT 1 FROM source WHERE source.slug = pilot.slug)
            SQL);
    }

    public function down(Schema $schema): void
    {
        $this->addSql("UPDATE source SET available = false WHERE slug IN ('yunost-minsk', 'rguor-basketball')");
    }
}
