package jsonld

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"afisha/internal/collector"
	"afisha/internal/fetch"
)

func TestBezKassiraDiscoveryAndRecheck(t *testing.T) {
	var base string
	var requests []string
	var recentPaths = []string{"/cancelled-12/"}
	var requestMu sync.Mutex
	card := func(path, title, start, end, status string) string {
		return fmt.Sprintf(`<script type="application/ld+json">{
			"@type":"Event","url":"%s%s","name":"%s","description":"23:00 - 05:00",
			"startDate":"%s","endDate":"%s","eventStatus":"%s",
			"location":{"name":"Пространство «ЭХО»","address":{"addressLocality":"Минск","streetAddress":"Независимости, 95/5"}},
			"image":{"@type":"ImageObject","contentUrl":"%s/image.webp"},
			"offers":{"url":"%s%sbuy/","priceCurrency":"BYN","price":20.00,"availability":"https://schema.org/InStock"}
		}</script>`, base, path, title, start, end, status, base, base, path)
	}
	handler := func(w http.ResponseWriter, r *http.Request) {
		requestMu.Lock()
		requests = append(requests, r.URL.RequestURI())
		requestMu.Unlock()
		switch r.URL.Path {
		case "/robots.txt":
			fmt.Fprint(w, "User-agent: *\nDisallow: /forbidden-99/\nDisallow: /*?\n")
		case "/events/party-minsk/":
			fmt.Fprintf(w, `<a href='/night-10/?utm_source=abc&amp;another=yes'>Event</a><a href="%s/night-10/">repeat</a><a href="https://other.invalid/wrong-8/">external</a><a href="/forbidden-99/">blocked</a>`, base)
		case "/sitemap.xml":
			fmt.Fprintf(w, `<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9"><url><loc>%s/night-11/</loc></url></urlset>`, base)
		case "/night-11/":
			http.Redirect(w, r, "/renamed-11/", http.StatusFound)
		case "/night-10/", "/renamed-11/":
			fmt.Fprint(w, `<div class="breadcrumbs"><a href="/events/party-minsk/">Party</a></div><div class="price">Цена билетов: 25 ƃ</div>`)
			fmt.Fprint(w, card("/unrelated-30/", "Recommended", "2099-11-27T23:00:00+03:00", "2099-11-27T23:00:00+03:00", "EventScheduled"))
			fmt.Fprint(w, card(r.URL.Path, "Edenn", "2099-11-27T23:00:00+03:00", "2099-11-27T23:00:00+03:00", "EventScheduled"))
		case "/archived-13/":
			http.Redirect(w, r, "/events/party-minsk/", http.StatusFound)
		case "/gone-14/":
			http.NotFound(w, r)
		case "/cancelled-12/":
			fmt.Fprint(w, `<div class="notify-transfer-cancel">Мероприятие отменено</div>`)
		default:
			http.NotFound(w, r)
		}
	}
	server := httptest.NewServer(http.HandlerFunc(handler))
	defer server.Close()
	base = server.URL
	known := func(_ context.Context, recent bool) ([]collector.KnownEventCard, error) {
		var cards []collector.KnownEventCard
		if recent {
			for _, path := range recentPaths {
				cards = append(cards, collector.KnownEventCard{URL: base + path})
			}
		}
		return cards, nil
	}
	c := NewBezKassira("BezKassira", base, "Минск", Config{
		Pages: []string{"/events/party-minsk/"}, Categories: map[string]string{"events/party-minsk": "party"},
	}, fetch.New("test", 0), "test", slog.New(slog.NewTextHandler(io.Discard, nil)), known)
	result, err := c.Collect(context.Background())
	if err != nil || len(result.Events) != 2 {
		t.Fatalf("Collect returned %+v, %v", result, err)
	}
	if result.Events[1].ExternalID != "11" || result.Events[1].SourceURL != base+"/renamed-11/" {
		t.Fatalf("renamed card: %+v", result.Events[1])
	}
	event := result.Events[0]
	if event.ExternalID != "10" || event.Title != "Edenn" || event.EndsAt != nil || event.ImageURL != base+"/image.webp" || event.VenueName != "ЭХО" ||
		event.PriceMin == nil || *event.PriceMin != "25.00" || len(event.Observation.Issues) != 2 || event.Observation.PriceMin == nil || *event.Observation.PriceMin != "20.00" {
		t.Fatalf("wrong primary event: %+v, observation %+v", event, event.Observation)
	}
	requestMu.Lock()
	all := strings.Join(requests, ",")
	requestMu.Unlock()
	if strings.Count(all, "/night-10/") != 1 || strings.ContainsAny(all, "?") || strings.Contains(all, "forbidden-99") {
		t.Fatalf("unexpected requests: %s", all)
	}

	requestMu.Lock()
	requests = nil
	requestMu.Unlock()
	result, err = c.CollectRecent(context.Background())
	if err != nil || len(result.Events) != 1 || result.Events[0].Observation.Status != collector.ObservedCancelled {
		t.Fatalf("recent cancellation returned %+v, %v", result, err)
	}
	requestMu.Lock()
	got := strings.Join(requests, ",")
	requestMu.Unlock()
	if got != "/robots.txt,/cancelled-12/" {
		t.Fatalf("targeted refresh requested %s", got)
	}

	recentPaths = []string{"/archived-13/", "/gone-14/"}
	result, err = c.CollectRecent(context.Background())
	if err != nil || len(result.Events) != 2 || result.Stats.DetailsFailed != 2 || result.Stats.Broken != 0 {
		t.Fatalf("unavailable pages returned %+v, %v", result, err)
	}
	for _, event := range result.Events {
		if event.Observation.Status != collector.ObservedUnavailable || event.Title != "" {
			t.Fatalf("unavailable event was imported as an active showing: %+v", event)
		}
	}
}

