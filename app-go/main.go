package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
	_ "time/tzdata"

	"github.com/jackc/pgx/v5/pgxpool"

	"afisha/internal/collector"
	"afisha/internal/collector/citydog"
	"afisha/internal/collector/directvenue"
	"afisha/internal/collector/jsonld"
	"afisha/internal/fetch"
	"afisha/internal/notify"
	"afisha/internal/runner"
	sched "afisha/internal/schedule"
	"afisha/internal/store"
)

// userAgentToken — имя бота для User-Agent и для поиска своих правил в robots.txt.
const userAgentToken = "AfishaRBBot"

func envOrFile(name string) string {
	if path := os.Getenv(name + "_FILE"); path != "" {
		data, err := os.ReadFile(path)
		if err != nil {
			log.Fatal(err)
		}
		return strings.TrimSpace(string(data))
	}
	return os.Getenv(name)
}

func databaseURL() string {
	u := url.URL{
		Scheme: "postgres",
		User:   url.UserPassword(envOrFile("DATABASE_USER"), envOrFile("DATABASE_PASSWORD")),
		Host:   fmt.Sprintf("%s:%s", os.Getenv("DATABASE_HOST"), os.Getenv("DATABASE_PORT")),
		Path:   os.Getenv("DATABASE_NAME"),
	}

	return u.String()
}

type bezKassiraDraftCollector struct{ *jsonld.BezKassira }

func (c bezKassiraDraftCollector) Collect(ctx context.Context) (collector.Result, error) {
	result, err := c.CollectRecent(ctx)
	for _, event := range result.Events {
		event.Observation.DraftsOnly = true
	}
	return result, err
}

