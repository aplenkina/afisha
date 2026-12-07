<?php

declare(strict_types=1);

namespace DoctrineMigrations;

use Doctrine\DBAL\Schema\Schema;
use Doctrine\Migrations\AbstractMigration;

final class Version20261207192000 extends AbstractMigration
{
    public function getDescription(): string
    {
        return 'Регистрирует выключенную афишу минских концертов из официального канала LIDA';
    }

    public function up(Schema $schema): void
    {
        $this->addSql(<<<'SQL'
            INSERT INTO source (city_id, name, slug, source_url, available, created_at, config)
            SELECT city.id, 'LIDA — официальный канал', 'lida-tour-minsk', 'https://t.me/s/mudotalida', false, now(),
                '{"direct_schedule":true}'::jsonb
            FROM city
            WHERE city.slug = 'minsk'
              AND NOT EXISTS (SELECT 1 FROM source WHERE source.slug = 'lida-tour-minsk')
            SQL);
    }

    public function down(Schema $schema): void
    {
        $this->addSql("UPDATE source SET available = false WHERE slug = 'lida-tour-minsk'");
    }
}
