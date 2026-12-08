package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"bridgepath/internal/agent"
)

// Debate is one round of the developer arguing with the agent.
type Debate struct {
	ID        int64
	Message   string
	Reply     agent.DebateReply
	Source    agent.Source
	Reason    string
	Applied   bool
	CreatedAt time.Time
}

// AddDebate records a debate round and returns its id.
func (s *Store) AddDebate(ctx context.Context, profileID int64, d Debate) (int64, error) {
	order, err := json.Marshal(d.Reply.ProposedOrder)
	if err != nil {
		return 0, err
	}
	res, err := s.db.ExecContext(ctx, `
		INSERT INTO debates (profile_id, message, stance, reply, proposed_order, source, reason, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		profileID, d.Message, d.Reply.Stance, d.Reply.Reply, order, d.Source, d.Reason, time.Now().UTC())
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// Debates returns the most recent debate rounds, newest first.
func (s *Store) Debates(ctx context.Context, profileID int64, limit int) ([]Debate, error) {
	var out []Debate
	err := s.each(ctx, `
		SELECT id, message, stance, reply, proposed_order, source, reason, applied, created_at
		FROM debates WHERE profile_id = ? ORDER BY id DESC LIMIT ?`, []any{profileID, limit},
		func(r *sql.Rows) error {
			d, err := scanDebate(r)
			if err != nil {
				return err
			}
			out = append(out, d)
			return nil
		})
	return out, err
}

// Debate loads one debate round of a profile.
func (s *Store) Debate(ctx context.Context, profileID, id int64) (Debate, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, message, stance, reply, proposed_order, source, reason, applied, created_at
		FROM debates WHERE profile_id = ? AND id = ?`, profileID, id)
	d, err := scanDebate(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Debate{}, ErrNotFound
	}
	return d, err
}

// MarkDebateApplied flags a debate's proposed order as applied.
func (s *Store) MarkDebateApplied(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE debates SET applied = 1 WHERE id = ?`, id)
	return err
}

type scanner interface{ Scan(dest ...any) error }

func scanDebate(r scanner) (Debate, error) {
	var d Debate
	var order []byte
	if err := r.Scan(&d.ID, &d.Message, &d.Reply.Stance, &d.Reply.Reply, &order, &d.Source, &d.Reason, &d.Applied, &d.CreatedAt); err != nil {
		return Debate{}, err
	}
	if err := json.Unmarshal(order, &d.Reply.ProposedOrder); err != nil {
		return Debate{}, err
	}
	return d, nil
}