func TestBezKassiraWithdrawnCardsDoNotDegradeImport(t *testing.T) {
	now := time.Now()
	past, future := now.Add(-time.Hour), now.Add(time.Hour)
	for _, tt := range []struct {
		name      string
		cardEnd   *time.Time
		presence  string
		status    int
		route     string
		recent    bool
		withdrawn bool
	}{
		{name: "expired missing", cardEnd: &past, status: 404, withdrawn: true},
		{name: "expired gone", cardEnd: &past, status: 410, withdrawn: true},
		{name: "expired redirected to catalogue", cardEnd: &past, route: "/events/kino/", withdrawn: true},
		{name: "redirected elsewhere", cardEnd: &past, route: "/maintenance/"},
		{name: "future missing", cardEnd: &future, status: 404},
		{name: "unconfirmed schedule", status: 404},
		{name: "live listing still links to card", cardEnd: &past, presence: "listing", status: 404},
		{name: "sitemap still links to card", cardEnd: &past, presence: "sitemap", status: 404},
		{name: "failed listing", cardEnd: &past, presence: "broken listing", status: 404},
		{name: "invalid sitemap", cardEnd: &past, presence: "broken sitemap", status: 404},
		{name: "recent run without catalogue", cardEnd: &past, status: 404, recent: true},
		{name: "other HTTP failure", cardEnd: &past, status: 400},
		{name: "active page with malformed data", cardEnd: &past, status: 200},
	} {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/robots.txt":
					fmt.Fprint(w, "User-agent: *")
				case "/events/":
					if tt.presence == "broken listing" {
						http.Error(w, "missing listing", http.StatusNotFound)
						return
					}
					if tt.presence == "listing" {
						fmt.Fprint(w, `<a href="/candidate-11/">Card</a>`)
					}
				case "/sitemap.xml":
					if tt.presence == "broken sitemap" {
						fmt.Fprint(w, "invalid XML")
						return
					}
					entry := "/other-22/"
					if tt.presence == "sitemap" {
						entry = "/candidate-11/"
					}
					fmt.Fprintf(w, "<urlset><url><loc>%s</loc></url></urlset>", entry)
				case "/candidate-11/":
					if tt.route != "" {
						http.Redirect(w, r, tt.route, http.StatusFound)
						return
					}
					w.WriteHeader(tt.status)
				}
			}))
			defer server.Close()
			c := NewBezKassira("BezKassira", server.URL, "Минск", Config{Pages: []string{"/events/"}},
				fetch.New("test", 0), "test", slog.New(slog.NewTextHandler(io.Discard, nil)),
				func(context.Context, bool) ([]collector.KnownEventCard, error) {
					return []collector.KnownEventCard{{URL: server.URL + "/candidate-11/", LastSessionEnd: tt.cardEnd}}, nil
				})

			result, err := c.collect(context.Background(), tt.recent)
			if err != nil {
				t.Fatal(err)
			}
			failures := result.Stats.DetailsFailed + result.Stats.Broken
			if tt.withdrawn {
				if result.Stats.Withdrawn != 1 || failures != 0 || len(result.Events) != 0 {
					t.Fatalf("withdrawn card degraded the import: %+v", result)
				}
			} else if result.Stats.Withdrawn != 0 || failures != 1 ||
				len(result.Events) != 1 || result.Events[0].Observation.Status != collector.ObservedUnavailable {
				t.Fatalf("real failure was ignored: %+v", result)
			}
		})
	}
}

func TestBezKassiraConfirmsCancellationOnHTTP404(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/robots.txt" {
			fmt.Fprint(w, "User-agent: *")
			return
		}
		w.WriteHeader(http.StatusNotFound)
		fmt.Fprint(w, `<div class="notify-transfer-cancel">Мероприятие отменено</div>`)
		status, eventPath := "https://schema.org/EventCancelled", r.URL.Path
		switch r.URL.Path {
		case "/notice-only-22/":
			status = "EventScheduled"
		case "/another-event-33/":
			eventPath = "/different-44/"
		}
		fmt.Fprintf(w, `<script type="application/ld+json">
			{"@type":"Event","url":"http://%s%s","eventStatus":"%s"}
		</script>`, r.Host, eventPath, status)
	}))
	defer server.Close()
	c := NewBezKassira("BezKassira", server.URL, "Минск", Config{},
		fetch.New("test", 0), "test", slog.New(slog.NewTextHandler(io.Discard, nil)),
		func(context.Context, bool) ([]collector.KnownEventCard, error) {
			return []collector.KnownEventCard{
				{URL: server.URL + "/cancelled-11/"},
				{URL: server.URL + "/notice-only-22/"},
				{URL: server.URL + "/another-event-33/"},
			}, nil
		})
	result, err := c.CollectRecent(context.Background())
	if err != nil || len(result.Events) != 3 || result.Stats.DetailsFailed != 2 || result.Stats.Withdrawn != 0 {
		t.Fatalf("collection returned %+v, %v", result, err)
	}
	for _, event := range result.Events {
		want := collector.ObservedUnavailable
		if event.ExternalID == "11" {
			want = collector.ObservedCancelled
		}
		if event.Observation.Status != want || event.Title != "" {
			t.Fatalf("card %s has status %q, want %q", event.ExternalID, event.Observation.Status, want)
		}
	}
}
