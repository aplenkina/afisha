<?php

declare(strict_types=1);

namespace DoctrineMigrations;

use Doctrine\DBAL\Schema\Schema;
use Doctrine\Migrations\AbstractMigration;

final class Version20261202190000 extends AbstractMigration
{
    public function getDescription(): string
    {
        return 'Добавляет выключенные официальные афиши Дворца спорта и Дворца культуры профсоюзов';
    }

    public function up(Schema $schema): void
    {
        $this->addSql(<<<'SQL'
            INSERT INTO source (city_id, name, slug, source_url, available, created_at, config)
            SELECT city.id, pilot.name, pilot.slug, pilot.url, false, now(), '{}'::jsonb
            FROM city
            CROSS JOIN (VALUES
                ('Минский Дворец спорта', 'sportpalace-minsk', 'https://sportpalace.by'),
                ('Республиканский Дворец культуры профсоюзов', 'rdkp-minsk', 'https://rdkp.by')
            ) AS pilot(name, slug, url)
            WHERE city.slug = 'minsk'
              AND NOT EXISTS (SELECT 1 FROM source WHERE source.slug = pilot.slug)
            SQL);
    }

    public function down(Schema $schema): void
    {
        $this->addSql("UPDATE source SET available = false WHERE slug IN ('sportpalace-minsk', 'rdkp-minsk')");
    }
}
