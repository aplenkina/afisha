<?php

declare(strict_types=1);

namespace DoctrineMigrations;

use Doctrine\DBAL\Schema\Schema;
use Doctrine\Migrations\AbstractMigration;

final class Version20261203190000 extends AbstractMigration
{
    public function getDescription(): string
    {
        return 'Добавляет выключенный календарь ФК «Динамо-Минск» для стадиона «Динамо-Юни»';
    }

    public function up(Schema $schema): void
    {
        $this->addSql(<<<'SQL'
            INSERT INTO source (city_id, name, slug, source_url, available, created_at, config)
            SELECT city.id, 'ФК «Динамо-Минск»', 'dinamo-minsk-football', 'https://dinamo-minsk.by', false, now(), '{}'::jsonb
            FROM city
            WHERE city.slug = 'minsk'
              AND NOT EXISTS (SELECT 1 FROM source WHERE source.slug = 'dinamo-minsk-football')
            SQL);
    }

    public function down(Schema $schema): void
    {
        $this->addSql("UPDATE source SET available = false WHERE slug = 'dinamo-minsk-football'");
    }
}
