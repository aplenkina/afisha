<?php

declare(strict_types=1);

namespace DoctrineMigrations;

use Doctrine\DBAL\Schema\Schema;
use Doctrine\Migrations\AbstractMigration;

final class Version20261202163000 extends AbstractMigration
{
    public function getDescription(): string
    {
        return 'Добавляет выключенную официальную афишу mooon и Silver Screen в Минске';
    }

    public function up(Schema $schema): void
    {
        $this->addSql(<<<'SQL'
            INSERT INTO source (city_id, name, slug, source_url, available, created_at, config)
            SELECT city.id, 'mooon и Silver Screen, Минск', 'mooon-minsk', 'https://mooon.by', false, now(), '{}'::jsonb
            FROM city
            WHERE city.slug = 'minsk'
              AND NOT EXISTS (SELECT 1 FROM source WHERE source.slug = 'mooon-minsk')
            SQL);
    }

    public function down(Schema $schema): void
    {
        $this->addSql("UPDATE source SET available = false WHERE slug = 'mooon-minsk'");
    }
}
