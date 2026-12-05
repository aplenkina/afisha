<?php

declare(strict_types=1);

namespace App\Catalog\Domain;

use App\Shared\Domain\DomainEntity;

class EventSession extends DomainEntity
{
    private ?int $id = null;

    private bool $managedByImport = false;

    public function __construct(
        private readonly Event $event,
        private \DateTimeImmutable $startsAt,
        private ?\DateTimeImmutable $endsAt,
        private ?int $venueId,
        private ?string $ticketUrl,
        private SessionStatus $status,
    ) {
        self::assertChronology($this->startsAt, $this->endsAt);
    }

    public static function assertChronology(\DateTimeImmutable $startsAt, ?\DateTimeImmutable $endsAt): void
    {
        if (null !== $endsAt && $endsAt < $startsAt) {
            throw new InvalidEventSession('Окончание сеанса не может быть раньше начала.');
        }
    }

    public function reschedule(\DateTimeImmutable $startsAt, ?\DateTimeImmutable $endsAt): void
    {
        self::assertChronology($startsAt, $endsAt);
        if ($this->managedByImport && ($this->startsAt != $startsAt || $this->endsAt != $endsAt)) {
            $this->managedByImport = false;
        }
        $this->startsAt = $startsAt;
        $this->endsAt = $endsAt;
    }

    public function changeVenue(?int $venueId): void
    {
        if ($this->managedByImport && $this->venueId !== $venueId) {
            $this->managedByImport = false;
        }
        $this->venueId = $venueId;
    }

    public function changeTicketUrl(?string $ticketUrl): void
    {
        if ($this->managedByImport && $this->ticketUrl !== $ticketUrl) {
            $this->managedByImport = false;
        }
        $this->ticketUrl = $ticketUrl;
    }

    public function changeStatus(SessionStatus $status): void
    {
        if ($this->managedByImport && $this->status !== $status) {
            $this->managedByImport = false;
        }
        $this->status = $status;
    }

    public function schedule(): void
    {
        $this->changeStatus(SessionStatus::Scheduled);
    }

    public function cancel(): void
    {
        $this->changeStatus(SessionStatus::Cancelled);
    }

    public function markSoldOut(): void
    {
        $this->changeStatus(SessionStatus::SoldOut);
    }

    public function getId(): int
    {
        return $this->id;
    }

    public function getEvent(): Event
    {
        return $this->event;
    }

    public function getStartsAt(): \DateTimeImmutable
    {
        return $this->startsAt;
    }

    public function getEndsAt(): ?\DateTimeImmutable
    {
        return $this->endsAt;
    }

    public function getVenueId(): ?int
    {
        return $this->venueId;
    }

    public function getTicketUrl(): ?string
    {
        return $this->ticketUrl;
    }

    public function getStatus(): SessionStatus
    {
        return $this->status;
    }
}
