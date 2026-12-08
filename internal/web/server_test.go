package web

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"bridgepath/internal/agent"
	"bridgepath/internal/app"
	"bridgepath/internal/catalog"
	"bridgepath/internal/skillgraph"
	"bridgepath/internal/store"
)

func TestParseSkills(t *testing.T) {
	got, err := parseSkills("TypeScript:4, Node.js 3\nREST API: 2;")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"TypeScript/4", "Node.js/3", "REST API/2"}
	if len(got) != len(want) {
		t.Fatalf("got %+v", got)
	}
	for i, s := range got {
		if s.Skill+"/"+string(rune('0'+s.Level)) != want[i] {
			t.Errorf("item %d = %+v, want %s", i, s, want[i])
		}
	}
	for _, bad := range []string{"TypeScript", "Go:9", "Go:x"} {
		if _, err := parseSkills(bad); err == nil {
			t.Errorf("parseSkills(%q) should fail", bad)
		}
	}
}

// TestEndToEnd drives the five core capabilities through HTTP with the LLM
// switched off, which is also the failure path judges care about.
func TestEndToEnd(t *testing.T) {
	ts := newTestServer(t)
	c := ts.Client()
	c.Jar, _ = cookiejar.New(nil)

	// Skill profile.
	res := post(t, c, ts.URL+"/profiles", url.Values{
		"name": {"Sam"}, "years": {"6"}, "minutes": {"30"},
		"skills": {"TypeScript:4, Node.js:4, MySQL:3"},
		"goal":   {"stack:go-backend"},
	})
	if !strings.HasPrefix(res.Request.URL.Path, "/profiles/") {
		t.Fatalf("landed on %s", res.Request.URL)
	}
	base := ts.URL + res.Request.URL.Path

	v := view(t, c, base)
	if len(v.Gaps.Gaps) == 0 || len(v.Plan.Steps) == 0 {
		t.Fatalf("no gaps or steps: %+v", v.Gaps)
	}

	// Gap analysis: remove a skill and add one.
	post(t, c, base+"/gaps", url.Values{"skill": {"Kubernetes"}, "action": {"remove"}})
	post(t, c, base+"/gaps", url.Values{"skill": {"graphql"}, "action": {"add"}, "level": {"2"}})
	v = view(t, c, base)
	for _, g := range v.Gaps.Gaps {
		if g.Skill == "Kubernetes" {
			t.Error("Kubernetes should be removed")
		}
	}
	if v.Changes[0].Reason != "Gap edited: add GraphQL" || len(v.Changes[0].Added) == 0 {
		t.Errorf("latest change = %+v", v.Changes[0])
	}

	// Progress: finish the first step, then the next one is different.
	first := v.Summary.Next.ID
	post(t, c, base+"/steps/"+first+"/status", url.Values{"status": {"done"}})
	v = view(t, c, base)
	if v.Summary.DoneSteps != 1 || v.Summary.Next.ID == first {
		t.Errorf("after finishing %s: %+v", first, v.Summary)
	}

	// Agent: with the LLM off, review and debate fall back but still work.
	res = post(t, c, base+"/review", nil)
	if !strings.Contains(res.Request.URL.Query().Get("msg"), "fallback") {
		t.Errorf("review message = %q", res.Request.URL.Query().Get("msg"))
	}
	post(t, c, base+"/debate", url.Values{"message": {"Why PostgreSQL before Golang?"}})
	v = view(t, c, base)
	if v.Advice == nil || v.Advice.Source != string(agent.SourceFallback) {
		t.Errorf("advice = %+v", v.Advice)
	}
	if len(v.Debates) != 1 || v.Debates[0].Reply.Reply == "" {
		t.Errorf("debates = %+v", v.Debates)
	}
	if len(v.AgentEvents) != 2 || v.AgentEvents[0].Reason == "" {
		t.Errorf("agent events = %+v", v.AgentEvents)
	}

	// The HTML page renders.
	res, err := c.Get(base)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != 200 || !strings.Contains(string(body), "Learning path") {
		t.Fatalf("page status %d", res.StatusCode)
	}
}

func newTestServer(t *testing.T) *httptest.Server {
	t.Helper()
	ctx := context.Background()
	g, err := skillgraph.Load("../../skills.json")
	if err != nil {
		t.Fatal(err)
	}
	cat, err := catalog.Default(g)
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	faults := agent.NewFaulty(nil)
	svc := app.New(g, cat, st, agent.NewGuarded(faults, time.Second, log), faults)
	srv, err := New(svc, log)
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return ts
}

func post(t *testing.T, c *http.Client, u string, form url.Values) *http.Response {
	t.Helper()
	res, err := c.PostForm(u, form)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("POST %s: status %d", u, res.StatusCode)
	}
	if e := res.Request.URL.Query().Get("err"); e != "" {
		t.Fatalf("POST %s: %s", u, e)
	}
	return res
}

func view(t *testing.T, c *http.Client, base string) app.View {
	t.Helper()
	u, _ := url.Parse(base)
	res, err := c.Get(u.Scheme + "://" + u.Host + "/api" + u.Path)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var v app.View
	if err := json.NewDecoder(res.Body).Decode(&v); err != nil {
		t.Fatal(err)
	}
	return v
}
