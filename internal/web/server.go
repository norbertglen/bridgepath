// Package web serves Bridgepath's HTML interface and a small JSON API.
// Pages are server-rendered with html/template; forms post and redirect,
// so the UI needs no JavaScript.
package web

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"bridgepath/internal/agent"
	"bridgepath/internal/app"
	"bridgepath/internal/planner"
	"bridgepath/internal/profile"
	"bridgepath/internal/store"
)

//go:embed templates static
var assets embed.FS

// Server is the HTTP interface.
type Server struct {
	svc   *app.Service
	log   *slog.Logger
	pages map[string]*template.Template
}

// New parses the templates and returns a Server.
func New(svc *app.Service, log *slog.Logger) (*Server, error) {
	s := &Server{svc: svc, log: log, pages: make(map[string]*template.Template)}
	for _, page := range []string{"index", "profile"} {
		t, err := template.New("layout.html").Funcs(funcs).ParseFS(assets, "templates/layout.html", "templates/"+page+".html")
		if err != nil {
			return nil, fmt.Errorf("parse %s template: %w", page, err)
		}
		s.pages[page] = t
	}
	return s, nil
}

// Handler returns the routes.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	static, _ := fs.Sub(assets, "static")
	mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServerFS(static)))
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("ok")) })

	mux.HandleFunc("GET /{$}", s.index)
	mux.HandleFunc("POST /profiles", s.createProfile)
	mux.HandleFunc("POST /demo", s.createDemo)
	mux.HandleFunc("GET /profiles/{id}", s.showProfile)
	mux.HandleFunc("POST /profiles/{id}/delete", s.deleteProfile)
	mux.HandleFunc("POST /profiles/{id}/settings", s.updateSettings)
	mux.HandleFunc("POST /profiles/{id}/goal", s.updateGoal)
	mux.HandleFunc("POST /profiles/{id}/skills", s.updateSkill)
	mux.HandleFunc("POST /profiles/{id}/gaps", s.editGap)
	mux.HandleFunc("POST /profiles/{id}/steps/{step}/status", s.setStatus)
	mux.HandleFunc("POST /profiles/{id}/steps/{step}/session", s.logSession)
	mux.HandleFunc("POST /profiles/{id}/review", s.review)
	mux.HandleFunc("POST /profiles/{id}/advice/clear", s.clearAdvice)
	mux.HandleFunc("POST /profiles/{id}/debate", s.debate)
	mux.HandleFunc("POST /profiles/{id}/debates/{debate}/apply", s.applyDebate)
	mux.HandleFunc("POST /fault", s.setFault)
	mux.HandleFunc("GET /api/profiles/{id}", s.apiProfile)
	return s.logRequests(mux)
}

func (s *Server) logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		next.ServeHTTP(w, r)
		s.log.Debug("request", "method", r.Method, "path", r.URL.Path, "duration", time.Since(start))
	})
}

// --- pages ---------------------------------------------------------------

