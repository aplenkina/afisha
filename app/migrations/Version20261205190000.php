<?php

declare(strict_types=1);

namespace DoctrineMigrations;

use Doctrine\DBAL\Schema\Schema;
use Doctrine\Migrations\AbstractMigration;

final class Version20261205190000 extends AbstractMigration
{
    public function getDescription(): string
    {
        return 'Регистрирует выключенную официальную афишу рок-оркестра NIKAMUZA';
    }

    public function up(Schema $schema): void
    {
        $this->addSql(<<<'SQL'
            INSERT INTO source (city_id, name, slug, source_url, available, created_at, config)
            SELECT city.id, 'Рок-оркестр NIKAMUZA', 'nikamuza-minsk', 'https://nikamuza.by', false, now(),
                '{"direct_schedule":true}'::jsonb
            FROM city
            WHERE city.slug = 'minsk'
              AND NOT EXISTS (SELECT 1 FROM source WHERE source.slug = 'nikamuza-minsk')
            SQL);
    }

    public function down(Schema $schema): void
    {
        $this->addSql("UPDATE source SET available = false WHERE slug = 'nikamuza-minsk'");
    }
}
