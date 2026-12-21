package widget

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"time"
)

// TodoData is the normalized render data (open task titles).
type TodoData struct {
	Items []string `json:"items"`
}

type todoProvider struct {
	todoistDays int
	sources     []SourceInput
	scope       string // "" / "all" = all open tasks; "today_overdue" = due today or earlier
	hideNoDue   bool   // drop tasks that have no due date
	allLists    bool   // query every To Do list instead of the one linked/selected
	now         NowFunc
}

func newTodo(raw json.RawMessage, sources []SourceInput, now NowFunc) (Provider, error) {
	var cfg struct {
		Days      string `json:"todoist_days"`
		Scope     string `json:"scope"`
		HideNoDue string `json:"hide_no_due"`
		AllLists  string `json:"all_lists"`
	}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &cfg); err != nil {
			return nil, err
		}
	}
	if now == nil {
		now = time.Now
	}
	days := 1
	if cfg.Days != "" {
		n, err := strconv.Atoi(cfg.Days)
		if err != nil || n < 1 || n > 31 {
			return nil, fmt.Errorf("todoist: expected 1–31 days")
		}
		days = n
	}
	return todoProvider{todoistDays: days, sources: sources, scope: cfg.Scope, hideNoDue: cfg.HideNoDue == "yes", allLists: cfg.AllLists == "yes", now: now}, nil
}

// todoDueLabel renders a task's due date as a short Dutch status: "te laat"
// (overdue), "vandaag" (today), or a short date; "" when there is no due date.
func todoDueLabel(due, now time.Time) string {
	if due.IsZero() {
		return ""
	}
	today, dd := dateOf(now), dateOf(due)
	switch {
	case dd.Before(today):
		return "te laat"
	case dd.Equal(today):
		return "vandaag"
	default:
		return fmt.Sprintf("%s %d %s", nlWeekday[due.Weekday()], due.Day(), nlMonthShort[int(due.Month())-1])
	}
}

func decodeTodo(raw json.RawMessage) (Data, error) {
	var d TodoData
	err := json.Unmarshal(raw, &d)
	return d, err
}

func (p todoProvider) Fetch(ctx context.Context) (Data, time.Duration, error) {
	// End of today (local): a task is "today or overdue" if it's due at/before this.
	now := p.now()
	endOfToday := time.Date(now.Year(), now.Month(), now.Day(), 23, 59, 59, 0, now.Location())

	var items []string
	var firstErr error
	ok := 0
	for _, s := range p.sources {
		if s.Type == "todoist" {
			titles, err := todoistItems(ctx, s, now, p.todoistDays)
			if err != nil {
				return nil, 0, err
			}
			items = append(items, titles...)
			ok++
			continue
		}
		if s.Type != "ms_todo" {
			continue
		}
		var sec struct {
			AccessToken string `json:"access_token"`
		}
		_ = json.Unmarshal(s.Secret, &sec)
		if sec.AccessToken == "" {
			continue
		}
		// The list is chosen per widget↔source link (resource): a specific list,
		// "" (default list), or TodoAllLists.
		listID := s.Resource
		tasks, err := todoTasksFor(ctx, sec.AccessToken, listID)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		for _, t := range tasks {
			if p.hideNoDue && t.Due.IsZero() {
				continue // caller only wants dated tasks
			}
			if p.scope == "today_overdue" {
				// Only tasks with a due date at/before end of today.
				if t.Due.IsZero() || t.Due.After(endOfToday) {
					continue
				}
			}
			// Suffix a short due label ("· vandaag" / "· te laat" / "· di 22 jul").
			if label := todoDueLabel(t.Due, now); label != "" {
				items = append(items, t.Title+" · "+label)
			} else {
				items = append(items, t.Title)
			}
		}
		ok++
	}
	if ok == 0 && firstErr != nil {
		return nil, 0, firstErr
	}
	return TodoData{Items: items}, 10 * time.Minute, nil
}
