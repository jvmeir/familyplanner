package widget

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestBulkCountdownStatic(t *testing.T) {
	loc, err := time.LoadLocation("Europe/Berlin")
	require.NoError(t, err)
	now := time.Date(2026, 3, 28, 12, 0, 0, 0, loc)
	cfg, _ := json.Marshal(BulkCountdownConfig{Columns: "3", Rows: "1", Events: "2026-03-30 | After DST\n2026-03-27 | Expired\n2026-03-28 12:00 | Just expired\n2026-03-28 | Today\n2026-03-28 12:01 | Soon\n"})
	p, err := newBulkCountdown(cfg, nil, func() time.Time { return now })
	require.NoError(t, err)
	raw, ttl, err := p.Fetch(context.Background())
	require.NoError(t, err)
	d := raw.(BulkCountdownData)
	require.Equal(t, "days", d.Precision)
	require.Equal(t, 3, d.Columns)
	require.Equal(t, 1, d.Rows)
	require.Len(t, d.Events, 3)
	require.Equal(t, "Today", d.Events[0].Title)
	require.Equal(t, 0, d.Events[0].DaysLeft)
	require.Equal(t, time.Date(2026, 3, 29, 0, 0, 0, 0, loc).Unix(), d.Events[0].ExpiresUnix)
	require.Equal(t, "Soon", d.Events[1].Title)
	require.Equal(t, 2, d.Events[2].DaysLeft)
	require.Equal(t, time.Minute, ttl)
	encoded, err := json.Marshal(d)
	require.NoError(t, err)
	decoded, err := decodeBulkCountdown(encoded)
	require.NoError(t, err)
	require.Equal(t, d, decoded)
}

func TestBulkCountdownDetailedTargets(t *testing.T) {
	loc, err := time.LoadLocation("Europe/Berlin")
	require.NoError(t, err)
	now := time.Date(2026, 3, 28, 12, 0, 0, 0, loc)
	cfg, _ := json.Marshal(BulkCountdownConfig{Precision: "dhms", Events: "2026-03-30 | Midnight\n2026-03-30 14:30 | Afternoon"})
	p, err := newBulkCountdown(cfg, nil, func() time.Time { return now })
	require.NoError(t, err)
	raw, _, err := p.Fetch(context.Background())
	require.NoError(t, err)
	d := raw.(BulkCountdownData)
	require.Equal(t, "dhms", d.Precision)
	require.Len(t, d.Events, 2)
	require.Equal(t, time.Date(2026, 3, 30, 0, 0, 0, 0, loc).Unix(), d.Events[0].TargetUnix)
	require.Equal(t, time.Date(2026, 3, 30, 14, 30, 0, 0, loc).Unix(), d.Events[1].TargetUnix)
	require.Equal(t, int64(35*3600), d.Events[0].TargetUnix-now.Unix(), "live countdown respects DST")
}

func TestBulkCountdownFeed(t *testing.T) {
	now := time.Date(2026, 10, 10, 12, 0, 0, 0, time.UTC)
	feed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("BEGIN:VCALENDAR\r\nVERSION:2.0\r\nBEGIN:VEVENT\r\nUID:old\r\nDTSTART:20261009T100000Z\r\nSUMMARY:Expired\r\nEND:VEVENT\r\nBEGIN:VEVENT\r\nUID:today\r\nDTSTART;VALUE=DATE:20261010\r\nSUMMARY:Today\r\nEND:VEVENT\r\nBEGIN:VEVENT\r\nUID:far\r\nDTSTART;VALUE=DATE:20301225\r\nSUMMARY:Far future\r\nEND:VEVENT\r\nBEGIN:VEVENT\r\nUID:repeat\r\nDTSTART:20261009T150000Z\r\nRRULE:FREQ=DAILY;COUNT=3\r\nSUMMARY:Repeated\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"))
	}))
	defer feed.Close()
	sourceConfig, _ := json.Marshal(map[string]string{"url": feed.URL})
	for _, direct := range []bool{false, true} {
		cfg := BulkCountdownConfig{Source: "ical", Events: "invalid static list must be ignored"}
		var sources []SourceInput
		if direct {
			cfg.URL = feed.URL
		} else {
			sources = []SourceInput{{Type: "ical", Config: sourceConfig}}
		}
		config, _ := json.Marshal(cfg)
		p, err := newBulkCountdown(config, sources, func() time.Time { return now })
		require.NoError(t, err)
		raw, _, err := p.Fetch(context.Background())
		require.NoError(t, err)
		d := raw.(BulkCountdownData)
		require.Len(t, d.Events, 4)
		require.Equal(t, "Today", d.Events[0].Title)
		require.Equal(t, "Repeated", d.Events[1].Title)
		require.Equal(t, "Repeated", d.Events[2].Title)
		require.Equal(t, "Far future", d.Events[3].Title)
	}
}

func TestBulkCountdownInvalidAndEmpty(t *testing.T) {
	for _, config := range []string{`{"columns":"0"}`, `{"rows":"13"}`, `{"columns":"abc"}`, `{"source":"unknown"}`} {
		_, err := newBulkCountdown(json.RawMessage(config), nil, nil)
		require.Error(t, err)
	}
	for _, config := range []string{`{"events":"bad line"}`, `{"events":"2026-02-30 | Bad date"}`, `{"source":"ical"}`} {
		p, err := newBulkCountdown(json.RawMessage(config), nil, nil)
		require.NoError(t, err)
		_, _, err = p.Fetch(context.Background())
		require.Error(t, err)
	}
	p, err := newBulkCountdown(nil, nil, func() time.Time { return time.Date(2026, 10, 10, 23, 59, 0, 0, time.UTC) })
	require.NoError(t, err)
	raw, ttl, err := p.Fetch(context.Background())
	require.NoError(t, err)
	require.Empty(t, raw.(BulkCountdownData).Events)
	require.Equal(t, 2, raw.(BulkCountdownData).Columns)
	require.Equal(t, time.Minute, ttl)
}
