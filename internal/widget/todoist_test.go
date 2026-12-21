package widget

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"
)

func TestTodoistOverdueRecurring(t *testing.T) {
	t.Setenv("TODOIST_PROJECT_ID", "sample")
	const repeat = `{"id":"a","project_id":"sample","content":"Plant","description":"private","due":{"date":"2026-03-20","is_recurring":true,"string":"every Friday"}}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Query().Get("project_id") != "sample" {
			t.Error("unexpected request")
		}
		if r.URL.Query().Get("cursor") == "next" {
			fmt.Fprint(w, `{"results":[`, repeat, `,{"id":"b","project_id":"sample","content":"Plant","due":{"date":"2026-03-28T22:59:59Z","is_recurring":true,"string":"elke dag"}}]}`)
			return
		}
		fmt.Fprint(w, `{"next_cursor":"next","results":[`, repeat, `,
			{"id":"c","project_id":"sample","content":"once","due":{"date":"2026-03-28","is_recurring":false,"string":"every day"}},
			{"id":"d","project_id":"other","content":"hidden","due":{"date":"2026-03-28","is_recurring":true}},
			{"id":"e","project_id":"sample","checked":true,"due":{"date":"2026-03-28","is_recurring":true}},
			{"id":"f","project_id":"sample","is_deleted":true,"due":{"date":"2026-03-28","is_recurring":true}},
			{"id":"g","project_id":"sample","content":"Today","due":{"date":"2026-03-28T23:00:00Z","is_recurring":true,"string":"every day"}},
			{"id":"h","project_id":"sample","content":"Last","due":{"date":"2026-04-04T21:59:59Z"}},
			{"id":"i","project_id":"sample","content":"Outside","due":{"date":"2026-04-04T22:00:00Z","is_recurring":true}}]}`)
	}))
	defer srv.Close()
	old := todoistEndpoint
	todoistEndpoint = srv.URL
	defer func() { todoistEndpoint = old }()
	src := SourceInput{Type: "todoist", Secret: []byte(`{"token":"fixture"}`)}
	now := time.Date(2026, 3, 29, 12, 0, 0, 0, time.UTC)
	got, err := todoistItems(t.Context(), src, now, 7)
	want := []string{"Plant · te laat · every Friday", "Plant · te laat · elke dag", "Today · vandaag", "Last · za 4 apr"}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q, %v; want %q", got, err, want)
	}
}

func TestTodoistWindow(t *testing.T) {
	t.Setenv("TODOIST_PROJECT_ID", "sample")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Query().Get("project_id") != "sample" || r.Header.Get("Authorization") != "Bearer fixture" {
			t.Error("unexpected request")
		}
		switch r.URL.Query().Get("cursor") {
		case "":
			fmt.Fprint(w, `{"results":[{"project_id":"sample","content":"later","due":{"date":"2026-03-30"}},{"project_id":"other","content":"hidden","due":{"date":"2026-03-29"}},{"project_id":"sample","content":"old","due":{"date":"2026-03-28"}},{"project_id":"sample","content":"done","checked":true,"due":{"date":"2026-03-29"}},{"project_id":"sample","content":"undated"}],"next_cursor":"a+b"}`)
		case "a+b":
			fmt.Fprint(w, `{"results":[{"project_id":"sample","content":"local","due":{"date":"2026-03-28T23:30:00Z"}},{"project_id":"sample","content":"outside","due":{"date":"2026-03-30T22:00:00Z"}}],"next_cursor":null}`)
		default:
			t.Error("wrong cursor")
			http.Error(w, "bad", 400)
		}
	}))
	defer srv.Close()
	old := todoistEndpoint
	todoistEndpoint = srv.URL
	defer func() { todoistEndpoint = old }()
	now := func() time.Time { return time.Date(2026, 3, 28, 23, 10, 0, 0, time.UTC) }
	src := []SourceInput{{Type: "todoist", Secret: []byte(`{"token":"fixture"}`)}}
	for _, tc := range []struct {
		cfg  string
		want []string
	}{{`{}`, []string{"local · vandaag"}}, {`{"todoist_days":"2"}`, []string{"local · vandaag", "later · ma 30 mrt"}}} {
		p, err := newTodo([]byte(tc.cfg), src, now)
		if err != nil {
			t.Fatal(err)
		}
		d, _, err := p.Fetch(context.Background())
		if err != nil || !reflect.DeepEqual(d.(TodoData).Items, tc.want) {
			t.Fatalf("%v: %v", d, err)
		}
	}
	t.Setenv("TODOIST_PROJECT_ID", "")
	p, _ := newTodo(nil, src, now)
	if _, _, err := p.Fetch(context.Background()); err == nil {
		t.Fatal("missing project")
	}
}
