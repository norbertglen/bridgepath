// Package store persists profiles, progress, accepted agent advice and the
// history of plan changes in SQLite.
package store

import (
	"context"
	"database/sql"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	_ "modernc.org/sqlite" // pure-Go SQLite driver, registered as "sqlite"

	"bridgepath/internal/agent"
	"bridgepath/internal/planner"
	"bridgepath/internal/profile"
)

//go:embed schema.sql
var schema string

// ErrNotFound is returned when a profile does not exist.
var ErrNotFound = errors.New("not found")

// Store is a SQLite-backed repository. It is safe for concurrent use.
type Store struct {
	db *sql.DB
}

// Open opens (creating if needed) the database at path and applies the schema.
func Open(ctx context.Context, path string) (*Store, error) {
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)")
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}
	if _, err := db.ExecContext(ctx, schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("apply schema: %w", err)
	}
	return &Store{db: db}, nil
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

// ProfileSummary is a row of the profile list.
type ProfileSummary struct {
	ID        int64
	Name      string
	GoalKind  profile.GoalKind
	GoalRef   string
	UpdatedAt time.Time
}

// ListProfiles returns all profiles, most recently updated first.
func (s *Store) ListProfiles(ctx context.Context) ([]ProfileSummary, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, name, goal_kind, CASE goal_kind WHEN 'project' THEN goal_description ELSE goal_template END, updated_at
		FROM profiles ORDER BY updated_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ProfileSummary
	for rows.Next() {
		var p ProfileSummary
		if err := rows.Scan(&p.ID, &p.Name, &p.GoalKind, &p.GoalRef, &p.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// SaveProfile inserts a new profile (ID 0) or replaces an existing one,
// including its skills, gap edits and project skills.
func (s *Store) SaveProfile(ctx context.Context, p *profile.Profile) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		now := time.Now().UTC()
		if p.ID == 0 {
			res, err := tx.ExecContext(ctx, `
				INSERT INTO profiles (name, years_experience, minutes_per_day, goal_kind, goal_template, goal_description, created_at, updated_at)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
				p.Name, p.YearsExperience, p.MinutesPerDay, p.Goal.Kind, p.Goal.TemplateID, p.Goal.Description, now, now)
			if err != nil {
				return err
			}
			if p.ID, err = res.LastInsertId(); err != nil {
				return err
			}
			p.CreatedAt = now
		} else {
			res, err := tx.ExecContext(ctx, `
				UPDATE profiles SET name = ?, years_experience = ?, minutes_per_day = ?, goal_kind = ?, goal_template = ?, goal_description = ?, updated_at = ?
				WHERE id = ?`,
				p.Name, p.YearsExperience, p.MinutesPerDay, p.Goal.Kind, p.Goal.TemplateID, p.Goal.Description, now, p.ID)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n == 0 {
				return ErrNotFound
			}
		}
		p.UpdatedAt = now

		for _, table := range []string{"profile_skills", "gap_edits", "project_skills"} {
			if _, err := tx.ExecContext(ctx, "DELETE FROM "+table+" WHERE profile_id = ?", p.ID); err != nil {
				return err
			}
		}
		for _, sk := range p.Skills {
			if _, err := tx.ExecContext(ctx, `INSERT INTO profile_skills (profile_id, skill, level, years) VALUES (?, ?, ?, ?)`,
				p.ID, sk.Skill, sk.Level, sk.Years); err != nil {
				return err
			}
		}
		for _, e := range p.GapEdits {
			if _, err := tx.ExecContext(ctx, `INSERT INTO gap_edits (profile_id, skill, action, level) VALUES (?, ?, ?, ?)`,
				p.ID, e.Skill, e.Action, e.Level); err != nil {
				return err
			}
		}
		for _, ps := range p.ProjectSkills {
			if _, err := tx.ExecContext(ctx, `INSERT INTO project_skills (profile_id, skill, level, reason) VALUES (?, ?, ?, ?)`,
				p.ID, ps.Skill, ps.Level, ps.Reason); err != nil {
				return err
			}
		}
		return nil
	})
}

// Profile loads a profile by id.
func (s *Store) Profile(ctx context.Context, id int64) (*profile.Profile, error) {
	p := &profile.Profile{ID: id}
	err := s.db.QueryRowContext(ctx, `
		SELECT name, years_experience, minutes_per_day, goal_kind, goal_template, goal_description, created_at, updated_at
		FROM profiles WHERE id = ?`, id).
		Scan(&p.Name, &p.YearsExperience, &p.MinutesPerDay, &p.Goal.Kind, &p.Goal.TemplateID, &p.Goal.Description, &p.CreatedAt, &p.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}

	if err := s.each(ctx, `SELECT skill, level, years FROM profile_skills WHERE profile_id = ? ORDER BY level DESC, skill`, []any{id},
		func(r *sql.Rows) error {
			var sk profile.SkillLevel
			if err := r.Scan(&sk.Skill, &sk.Level, &sk.Years); err != nil {
				return err
			}
			p.Skills = append(p.Skills, sk)
			return nil
		}); err != nil {
		return nil, err
	}
	if err := s.each(ctx, `SELECT skill, action, level FROM gap_edits WHERE profile_id = ? ORDER BY rowid`, []any{id},
		func(r *sql.Rows) error {
			var e profile.GapEdit
			if err := r.Scan(&e.Skill, &e.Action, &e.Level); err != nil {
				return err
			}
			p.GapEdits = append(p.GapEdits, e)
			return nil
		}); err != nil {
		return nil, err
	}
	if err := s.each(ctx, `SELECT skill, level, reason FROM project_skills WHERE profile_id = ? ORDER BY rowid`, []any{id},
		func(r *sql.Rows) error {
			var ps profile.ProjectSkill
			if err := r.Scan(&ps.Skill, &ps.Level, &ps.Reason); err != nil {
				return err
			}
			p.ProjectSkills = append(p.ProjectSkills, ps)
			return nil
		}); err != nil {
		return nil, err
	}
	return p, nil
}

// DeleteProfile removes a profile and everything attached to it.
func (s *Store) DeleteProfile(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM profiles WHERE id = ?`, id)
	return err
}

// Progress returns recorded progress per step id and the last activity time.
func (s *Store) Progress(ctx context.Context, profileID int64) (map[string]planner.StepProgress, time.Time, error) {
	out := make(map[string]planner.StepProgress)
	var last time.Time
	err := s.each(ctx, `SELECT step_id, status, minutes, updated_at FROM step_progress WHERE profile_id = ?`, []any{profileID},
		func(r *sql.Rows) error {
			var id string
			var sp planner.StepProgress
			if err := r.Scan(&id, &sp.Status, &sp.Minutes, &sp.At); err != nil {
				return err
			}
			out[id] = sp
			if sp.At.After(last) {
				last = sp.At
			}
			return nil
		})
	return out, last, err
}

// SetStepStatus records a status for a step.
func (s *Store) SetStepStatus(ctx context.Context, profileID int64, stepID string, st planner.Status) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO step_progress (profile_id, step_id, status, minutes, updated_at) VALUES (?, ?, ?, 0, ?)
		ON CONFLICT (profile_id, step_id) DO UPDATE SET status = excluded.status, updated_at = excluded.updated_at`,
		profileID, stepID, st, time.Now().UTC())
	return err
}

// LogMinutes adds study minutes to a step.
func (s *Store) LogMinutes(ctx context.Context, profileID int64, stepID string, minutes int) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO step_progress (profile_id, step_id, status, minutes, updated_at) VALUES (?, ?, 'todo', ?, ?)
		ON CONFLICT (profile_id, step_id) DO UPDATE SET minutes = minutes + excluded.minutes, updated_at = excluded.updated_at`,
		profileID, stepID, minutes, time.Now().UTC())
	return err
}

// Advice returns the accepted agent advice for a profile, or nil.
func (s *Store) Advice(ctx context.Context, profileID int64) (*planner.Advice, error) {
	var raw []byte
	err := s.db.QueryRowContext(ctx, `SELECT body FROM agent_advice WHERE profile_id = ?`, profileID).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var a planner.Advice
	if err := json.Unmarshal(raw, &a); err != nil {
		return nil, fmt.Errorf("decode advice: %w", err)
	}
	return &a, nil
}

// SaveAdvice replaces the accepted advice for a profile. Nil clears it.
func (s *Store) SaveAdvice(ctx context.Context, profileID int64, a *planner.Advice) error {
	if a == nil {
		_, err := s.db.ExecContext(ctx, `DELETE FROM agent_advice WHERE profile_id = ?`, profileID)
		return err
	}
	raw, err := json.Marshal(a)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `
		INSERT INTO agent_advice (profile_id, body) VALUES (?, ?)
		ON CONFLICT (profile_id) DO UPDATE SET body = excluded.body`, profileID, raw)
	return err
}