func (s *Server) index(w http.ResponseWriter, r *http.Request) {
	list, err := s.svc.ListProfiles(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.render(w, r, "index", map[string]any{
		"Profiles": list,
		"Goals":    s.svc.Catalog.Goals,
		"Skills":   s.svc.Graph.All(),
	})
}

func (s *Server) showProfile(w http.ResponseWriter, r *http.Request) {
	id, ok := s.profileID(w, r)
	if !ok {
		return
	}
	v, err := s.svc.View(r.Context(), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.render(w, r, "profile", map[string]any{
		"V":      v,
		"Goals":  s.svc.Catalog.Goals,
		"Skills": s.svc.Graph.All(),
		"Faults": agent.Faults,
	})
}

func (s *Server) render(w http.ResponseWriter, r *http.Request, page string, data map[string]any) {
	data["Flash"] = r.URL.Query().Get("msg")
	data["Error"] = r.URL.Query().Get("err")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := s.pages[page].Execute(w, data); err != nil {
		s.log.Error("render", "page", page, "error", err)
	}
}

// --- profile actions -----------------------------------------------------

func (s *Server) createProfile(w http.ResponseWriter, r *http.Request) {
	skills, err := parseSkills(r.FormValue("skills"))
	if err != nil {
		redirect(w, r, "/", "", err.Error())
		return
	}
	p := &profile.Profile{
		Name:            r.FormValue("name"),
		YearsExperience: atoi(r.FormValue("years")),
		MinutesPerDay:   atoi(r.FormValue("minutes")),
		Goal:            parseGoal(r),
	}
	for _, sk := range skills {
		p.SetSkill(s.canonical(sk.Skill), sk.Level, sk.Years)
	}
	if err := s.svc.CreateProfile(r.Context(), p); err != nil {
		redirect(w, r, "/", "", err.Error())
		return
	}
	redirect(w, r, profilePath(p.ID), "Profile created. Here is your path.", "")
}

// createDemo makes the profile used in the demo: a TypeScript/Node.js
// developer moving to Go.
func (s *Server) createDemo(w http.ResponseWriter, r *http.Request) {
	p := &profile.Profile{
		Name:            "Demo: TypeScript dev → Go",
		YearsExperience: 8,
		MinutesPerDay:   20,
		Goal:            profile.Goal{Kind: profile.GoalStack, TemplateID: "go-backend"},
		Skills: []profile.SkillLevel{
			{Skill: "TypeScript", Level: 4, Years: 6},
			{Skill: "Node.js", Level: 4, Years: 7},
			{Skill: "Express.js", Level: 4, Years: 5},
			{Skill: "MySQL", Level: 3, Years: 4},
			{Skill: "Docker", Level: 2, Years: 2},
			{Skill: "Git", Level: 4, Years: 8},
			{Skill: "AWS", Level: 3, Years: 3},
			{Skill: "React.js", Level: 3, Years: 3},
		},
	}
	if err := s.svc.CreateProfile(r.Context(), p); err != nil {
		redirect(w, r, "/", "", err.Error())
		return
	}
	redirect(w, r, profilePath(p.ID), "Demo profile created.", "")
}

func (s *Server) deleteProfile(w http.ResponseWriter, r *http.Request) {
	id, ok := s.profileID(w, r)
	if !ok {
		return
	}
	if err := s.svc.DeleteProfile(r.Context(), id); err != nil {
		s.fail(w, r, err)
		return
	}
	redirect(w, r, "/", "Profile deleted.", "")
}

func (s *Server) updateSettings(w http.ResponseWriter, r *http.Request) {
	s.update(w, r, "Settings changed", func(p *profile.Profile) error {
		p.Name = r.FormValue("name")
		p.YearsExperience = atoi(r.FormValue("years"))
		p.MinutesPerDay = atoi(r.FormValue("minutes"))
		return nil
	})
}

func (s *Server) updateGoal(w http.ResponseWriter, r *http.Request) {
	s.update(w, r, "Goal changed", func(p *profile.Profile) error {
		p.Goal = parseGoal(r)
		p.GapEdits = nil
		return nil
	})
}

func (s *Server) updateSkill(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimSpace(r.FormValue("skill"))
	level := atoi(r.FormValue("level"))
	verb := "Skill updated: "
	if level == 0 {
		verb = "Skill removed: "
	}
	s.update(w, r, verb+name, func(p *profile.Profile) error {
		if name == "" {
			return errors.New("pick a skill")
		}
		years, _ := strconv.ParseFloat(r.FormValue("years"), 64)
		p.SetSkill(s.canonical(name), level, years)
		return nil
	})
}

func (s *Server) editGap(w http.ResponseWriter, r *http.Request) {
	name := s.canonical(r.FormValue("skill"))
	action := profile.GapAction(r.FormValue("action"))
	s.update(w, r, fmt.Sprintf("Gap edited: %s %s", action, name), func(p *profile.Profile) error {
		switch action {
		case profile.GapAdd, profile.GapRemove:
			if name == "" {
				return errors.New("pick a skill")
			}
			p.EditGap(profile.GapEdit{Skill: name, Action: action, Level: atoi(r.FormValue("level"))})
		case "restore":
			p.GapEdits = deleteEdit(p.GapEdits, name)
		default:
			return fmt.Errorf("unknown gap action %q", action)
		}
		return nil
	})
}

func (s *Server) update(w http.ResponseWriter, r *http.Request, reason string, fn func(*profile.Profile) error) {
	id, ok := s.profileID(w, r)
	if !ok {
		return
	}
	if err := s.svc.Update(r.Context(), id, reason, fn); err != nil {
		redirect(w, r, profilePath(id), "", err.Error())
		return
	}
	redirect(w, r, profilePath(id), reason+".", "")
}

// --- progress ------------------------------------------------------------

func (s *Server) setStatus(w http.ResponseWriter, r *http.Request) {
	id, ok := s.profileID(w, r)
	if !ok {
		return
	}
	st := planner.Status(r.FormValue("status"))
	if err := s.svc.SetStepStatus(r.Context(), id, r.PathValue("step"), st); err != nil {
		redirect(w, r, profilePath(id), "", err.Error())
		return
	}
	redirect(w, r, profilePath(id)+"#progress", "Step marked "+string(st)+".", "")
}

func (s *Server) logSession(w http.ResponseWriter, r *http.Request) {
	id, ok := s.profileID(w, r)
	if !ok {
		return
	}
	minutes := atoi(r.FormValue("minutes"))
	if err := s.svc.LogSession(r.Context(), id, r.PathValue("step"), minutes); err != nil {
		redirect(w, r, profilePath(id), "", err.Error())
		return
	}
	redirect(w, r, profilePath(id)+"#progress", fmt.Sprintf("Logged %d minutes.", minutes), "")
}

// --- agent ---------------------------------------------------------------

func (s *Server) review(w http.ResponseWriter, r *http.Request) {
	id, ok := s.profileID(w, r)
	if !ok {
		return
	}
	o, err := s.svc.Review(r.Context(), id)
	if err != nil {
		redirect(w, r, profilePath(id), "", err.Error())
		return
	}
	redirect(w, r, profilePath(id)+"#agent", outcomeMessage("Review", o), "")
}

func (s *Server) clearAdvice(w http.ResponseWriter, r *http.Request) {
	id, ok := s.profileID(w, r)
	if !ok {
		return
	}
	if err := s.svc.ClearAdvice(r.Context(), id); err != nil {
		redirect(w, r, profilePath(id), "", err.Error())
		return
	}
	redirect(w, r, profilePath(id)+"#agent", "Back to the graph-only plan.", "")
}

func (s *Server) debate(w http.ResponseWriter, r *http.Request) {
	id, ok := s.profileID(w, r)
	if !ok {
		return
	}
	o, err := s.svc.Debate(r.Context(), id, r.FormValue("message"))
	if err != nil {
		redirect(w, r, profilePath(id)+"#agent", "", err.Error())
		return
	}
	redirect(w, r, profilePath(id)+"#agent", outcomeMessage("Reply", o), "")
}

func (s *Server) applyDebate(w http.ResponseWriter, r *http.Request) {
	id, ok := s.profileID(w, r)
	if !ok {
		return
	}
	debateID, err := strconv.ParseInt(r.PathValue("debate"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if err := s.svc.ApplyDebate(r.Context(), id, debateID); err != nil {
		redirect(w, r, profilePath(id)+"#agent", "", err.Error())
		return
	}
	redirect(w, r, profilePath(id)+"#changes", "New order applied.", "")
}

func (s *Server) setFault(w http.ResponseWriter, r *http.Request) {
	f := agent.Fault(r.FormValue("fault"))
	valid := false
	for _, known := range agent.Faults {
		valid = valid || f == known
	}
	if !valid {
		http.Error(w, "unknown fault", http.StatusBadRequest)
		return
	}
	s.svc.SetFault(f)
	back := r.FormValue("back")
	if !strings.HasPrefix(back, "/") || strings.HasPrefix(back, "//") {
		back = "/"
	}
	msg := "LLM failure simulation off."
	if f != agent.FaultNone {
		msg = "Simulating LLM failure: " + string(f) + "."
	}
	redirect(w, r, back, msg, "")
}

func outcomeMessage(what string, o agent.Outcome) string {
	if o.FellBack() {
		return what + " from the graph-based fallback. " + o.Reason
	}
	return fmt.Sprintf("%s from Claude in %.1fs.", what, o.Duration.Seconds())
}

// --- JSON API ------------------------------------------------------------

func (s *Server) apiProfile(w http.ResponseWriter, r *http.Request) {
	id, ok := s.profileID(w, r)
	if !ok {
		return
	}
	v, err := s.svc.View(r.Context(), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	enc.Encode(v)
}

// --- helpers -------------------------------------------------------------

func (s *Server) profileID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return 0, false
	}
	return id, true
}

func (s *Server) fail(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, store.ErrNotFound) {
		http.NotFound(w, r)
		return
	}
	s.log.Error("request failed", "path", r.URL.Path, "error", err)
	http.Error(w, "something went wrong", http.StatusInternalServerError)
}

func (s *Server) canonical(name string) string {
	if sk, ok := s.svc.Graph.ByName(name); ok {
		return sk.Name
	}
	return strings.TrimSpace(name)
}

func redirect(w http.ResponseWriter, r *http.Request, path, msg, errMsg string) {
	frag := ""
	if i := strings.IndexByte(path, '#'); i >= 0 {
		path, frag = path[:i], path[i:]
	}
	q := url.Values{}
	if msg != "" {
		q.Set("msg", msg)
	}
	if errMsg != "" {
		q.Set("err", errMsg)
	}
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	http.Redirect(w, r, path+frag, http.StatusSeeOther)
}

func profilePath(id int64) string { return fmt.Sprintf("/profiles/%d", id) }

func parseGoal(r *http.Request) profile.Goal {
	ref := r.FormValue("goal")
	if ref == "project" {
		return profile.Goal{Kind: profile.GoalProject, Description: strings.TrimSpace(r.FormValue("project"))}
	}
	kind, id, _ := strings.Cut(ref, ":")
	return profile.Goal{Kind: profile.GoalKind(kind), TemplateID: id}
}

// parseSkills reads "TypeScript:4, Node.js:4" or one "Skill level" per line.
func parseSkills(text string) ([]profile.SkillLevel, error) {
	var out []profile.SkillLevel
	for _, item := range strings.FieldsFunc(text, func(r rune) bool { return r == ',' || r == '\n' || r == ';' }) {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		i := strings.LastIndexByte(item, ':')
		if i < 0 {
			i = strings.LastIndexByte(item, ' ')
		}
		if i < 0 {
			return nil, fmt.Errorf("%q: write skills as Name:level, e.g. TypeScript:4", item)
		}
		level, err := strconv.Atoi(strings.TrimSpace(item[i+1:]))
		if err != nil || level < 1 || level > 5 {
			return nil, fmt.Errorf("%q: level must be a number from 1 to 5", item)
		}
		out = append(out, profile.SkillLevel{Skill: strings.TrimSpace(item[:i]), Level: level})
	}
	return out, nil
}

func deleteEdit(edits []profile.GapEdit, name string) []profile.GapEdit {
	out := edits[:0]
	for _, e := range edits {
		if !strings.EqualFold(e.Skill, name) {
			out = append(out, e)
		}
	}
	return out
}

func atoi(s string) int {
	n, _ := strconv.Atoi(strings.TrimSpace(s))
	return n
}

var funcs = template.FuncMap{
	"levelName": profile.LevelName,
	"hours": func(h float64) string {
		switch {
		case h == 0:
			return "0 h"
		case h < 1:
			return fmt.Sprintf("%d min", int(math.Round(h*60)))
		default:
			return fmt.Sprintf("%.1f h", h)
		}
	},
	"date": func(t time.Time) string { return t.Format("Mon 2 Jan 2006") },
	"ago": func(t time.Time) string {
		d := time.Since(t).Round(time.Second)
		switch {
		case d < time.Minute:
			return "just now"
		case d < time.Hour:
			return fmt.Sprintf("%d min ago", int(d.Minutes()))
		case d < 24*time.Hour:
			return fmt.Sprintf("%d h ago", int(d.Hours()))
		default:
			return t.Format("2 Jan 15:04")
		}
	},
	"verdict": func(v planner.Verdict) string {
		switch v {
		case planner.VerdictFastTrack:
			return "fast-track"
		case planner.VerdictNewModel:
			return "new mental model"
		case planner.VerdictSkip:
			return "skip"
		default:
			return "learn"
		}
	},
	"pct":    func(f float64) int { return int(math.Round(f * 100)) },
	"levels": func() []int { return []int{1, 2, 3, 4, 5} },
	"add":    func(a, b int) int { return a + b },
	"join":   strings.Join,
	"isAgentStep": func(advice *planner.Advice, id string) bool {
		if advice == nil {
			return false
		}
		_, ok := advice.Steps[id]
		return ok
	},
	"stepTitle": func(plan planner.Plan, id string) string {
		for _, s := range plan.Steps {
			if s.ID == id {
				return fmt.Sprintf("%s L%d", s.Skill, s.Level)
			}
		}
		return id
	},
}
