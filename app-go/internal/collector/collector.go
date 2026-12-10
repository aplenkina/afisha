package collector

import (
	"context"
	"time"
)

// Event — факты о событии, которые забирает сборщик. Тексты и фото целиком не копируем.
type Event struct {
	ExternalID       string // не длиннее 128 символов
	LegacyExternalID string // прежний ключ того же сеанса, если источник теперь даёт постоянный ID
	Slug             string
	Title            string
	SourceURL        string
	TicketURL        string
	TicketUnchecked  bool // keep an existing link if the source ticket page could not be checked
	ImageURL         string
	CategoryAlias    string
	CityHints        []string // кандидаты на название города, по порядку надёжности
	VenueName        string
	Address          string
	StartsAt         time.Time
	EndsAt           *time.Time
	PriceMin         *string
	PriceMax         *string
	IsFree           bool
	Observation      *Observation
}

// Observation records facts from a source with one stable card per session.
type Observation struct {
	SourceName             string       `json:"sourceName,omitempty"`
	OriginalURL            string       `json:"originalUrl,omitempty"`
	CheckedAt              time.Time    `json:"checkedAt"`
	URL                    string       `json:"url"`
	StatusURL              string       `json:"statusUrl,omitempty"`
	ListingMissingSince    *time.Time   `json:"listingMissingSince,omitempty"`
	ScheduleChangedAt      *time.Time   `json:"scheduleChangedAt,omitempty"`
	Status                 string       `json:"status"`
	SourceStatus           string       `json:"sourceStatus,omitempty"`
	Availability           string       `json:"availability,omitempty"`
	StartsAt               string       `json:"startsAt,omitempty"`
	EndsAt                 string       `json:"endsAt,omitempty"`
	DisplayedDate          string       `json:"displayedDate,omitempty"`
	DisplayedPrice         string       `json:"displayedPrice,omitempty"`
	Venue                  string       `json:"venue,omitempty"`
	Address                string       `json:"address,omitempty"`
	PriceMin               *string      `json:"priceMin,omitempty"`
	PriceMax               *string      `json:"priceMax,omitempty"`
	PriceSource            *PriceSource `json:"priceSource,omitempty"`
	CheckError             string       `json:"checkError,omitempty"`
	Notice                 string       `json:"notice,omitempty"`
	Issues                 []string     `json:"issues,omitempty"`
	Title                  string       `json:"title,omitempty"`
	DisplayedTitle         string       `json:"displayedTitle,omitempty"`
	Genre                  string       `json:"genre,omitempty"`
	DisplayedAddress       string       `json:"displayedAddress,omitempty"`
	BezKassiraActivityID   string       `json:"bezKassiraActivityId,omitempty"`
	DraftsOnly             bool         `json:"-"`
	ParallelDraft          bool         `json:"-"`
	DirectSchedule         bool         `json:"directSchedule,omitempty"`
	VerifiedForPublication bool         `json:"verifiedForPublication,omitempty"`
}

type PriceSource struct {
	Slug    string `json:"slug"`
	URL     string `json:"url"`
	EventID int    `json:"eventId"`
}

const (
	ObservedScheduled   = "scheduled"
	ObservedSoldOut     = "sold_out"
	ObservedCancelled   = "cancelled"
	ObservedPostponed   = "postponed"
	ObservedReview      = "review"
	ObservedUnavailable = "unavailable"
)

func (o Observation) HasConfirmedSession() bool {
	return o.Status == ObservedScheduled || o.Status == ObservedSoldOut
}

// KnownEventCard is a previously imported card with the latest known end of its schedule.
type KnownEventCard struct {
	URL            string
	LastSessionEnd *time.Time
}

// Stats — что сборщик увидел по дороге; попадает в итоговую сводку.
type Stats struct {
	PagesTotal    int // страниц в настройках
	PagesLoaded   int
	PagesBlocked  int // закрыты в robots.txt
	PagesFailed   int
	DetailsFailed int // не загрузились
	Withdrawn     int // прошедшие карточки, снятые с афиши
	Past          int // прошедшие события
	NoCategory    int // события из разделов без категории в настройках
	Broken        int // блоки разметки, которые не разобрались
}

type Result struct {
	Events     []Event
	Stats      Stats
	AllowEmpty bool              // прочитанная выборка содержит только прошедшие события
	Coverage   *ScheduleCoverage // проверенный интервал афиши [From, Until)
}

type ScheduleCoverage struct {
	CheckedAt, From, Until time.Time
}

type Collector interface {
	Slug() string
	Name() string
	BaseURL() string
	Collect(ctx context.Context) (Result, error)
}
