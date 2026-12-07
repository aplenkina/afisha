<?php

declare(strict_types=1);

namespace DoctrineMigrations;

use Doctrine\DBAL\Schema\Schema;
use Doctrine\Migrations\AbstractMigration;

final class Version20261205184500 extends AbstractMigration
{
    public function getDescription(): string
    {
        return 'Регистрирует выключенные официальные афиши джаз-клуба и Центра музыкотерапии';
    }

    public function up(Schema $schema): void
    {
        $this->addSql(<<<'SQL'
            INSERT INTO source (city_id, name, slug, source_url, available, created_at, config)
            SELECT city.id, pilot.name, pilot.slug, pilot.url, false, now(), '{"direct_schedule":true}'::jsonb
            FROM city
            CROSS JOIN (VALUES
                ('Джаз-клуб Евгения Владимирова', 'jazzclub-minsk', 'https://www.jazzclub.by'),
                ('Центр музыкотерапии', 'minsk-music-therapy', 'https://musictherapy.by')
            ) AS pilot(name, slug, url)
            WHERE city.slug = 'minsk'
              AND NOT EXISTS (SELECT 1 FROM source WHERE source.slug = pilot.slug)
            SQL);
    }

    public function down(Schema $schema): void
    {
        $this->addSql("UPDATE source SET available = false WHERE slug IN ('jazzclub-minsk', 'minsk-music-therapy')");
    }
}
