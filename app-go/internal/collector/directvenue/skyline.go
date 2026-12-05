package directvenue

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"time"

	"afisha/internal/collector"

	"golang.org/x/net/html"
)

const skylineVenue = "Skyline cinema в ТРЦ «Galileo»"

type Skyline struct {
	listingSource
}

func NewSkyline(name, city, agent string, client sourceClient) *Skyline {
	return &Skyline{listingSource: listingSource{
		slug: "skyline", name: name, city: city, origin: "https://skyline.by", path: "/afisha/", agent: agent, client: client,
	}}
}

func (s *Skyline) Collect(ctx context.Context) (collector.Result, error) {
	var result collector.Result
	body, err := s.load(ctx, &result.Stats)
	if err != nil {
		return result, err
	}
	return s.parse(body, time.Now(), result)
}

func (s *Skyline) parse(body []byte, now time.Time, result collector.Result) (collector.Result, error) {
	root, err := html.Parse(bytes.NewReader(body))
	if err != nil {
		return result, err
	}
	var payload skylinePayload
	for node := range root.Descendants() {
		if node.Type == html.ElementNode && node.Data == "script" && attribute(node, "id") == "__NUXT_DATA__" && node.FirstChild != nil {
			if err := json.Unmarshal([]byte(node.FirstChild.Data), &payload); err != nil {
				return result, fmt.Errorf("данные афиши SKYLINE: %w", err)
			}
			break
		}
	}
	films, err := payload.films()
	if err != nil {
		return result, err
	}
	filmPaths := s.filmPaths(root)
	until := now.AddDate(0, 0, 7)
	updates := sessionUpdates{}
	var lastDay time.Time
	for _, index := range films {
		film := payload.object(index)
		title := payload.text(film["name"])
		path := filmPaths[payload.text(film["slug"])]
		sessions, ok := payload.references(film["sessions"])
		if title == "" || path == "" || !ok {
			result.Stats.Broken++
			continue
		}
		for _, ref := range sessions {
			session := payload.object(ref)
			id := payload.text(session["id"])
			hall := payload.text(session["hall"])
			start, err := time.Parse(time.RFC3339, payload.text(session["fullDate"]))
			if err != nil || id == "" || len(id) > 100 || hall == "" {
				result.Stats.Broken++
				continue
			}
			if start.Before(now) {
				result.Stats.Past++
				continue
			}
			dayEnd := time.Date(start.Year(), start.Month(), start.Day()+1, 0, 0, 0, 0, start.Location())
			if dayEnd.After(lastDay) {
				lastDay = dayEnd
			}
			if !start.Before(until) {
				continue
			}
			event := collector.Event{
				ExternalID: id, Slug: s.slug + "-" + id, Title: title, SourceURL: s.origin + path,
				CategoryAlias: "cinema", VenueName: skylineVenue, Address: "ул. Бобруйская, 6", StartsAt: start,
			}
			updates.add(&result, s.observed(event, skylineVenue+", "+hall, now))
		}
	}
	discardConflicts(&result)
	if lastDay.After(now) && result.Stats.Broken == 0 {
		if lastDay.Before(until) {
			until = lastDay
		}
		result.Coverage = &collector.ScheduleCoverage{CheckedAt: now, From: now, Until: until}
	}
	result.AllowEmpty = len(result.Events) == 0 && result.Stats.Broken == 0
	return result, nil
}

func (s *Skyline) filmPaths(root *html.Node) map[string]string {
	paths := map[string]string{}
	for node := range root.Descendants() {
		if node.Type != html.ElementNode || node.Data != "a" {
			continue
		}
		path := sourcePath(s.origin, attribute(node, "href"))
		u, err := url.Parse(path)
		if err != nil || u.RawQuery != "" || !strings.HasSuffix(u.Path, "/") {
			continue
		}
		tail, isFilm := strings.CutPrefix(u.Path, s.path)
		slug := strings.TrimSuffix(tail, "/")
		if isFilm && slug != "" && !strings.Contains(slug, "/") {
			paths[slug] = path
		}
	}
	return paths
}

// skylinePayload reads only the server-rendered film schedule and its references.
type skylinePayload []json.RawMessage

func (p skylinePayload) films() ([]int, error) {
	root := p.object(0)
	pinia := p.object(root["pinia"])
	main := p.object(pinia["mainStore"])
	films, ok := p.references(main["films"])
	if !ok {
		return nil, fmt.Errorf("в данных SKYLINE не найдено расписание фильмов")
	}
	return films, nil
}

func (p skylinePayload) node(index int) json.RawMessage {
	for depth := 0; index >= 0 && index < len(p) && depth < 5; depth++ {
		node := p[index]
		if !bytes.HasPrefix(node, []byte(`["`)) {
			return node
		}
		var wrapper []json.RawMessage
		var label string
		if json.Unmarshal(node, &wrapper) != nil || len(wrapper) != 2 || json.Unmarshal(wrapper[0], &label) != nil {
			return nil
		}
		switch label {
		case "Reactive", "ShallowReactive", "Ref", "ShallowRef":
			if json.Unmarshal(wrapper[1], &index) != nil {
				return nil
			}
		default:
			return nil
		}
	}
	return nil
}

func (p skylinePayload) object(index int) map[string]int {
	var value map[string]int
	if json.Unmarshal(p.node(index), &value) != nil {
		return nil
	}
	return value
}

func (p skylinePayload) text(index int) string {
	var value string
	if json.Unmarshal(p.node(index), &value) != nil {
		return ""
	}
	return strings.TrimSpace(value)
}

func (p skylinePayload) references(index int) ([]int, bool) {
	node := p.node(index)
	var value []int
	if !bytes.HasPrefix(node, []byte{'['}) || json.Unmarshal(node, &value) != nil {
		return nil, false
	}
	return value, true
}