// AddChange records how the plan changed.
func (s *Store) AddChange(ctx context.Context, profileID int64, c planner.Change) error {
	raw, err := json.Marshal(c)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO plan_changes (profile_id, body, created_at) VALUES (?, ?, ?)`,
		profileID, raw, c.At)
	return err
}

// Changes returns the most recent plan changes, newest first.
func (s *Store) Changes(ctx context.Context, profileID int64, limit int) ([]planner.Change, error) {
	var out []planner.Change
	err := s.each(ctx, `SELECT body FROM plan_changes WHERE profile_id = ? ORDER BY id DESC LIMIT ?`, []any{profileID, limit},
		func(r *sql.Rows) error {
			var raw []byte
			if err := r.Scan(&raw); err != nil {
				return err
			}
			var c planner.Change
			if err := json.Unmarshal(raw, &c); err != nil {
				return err
			}
			out = append(out, c)
			return nil
		})
	return out, err
}

// AgentEvent is one agent call, kept so the UI can show what happened.
type AgentEvent struct {
	Op       string
	Source   agent.Source
	Reason   string
	Duration time.Duration
	At       time.Time
}

// AddAgentEvent records an agent call outcome.
func (s *Store) AddAgentEvent(ctx context.Context, profileID int64, o agent.Outcome) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO agent_events (profile_id, op, source, reason, duration_ms, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
		profileID, o.Op, o.Source, o.Reason, o.Duration.Milliseconds(), time.Now().UTC())
	return err
}

// AgentEvents returns recent agent calls for a profile, newest first.
func (s *Store) AgentEvents(ctx context.Context, profileID int64, limit int) ([]AgentEvent, error) {
	var out []AgentEvent
	err := s.each(ctx, `SELECT op, source, reason, duration_ms, created_at FROM agent_events WHERE profile_id = ? ORDER BY id DESC LIMIT ?`, []any{profileID, limit},
		func(r *sql.Rows) error {
			var e AgentEvent
			var ms int64
			if err := r.Scan(&e.Op, &e.Source, &e.Reason, &ms, &e.At); err != nil {
				return err
			}
			e.Duration = time.Duration(ms) * time.Millisecond
			out = append(out, e)
			return nil
		})
	return out, err
}

func (s *Store) each(ctx context.Context, query string, args []any, fn func(*sql.Rows) error) error {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err := fn(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}

func (s *Store) tx(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		tx.Rollback()
		return err
	}
	return tx.Commit()
}
