package widget

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

// BulkCountdownConfig uses one date[ time] | title per line for static events.
type BulkCountdownConfig struct {
	Source    string `json:"source"`
	Events    string `json:"events"`
	URL       string `json:"url"`
	Columns   string `json:"columns"`
	Rows      string `json:"rows"`
	Precision string `json:"precision"`
}

type BulkCountdownEvent struct {
	Title       string
	Date        string
	DaysLeft    int
	ExpiresUnix int64
	TargetUnix  int64
}

type BulkCountdownData struct {
	Columns   int
	Rows      int
	Events    []BulkCountdownEvent
	Precision string
}

type bulkCountdownProvider struct {
	cfg           BulkCountdownConfig
	sources       []SourceInput
	now           NowFunc
	columns, rows int
}

func bulkDimension(raw string) (int, error) {
	if raw == "" {
		return 2, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 || n > 12 {
		return 0, fmt.Errorf("bulk countdown: grid dimensions must be between 1 and 12")
	}
	return n, nil
}

func newBulkCountdown(raw json.RawMessage, sources []SourceInput, now NowFunc) (Provider, error) {
	var cfg BulkCountdownConfig
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &cfg); err != nil {
			return nil, err
		}
	}
	if cfg.Source != "" && cfg.Source != "static" && cfg.Source != "ical" {
		return nil, fmt.Errorf("bulk countdown: unknown source")
	}
	columns, err := bulkDimension(cfg.Columns)
	if err != nil {
		return nil, err
	}
	rows, err := bulkDimension(cfg.Rows)
	if err != nil {
		return nil, err
	}
	if now == nil {
		now = time.Now
	}
	return bulkCountdownProvider{cfg, sources, now, columns, rows}, nil
}

func decodeBulkCountdown(raw json.RawMessage) (Data, error) {
	var d BulkCountdownData
	err := json.Unmarshal(raw, &d)
	return d, err
}

func (p bulkCountdownProvider) Fetch(ctx context.Context) (Data, time.Duration, error) {
	now := p.now()
	var events []calEvent
	if p.cfg.Source == "ical" {
		sources := p.sources
		if strings.TrimSpace(p.cfg.URL) != "" {
			raw, _ := json.Marshal(map[string]string{"url": strings.TrimSpace(p.cfg.URL)})
			sources = []SourceInput{{Type: "ical", Config: raw}}
		}
		found := false
		for _, source := range sources {
			if source.Type != "ical" {
				continue
			}
			var cfg struct {
				URL string `json:"url"`
			}
			if err := json.Unmarshal(source.Config, &cfg); err != nil {
				return nil, 0, err
			}
			if cfg.URL == "" {
				continue
			}
			found = true
			// Recurring feeds are infinite: expand the next year. Non-recurring
			// events are retained regardless of how far in the future they are.
			items, err := fetchICS(ctx, cfg.URL, source.Filter, dateOf(now), now.AddDate(1, 0, 0), now.Location())
			if err != nil {
				return nil, 0, err
			}
			events = append(events, items...)
		}
		if !found {
			return nil, 0, fmt.Errorf("bulk countdown: enter an iCal URL or link an iCal data source")
		}
	} else {
		for i, line := range strings.Split(p.cfg.Events, "\n") {
			if strings.TrimSpace(line) == "" {
				continue
			}
			date, title, ok := strings.Cut(line, "|")
			date, title = strings.TrimSpace(date), strings.TrimSpace(title)
			if !ok || title == "" {
				return nil, 0, fmt.Errorf("bulk countdown: line %d must be YYYY-MM-DD [HH:MM] | Event", i+1)
			}
			layout := "2006-01-02"
			allDay := len(date) == 10
			if !allDay {
				layout += " 15:04"
			}
			target, err := time.ParseInLocation(layout, date, now.Location())
			if err != nil {
				return nil, 0, fmt.Errorf("bulk countdown: invalid date on line %d: %w", i+1, err)
			}
			events = append(events, calEvent{t: target, title: title, allDay: allDay})
		}
	}
	sort.SliceStable(events, func(i, j int) bool { return events[i].t.Before(events[j].t) })
	d := BulkCountdownData{Columns: p.columns, Rows: p.rows}
	d.Precision = "days"
	if p.cfg.Precision == "dhms" {
		d.Precision = "dhms"
	}
	ttl := min(15*time.Minute, dateOf(now).AddDate(0, 0, 1).Sub(now))
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	for _, event := range events {
		expires := event.t
		if event.allDay {
			expires = dateOf(event.t).AddDate(0, 0, 1)
		}
		if !expires.After(now) {
			continue
		}
		ttl = min(ttl, expires.Sub(now))
		target := time.Date(event.t.Year(), event.t.Month(), event.t.Day(), 0, 0, 0, 0, time.UTC)
		layout := "2006-01-02"
		if !event.allDay {
			layout += " 15:04"
		}
		d.Events = append(d.Events, BulkCountdownEvent{Title: event.title, Date: event.t.Format(layout), DaysLeft: int(target.Sub(today).Hours() / 24), ExpiresUnix: expires.Unix(), TargetUnix: event.t.Unix()})
	}
	return d, ttl, nil
}
