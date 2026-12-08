package planner

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"time"
)

// Session is what to do today, sized to the developer's daily minutes.
type Session struct {
	Step    Step
	Minutes int
	Number  int
	Of      int
}

// Summary answers "what's done, what's next, and when will I finish?".
type Summary struct {
	DoneSteps      int
	TotalSteps     int
	DoneHours      float64
	RemainingHours float64
	Percent        int
	Next           *Step
	Upcoming       []Step
	Today          *Session
	Finish         time.Time
	DaysLeft       int
	// MissedDays counts whole days since the last recorded activity, minus
	// today. A missed day only moves the finish date; the path stays valid.
	MissedDays int
	Complete   bool
}

// Summarize computes progress for a plan.
func Summarize(plan Plan, minutesPerDay int, lastActivity, now time.Time) Summary {
	sum := Summary{TotalSteps: len(plan.Steps)}
	var total float64
	for i, s := range plan.Steps {
		total += s.Hours
		if s.Status != StatusTodo {
			sum.DoneSteps++
			sum.DoneHours += s.Hours
			continue
		}
		sum.DoneHours += s.Hours - s.RemainingHours()
		sum.RemainingHours += s.RemainingHours()
		if sum.Next == nil {
			next := plan.Steps[i]
			sum.Next = &next
		} else if len(sum.Upcoming) < 3 {
			sum.Upcoming = append(sum.Upcoming, s)
		}
	}
	if total > 0 {
		sum.Percent = int(math.Round(100 * sum.DoneHours / total))
	}
	sum.Complete = sum.Next == nil

	if minutesPerDay <= 0 {
		minutesPerDay = 30
	}
	sum.DaysLeft = int(math.Ceil(sum.RemainingHours * 60 / float64(minutesPerDay)))
	sum.Finish = startOfDay(now).AddDate(0, 0, sum.DaysLeft)

	if !lastActivity.IsZero() {
		if gap := int(startOfDay(now).Sub(startOfDay(lastActivity)).Hours() / 24); gap > 1 {
			sum.MissedDays = gap - 1
		}
	}

	if sum.Next != nil {
		stepMinutes := int(math.Ceil(sum.Next.Hours * 60))
		of := max(1, int(math.Ceil(float64(stepMinutes)/float64(minutesPerDay))))
		number := min(of, sum.Next.Minutes/minutesPerDay+1)
		sum.Today = &Session{
			Step:    *sum.Next,
			Minutes: min(minutesPerDay, max(5, int(math.Ceil(sum.Next.RemainingHours()*60)))),
			Number:  number,
			Of:      of,
		}
	}
	return sum
}

func startOfDay(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, t.Location())
}

// Change describes how a plan moved when something changed, so the
// developer sees the consequence of editing their profile, gaps or order.
type Change struct {
	Reason      string
	At          time.Time
	Added       []string
	Removed     []string
	Moved       []string
	KeptDone    int
	HoursBefore float64
	HoursAfter  float64
}

// Empty reports whether the change altered nothing visible.
func (c Change) Empty() bool {
	return len(c.Added) == 0 && len(c.Removed) == 0 && len(c.Moved) == 0 &&
		math.Abs(c.HoursBefore-c.HoursAfter) < 0.05
}

// Diff compares two plans.
func Diff(before, after Plan, reason string, at time.Time) Change {
	c := Change{Reason: reason, At: at, HoursBefore: remaining(before), HoursAfter: remaining(after)}
	oldPos := make(map[string]int, len(before.Steps))
	for i, s := range before.Steps {
		oldPos[s.ID] = i
	}
	newIDs := make(map[string]bool, len(after.Steps))
	var common []Step
	for _, s := range after.Steps {
		newIDs[s.ID] = true
		if _, ok := oldPos[s.ID]; !ok {
			c.Added = append(c.Added, label(s))
			continue
		}
		common = append(common, s)
		if s.Status == StatusDone {
			c.KeptDone++
		}
	}
	for _, s := range before.Steps {
		if !newIDs[s.ID] {
			c.Removed = append(c.Removed, label(s))
		}
	}
	// A step "moved" when its position relative to the other surviving
	// steps changed. Comparing ranks among common steps ignores shifts that
	// only come from added or removed steps.
	oldRank := make(map[string]int, len(common))
	ranked := slices.Clone(common)
	slices.SortFunc(ranked, func(a, b Step) int { return cmp.Compare(oldPos[a.ID], oldPos[b.ID]) })
	for i, s := range ranked {
		oldRank[s.ID] = i
	}
	for i, s := range common {
		if d := oldRank[s.ID] - i; d > 0 {
			c.Moved = append(c.Moved, fmt.Sprintf("%s (up %d)", label(s), d))
		}
	}
	return c
}

func remaining(p Plan) float64 {
	var h float64
	for _, s := range p.Steps {
		h += s.RemainingHours()
	}
	return h
}

func label(s Step) string {
	return fmt.Sprintf("%s L%d: %s", s.Skill, s.Level, s.Title)
}
