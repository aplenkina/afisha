<?php

declare(strict_types=1);

namespace DoctrineMigrations;

use Doctrine\DBAL\Schema\Schema;
use Doctrine\Migrations\AbstractMigration;

final class Version20261205183000 extends AbstractMigration
{
    public function getDescription(): string
    {
        return 'Регистрирует выключенные официальные расписания XCHO и группы «Сова» для Prime Hall';
    }

    public function up(Schema $schema): void
    {
        $this->addSql(<<<'SQL'
            INSERT INTO source (city_id, name, slug, source_url, available, created_at, config)
            SELECT city.id, pilot.name, pilot.slug, pilot.url, false, now(), '{"direct_schedule":true}'::jsonb
            FROM city
            CROSS JOIN (VALUES
                ('Официальный тур XCHO', 'xcho-tour', 'https://xchotour.com'),
                ('Группа «Сова»', 'sova-tour', 'https://t.me/gruppasova')
            ) AS pilot(name, slug, url)
            WHERE city.slug = 'minsk'
              AND NOT EXISTS (SELECT 1 FROM source WHERE source.slug = pilot.slug)
            SQL);
    }

    public function down(Schema $schema): void
    {
        $this->addSql("UPDATE source SET available = false WHERE slug IN ('xcho-tour', 'sova-tour')");
    }
}
