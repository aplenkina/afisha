<?php

declare(strict_types=1);

namespace DoctrineMigrations;

use Doctrine\DBAL\Schema\Schema;
use Doctrine\Migrations\AbstractMigration;

final class Version20261207191000 extends AbstractMigration
{
    public function getDescription(): string
    {
        return 'Регистрирует выключенную официальную афишу экскурсий VEKARTA в галерее «Артель»';
    }

    public function up(Schema $schema): void
    {
        $this->addSql(<<<'SQL'
            INSERT INTO source (city_id, name, slug, source_url, available, created_at, config)
            SELECT city.id, 'VEKARTA и галерея «Артель»', 'artel-vekarta-minsk', 'https://vekarta.org', false, now(),
                '{"direct_schedule":true}'::jsonb
            FROM city
            WHERE city.slug = 'minsk'
              AND NOT EXISTS (SELECT 1 FROM source WHERE source.slug = 'artel-vekarta-minsk')
            SQL);
    }

    public function down(Schema $schema): void
    {
        $this->addSql("UPDATE source SET available = false WHERE slug = 'artel-vekarta-minsk'");
    }
}