func main() {
	once := flag.Bool("once", false, "один прогон сборщиков и выход")
	source := flag.String("source", "", "код источника для -once или -compare-direct")
	draftsOnly := flag.Bool("drafts-only", false, "перепроверить только существующие черновики BezKassira")
	directDrafts := flag.Bool("direct-drafts", false, "параллельный сбор прямых афиш в черновики")
	compareDirect := flag.Bool("compare-direct", false, "сверить прямые афиши с опубликованными сеансами агрегаторов")
	from := flag.String("from", "", "первый день сверки в Минске, ГГГГ-ММ-ДД")
	until := flag.String("until", "", "день окончания сверки в Минске, не включается")
	publishBez := flag.Bool("publish-bezkassira", false, "сводка по автопубликации черновиков BezKassira")
	apply := flag.Bool("apply", false, "сохранить статусы и включить автопубликацию BezKassira")
	notifyTest := flag.Bool("notify-test", false, "отправить проверочное сообщение в Telegram и выйти")
	flag.Parse()
	if (*apply && !*publishBez) || (*publishBez && (*once || *notifyTest)) {
		log.Fatal("-apply используется только с -publish-bezkassira, без -once и -notify-test")
	}
	if *draftsOnly && (!*once || *source != "bezkassira") {
		log.Fatal("-drafts-only используется только с -once -source bezkassira")
	}
	if *directDrafts && (!*once || *draftsOnly || *notifyTest) {
		log.Fatal("-direct-drafts используется с -once и без -drafts-only и -notify-test")
	}
	if *compareDirect && (*source == "" || *once || *notifyTest || *publishBez) {
		log.Fatal("-compare-direct требует -source и используется без -once, -notify-test и -publish-bezkassira")
	}
	if !*compareDirect && (*from != "" || *until != "") {
		log.Fatal("-from и -until используются только с -compare-direct")
	}
	if *source != "" && (!*once && !*compareDirect || *notifyTest) {
		log.Fatal("-source используется только с -once или -compare-direct")
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	var output io.Writer = os.Stdout
	if path := os.Getenv("COLLECTOR_LOG_PATH"); path != "" {
		journal := logFile{path: path, maxBytes: 5 * 1024 * 1024, console: os.Stderr}
		log.SetOutput(journal)
		journal.console = os.Stdout
		output = journal
		if !*once && !*notifyTest {
			go journal.maintain(ctx)
		}
	}
	logger := slog.New(slog.NewTextHandler(output, nil))

	pool, err := pgxpool.New(ctx, databaseURL())
	if err != nil {
		log.Fatal(err)
	}
	defer pool.Close()

	st := store.New(pool)
	if *compareDirect {
		if err := writeDirectComparison(ctx, os.Stdout, st, *source, *from, *until); err != nil {
			log.Fatal(err)
		}
		return
	}
	if *publishBez {
		result, err := st.PublishBezKassiraDrafts(ctx, *apply)
		if err != nil {
			log.Fatalf("проверка автопубликации: %v", err)
		}
		fmt.Printf("публикация: %d; дубли: %d; проверка: %d; конфликты источников: %d; применено: %t\n",
			result.Published, result.Duplicate, result.Review, result.Conflict, *apply)
		return
	}

	// Честный User-Agent с контактом: COLLECTOR_CONTACT=почта или адрес сайта.
	ua := userAgentToken + "/0.1"
	if c := os.Getenv("COLLECTOR_CONTACT"); c != "" {
		ua += " (" + c + ")"
	}
	client := fetch.New(ua, 2*time.Second)
	bezClient := fetch.New(ua, 750*time.Millisecond)
	museumClient := fetch.New(ua, 10*time.Second)

	telegram := notify.NewTelegram(envOrFile("TELEGRAM_BOT_TOKEN"), envOrFile("TELEGRAM_CHAT_ID"), logger)
	if *notifyTest {
		if err := telegram.Test(ctx); err != nil {
			log.Fatalf("проверка Telegram не прошла: %v", err)
		}
		fmt.Println("Проверочное сообщение отправлено")
		return
	}

	minsk, err := time.LoadLocation("Europe/Minsk")
	if err != nil {
		log.Fatal(err)
	}

	r := &runner.Runner{
		Store:  st,
		Custom: map[string]collector.Collector{}, // сюда регистрируются сборщики под конкретный сайт
		Factory: func(src store.SourceRow, cityName string) (collector.Collector, error) {
			if src.Slug == "citydog" {
				return citydog.New(src.Name, cityName, src.URL, userAgentToken, client, minsk, logger)
			}
			switch src.Slug {
			case "philharmonic":
				return directvenue.NewPhilharmonic(src.Name, cityName, userAgentToken, client, logger), nil
			case "kupala":
				return directvenue.NewKupala(src.Name, cityName, userAgentToken, client, minsk), nil
			case "musical-theatre":
				return directvenue.NewMusical(src.Name, cityName, userAgentToken, client, minsk), nil
			case "skyline":
				return directvenue.NewSkyline(src.Name, cityName, userAgentToken, client), nil
			case "rtbd":
				return directvenue.NewRTBD(src.Name, cityName, userAgentToken, client, minsk), nil
			case "new-drama-theatre":
				return jsonld.NewTheatreCalendar(src.Name, userAgentToken, client), nil
			case "hcdinamo-minsk":
				return directvenue.NewHockeyCalendar(src.Name, cityName, userAgentToken, client, minsk), nil
			case "dinamo-minsk-football":
				return directvenue.NewDinamoFootball(src.Name, cityName, userAgentToken, client, minsk), nil
			case "mooon-minsk":
				return directvenue.NewMooon(src.Name, cityName, userAgentToken, client, minsk), nil
			case "kinoactor":
				return directvenue.NewKinoActor(src.Name, cityName, userAgentToken, client, minsk), nil
			case "estrada-theatre":
				return directvenue.NewEstrada(src.Name, cityName, userAgentToken, client, minsk), nil
			case "puppet-minsk":
				return directvenue.NewPuppet(src.Name, cityName, userAgentToken, client, minsk), nil
			case "army-theatre":
				return directvenue.NewArmyTheatre(src.Name, cityName, userAgentToken, client, minsk), nil
			case "minskconcert":
				return directvenue.NewMinskConcert(src.Name, cityName, userAgentToken, client, minsk), nil
			case "xcho-tour":
				return directvenue.NewXchoTour(src.Name, cityName, userAgentToken, client, minsk), nil
			case "sova-tour":
				return directvenue.NewSovaTour(src.Name, cityName, userAgentToken, client, minsk), nil
			case "jazzclub-minsk":
				return directvenue.NewJazzClub(src.Name, cityName, userAgentToken, client, minsk), nil
			case "minsk-music-therapy":
				return directvenue.NewMusicTherapy(src.Name, cityName, userAgentToken, client, minsk), nil
			case "nikamuza-minsk":
				return directvenue.NewNikamuza(src.Name, cityName, userAgentToken, client, minsk), nil
			case "travel-minsk-city":
				return directvenue.NewTravelMinsk(src.Name, cityName, userAgentToken, client, minsk), nil
			case "stigmata-tour-minsk":
				return directvenue.NewStigmata(src.Name, cityName, userAgentToken, client, minsk), nil
			case "lida-tour-minsk":
				return directvenue.NewLida(src.Name, cityName, userAgentToken, client, minsk), nil
			case "artel-vekarta-minsk":
				return directvenue.NewArtel(src.Name, cityName, userAgentToken, client, minsk), nil
			case "vulitsa-ezha-minsk":
				return directvenue.NewVulitsaEzha(src.Name, cityName, userAgentToken, client, minsk), nil
			case "plushenko-minsk":
				return directvenue.NewPlushenko(src.Name, cityName, userAgentToken, client, minsk), nil
			case "minskmuseum":
				var config struct {
					Venue string `json:"museum_venue"`
				}
				if src.Config != "" {
					if err := json.Unmarshal([]byte(src.Config), &config); err != nil {
						return nil, fmt.Errorf("настройки афиши музея: %w", err)
					}
				}
				return directvenue.NewMinskMuseum(src.Name, cityName, userAgentToken, client, minsk, config.Venue), nil
			case "sportpalace-minsk":
				return directvenue.NewSportPalace(src.Name, cityName, userAgentToken, client, minsk), nil
			case "rdkp-minsk":
				return directvenue.NewUnionPalace(src.Name, cityName, userAgentToken, client, minsk), nil
			case "falcon-cinema":
				return directvenue.NewFalcon(src.Name, cityName, userAgentToken, client, minsk), nil
			case "yunost-minsk":
				return directvenue.NewYunost(src.Name, cityName, userAgentToken, client, minsk), nil
			case "rguor-basketball":
				return directvenue.NewRGUORBasketball(src.Name, cityName, userAgentToken, client, minsk), nil
			case "prizma-cinema":
				return directvenue.NewPrizma(src.Name, cityName, userAgentToken, client, minsk), nil
			case "bogdanovich-museum":
				return directvenue.NewBogdanovichMuseum(src.Name, cityName, userAgentToken, museumClient, minsk), nil
			}
			cfg, err := jsonld.ParseConfig([]byte(src.Config))
			if err != nil {
				return nil, err
			}
			if src.Slug == "bezkassira" {
				bez := jsonld.NewBezKassira(src.Name, src.URL, cityName, cfg, bezClient, userAgentToken, logger,
					func(ctx context.Context, recent bool) ([]collector.KnownEventCard, error) {
						if *draftsOnly {
							return st.DraftBezKassiraCards(ctx, src.ID)
						}
						return st.KnownEventCards(ctx, src.ID, recent)
					})
				if *draftsOnly {
					return bezKassiraDraftCollector{bez}, nil
				}
				return bez, nil
			}
			return jsonld.New(src.Slug, src.Name, src.URL, cityName, cfg, client, userAgentToken, logger), nil
		},
		Notifier: telegram,
		Log:      logger,
		Loc:      minsk,
	}

	if *once {
		if *directDrafts {
			if !r.RunDirectDrafts(ctx, *source) {
				log.Fatal("параллельный сбор завершился с ошибками")
			}
		} else if *source == "" {
			r.RunOnce(ctx)
		} else if !r.RunSourceOnce(ctx, *source) {
			log.Fatal("сбор источника не завершился успешно")
		}
		return
	}

	go serveHealth(pool)
	schedule(ctx, r, st, logger)
}

func writeDirectComparison(ctx context.Context, output io.Writer, st *store.Store, slug, firstDay, endDay string) error {
	minsk, err := time.LoadLocation("Europe/Minsk")
	if err != nil {
		return err
	}
	from, fromErr := time.ParseInLocation(time.DateOnly, firstDay, minsk)
	until, untilErr := time.ParseInLocation(time.DateOnly, endDay, minsk)
	if fromErr != nil || untilErr != nil || !until.After(from) {
		return fmt.Errorf("задайте -from и -until в формате ГГГГ-ММ-ДД, начало раньше окончания")
	}
	rows, err := st.CompareDirect(ctx, slug, from, until)
	if err != nil {
		return err
	}
	if rows == nil {
		rows = []store.DirectComparisonRow{}
	}
	return json.NewEncoder(output).Encode(struct {
		Source string                      `json:"source"`
		From   time.Time                   `json:"from"`
		Until  time.Time                   `json:"until"`
		Rows   []store.DirectComparisonRow `json:"rows"`
	}{slug, from, until, rows})
}

func serveHealth(pool *pgxpool.Pool) {
	http.HandleFunc("/health", func(w http.ResponseWriter, req *http.Request) {
		if err := pool.Ping(req.Context()); err != nil {
			http.Error(w, err.Error(), http.StatusServiceUnavailable)
			return
		}
		fmt.Fprint(w, "ok")
	})
	log.Fatal(http.ListenAndServe(":8080", nil))
}

// schedule запускает сборщики раз в сутки в COLLECT_AT (по Минску, по умолчанию 04:00) по настенным часам.
// Пропущенный запуск (контейнер был выключен или спал) догоняется, перезапуск после сбора ничего не запускает.
// COLLECT_ON_START=1 — ещё и сразу при старте.
func schedule(ctx context.Context, r *runner.Runner, st *store.Store, logger *slog.Logger) {
	loc, err := time.LoadLocation("Europe/Minsk")
	if err != nil {
		log.Fatal(err)
	}
	at := os.Getenv("COLLECT_AT")
	if at == "" {
		at = "04:00"
	}
	clock, err := time.Parse("15:04", at)
	if err != nil {
		log.Fatalf("COLLECT_AT должен быть в формате ЧЧ:ММ: %v", err)
	}

	s := &sched.Schedule{
		Hour: clock.Hour(), Minute: clock.Minute(), Loc: loc,
		LastRun: st.OldestEnabledRunAt,
		Run: func(ctx context.Context) {
			logger.Info("запуск по расписанию")
			r.RunOnce(ctx)
		},
	}

	if os.Getenv("COLLECT_ON_START") == "1" {
		r.RunOnce(ctx)
		s.MarkRan(time.Now())
	}

	logger.Info("планировщик запущен", "daily_at", at, "zone", loc.String())
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	const refreshInterval = 3 * time.Hour
	nextRefresh := time.Now().Truncate(refreshInterval).Add(refreshInterval)
	for {
		ran, err := s.Tick(ctx)
		if err != nil {
			logger.Error("планировщик", "err", err)
		}
		now := time.Now()
		if !now.Before(nextRefresh) {
			nextRefresh = now.Truncate(refreshInterval).Add(refreshInterval)
			if !ran {
				r.RefreshRecent(ctx)
			}
		}
		select {
		case <-ticker.C:
		case <-ctx.Done():
			return
		}
	}
}
