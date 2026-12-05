<?php

declare(strict_types=1);

namespace DoctrineMigrations;

use Doctrine\DBAL\Schema\Schema;
use Doctrine\Migrations\AbstractMigration;

final class Version20261205131000 extends AbstractMigration
{
    public function getDescription(): string
    {
        return 'Регистрирует действующие адаптеры прямых афиш в мониторинге импорта';
    }

    public function up(Schema $schema): void
    {
        $this->addSql(<<<'SQL'
            UPDATE source SET config = COALESCE(config, '{}'::jsonb) || '{"direct_schedule":true}'::jsonb
            WHERE slug IN (
                'philharmonic', 'kupala', 'musical-theatre', 'skyline', 'rtbd', 'new-drama-theatre',
                'hcdinamo-minsk', 'dinamo-minsk-football', 'mooon-minsk', 'kinoactor', 'estrada-theatre',
                'puppet-minsk', 'army-theatre', 'minskconcert', 'minskmuseum', 'sportpalace-minsk',
                'rdkp-minsk', 'falcon-cinema', 'yunost-minsk', 'rguor-basketball', 'prizma-cinema',
                'bogdanovich-museum'
            ) AND NOT COALESCE(jsonb_exists(config, 'direct_schedule'), false)
            SQL);
    }

    public function down(Schema $schema): void
    {
        $this->throwIrreversibleMigrationException('Маркер источника может быть изменён после миграции.');
    }
}
