<?php

declare(strict_types=1);

namespace DoctrineMigrations;

use Doctrine\DBAL\Schema\Schema;
use Doctrine\Migrations\AbstractMigration;

final class Version20261207194000 extends AbstractMigration
{
    public function getDescription(): string
    {
        return 'Регистрирует выключенную официальную афишу минских концертов Stigmata';
    }

    public function up(Schema $schema): void
    {
        $this->addSql(<<<'SQL'
            INSERT INTO source (city_id, name, slug, source_url, available, created_at, config)
            SELECT city.id, 'Stigmata — официальный тур', 'stigmata-tour-minsk', 'https://stigmata.ru', false, now(),
                '{"direct_schedule":true}'::jsonb
            FROM city
            WHERE city.slug = 'minsk'
              AND NOT EXISTS (SELECT 1 FROM source WHERE source.slug = 'stigmata-tour-minsk')
            SQL);
    }

    public function down(Schema $schema): void
    {
        $this->addSql("UPDATE source SET available = false WHERE slug = 'stigmata-tour-minsk'");
    }
}
