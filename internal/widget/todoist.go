package widget

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
	"time"
)

var todoistEndpoint = "https://api.todoist.com/api/v1/tasks"

type todoistPage struct {
	Results []struct {
		ID      string `json:"id"`
		Project string `json:"project_id"`
		Content string `json:"content"`
		Checked bool   `json:"checked"`
		Deleted bool   `json:"is_deleted"`
		Due     *struct {
			Date      string `json:"date"`
			Recurring bool   `json:"is_recurring"`
			Rule      string `json:"string"`
		} `json:"due"`
	} `json:"results"`
	Next string `json:"next_cursor"`
}

func readTodoistPage(ctx context.Context, token string, q url.Values) (todoistPage, error) {
	var page todoistPage
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, todoistEndpoint+"?"+q.Encode(), nil)
	if err != nil {
		return page, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	client := &http.Client{Transport: httpClient.Transport, Timeout: httpClient.Timeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return page, errors.New("todoist: request failed")
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return page, fmt.Errorf("todoist: HTTP %d", res.StatusCode)
	}
	if json.NewDecoder(io.LimitReader(res.Body, 8<<20)).Decode(&page) != nil || page.Results == nil {
		return page, errors.New("todoist: invalid page")
	}
	return page, nil
}

func todoistDate(raw string, loc *time.Location) (time.Time, error) {
	for _, layout := range []string{time.DateOnly, "2006-01-02T15:04:05", time.RFC3339} {
		if d, err := time.ParseInLocation(layout, raw, loc); err == nil {
			return d.In(loc), nil
		}
	}
	return time.Time{}, errors.New("todoist: invalid due date")
}

// Pin the project at deployment time. Widget configuration can narrow the date range only.
func todoistItems(ctx context.Context, s SourceInput, now time.Time, days int) ([]string, error) {
	project := strings.TrimSpace(os.Getenv("TODOIST_PROJECT_ID"))
	var sec struct {
		Token string `json:"token"`
	}
	if project == "" || json.Unmarshal(s.Secret, &sec) != nil || strings.TrimSpace(sec.Token) == "" {
		return nil, errors.New("todoist: missing project or credential")
	}
	loc, err := time.LoadLocation("Europe/Brussels")
	if err != nil {
		return nil, err
	}
	now = now.In(loc)
	start := dateOf(now)
	end := start.AddDate(0, 0, days)
	type entry struct {
		due  time.Time
		line string
	}
	var tasks []entry
	q := url.Values{"project_id": {project}, "limit": {"100"}}
	seen := map[string]bool{}
	seenTasks := map[string]bool{}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	for {
		page, err := readTodoistPage(ctx, sec.Token, q)
		if err != nil {
			return nil, err
		}
		for _, t := range page.Results {
			if t.Project != project || t.Checked || t.Deleted || t.Due == nil {
				continue
			}
			due, err := todoistDate(t.Due.Date, loc)
			if err != nil {
				return nil, err
			}
			// Todoist owns the next occurrence. Never expand a rule into extra dates.
			overdue := due.Before(start)
			if !due.Before(end) || (overdue && !t.Due.Recurring) || seenTasks[t.ID] {
				continue
			}
			if t.ID != "" {
				seenTasks[t.ID] = true
			}
			line := t.Content + " · " + todoDueLabel(due, now)
			if overdue {
				rule := strings.Join(strings.Fields(t.Due.Rule), " ")
				if rule == "" {
					rule = "terugkerend"
				}
				line += " · " + rule
			}
			tasks = append(tasks, entry{due, line})
		}
		if page.Next == "" {
			break
		}
		if seen[page.Next] {
			return nil, errors.New("todoist: repeated cursor")
		}
		seen[page.Next] = true
		q.Set("cursor", page.Next)
	}
	sort.SliceStable(tasks, func(i, j int) bool { return tasks[i].due.Before(tasks[j].due) })
	var items []string
	for _, task := range tasks {
		items = append(items, task.line)
	}
	return items, nil
}
