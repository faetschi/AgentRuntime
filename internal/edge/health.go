package edge

import (
	"context"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/faetschi/agentruntime/internal/aikeys"
	"github.com/faetschi/agentruntime/internal/managerapi"
)

// How instances do and what AI keys have spent, for the admin pages. What is not known is said so, never guessed.

const (
	// slowAnswer is when Pi Roam "answers slowly". Its first page normally takes a few milliseconds, and people notice
	// a wait of a second.
	slowAnswer = time.Second
	// silentFor is how long an instance has not answered before the pages say so: longer than between two questions.
	silentFor = 45 * time.Second
	// staleAfter is when a measurement says nothing about now. There is one every 30 seconds.
	staleAfter = 90 * time.Second
	// nearly is the share of a limit, in percent, from which something is nearly full or used up.
	nearly = 90
)

// Near reports that not much is left.
func (s size) Near() bool { return s.Percent >= nearly && !s.Over }

// health is how an instance does: Kind is that of a lamp, and Word says it.
type health struct {
	Kind, Word string
	Running    bool
	Measured   bool // the rest is known
	Silent     bool
	Memory     *size
	Limit      string // of the memory
	Answered   string // when it last answered, RFC 3339 like the next ones; "" if never
	Since      string // when it was started; "" when not known
	RanOut     string // when its memory last ran out; "" if not known to have
}

// Wrong reports that someone should look at it.
func (h health) Wrong() bool { return h.Kind == "failed" || h.Kind == "warn" }

func healthOf(state, job string, m managerapi.Health, disk diskRow) (h health) {
	h.Running = state == managerapi.Running
	if h.Running && m.CheckedAt != "" && since(m.CheckedAt) < staleAfter {
		h.Measured = true
		// One that never answered is measured from its start.
		last := m.AnsweredAt
		if last == "" {
			last = m.StartedAt
		} else {
			h.Answered = last
		}
		h.Silent = last != "" && since(last)-since(m.CheckedAt) >= silentFor
		if m.MemoryLimit > 0 {
			share := float64(m.Memory) / float64(m.MemoryLimit)
			h.Memory, h.Limit = &size{Text: gb(m.Memory), Percent: int(min(share, 1) * 100)}, limitText(m.MemoryLimit)
		}
		h.Since, h.RanOut = m.StartedAt, m.OutOfMemory
	}
	full := func(s size) bool { return s.Near() || s.Over }
	switch {
	case job != "":
		h.Kind, h.Word = "busy", job
	case state == managerapi.Stopped && m.Ended:
		h.Kind, h.Word, h.RanOut = "stopped", "Stopped: memory ran out", m.OutOfMemory
	case state == managerapi.Stopped:
		h.Kind, h.Word = "stopped", "Stopped"
	case !h.Running:
		h.Kind, h.Word = "unknown", "Not known"
	case h.Silent:
		h.Kind, h.Word = "failed", "Not answering"
	case disk.Home.Over || disk.Tmp.Over:
		h.Kind, h.Word = "warn", "Over the disk limit"
	case full(disk.Home) || full(disk.Tmp):
		h.Kind, h.Word = "warn", "Disk nearly full"
	case h.Memory != nil && h.Memory.Near():
		h.Kind, h.Word = "warn", "Memory nearly full"
	case h.Measured && m.AnsweredAt != "" && time.Duration(m.AnswerMS)*time.Millisecond >= slowAnswer:
		h.Kind, h.Word = "warn", "Answers slowly"
	case h.Measured && m.AnsweredAt != "":
		h.Kind, h.Word = "running", "Healthy"
	default: // nobody has asked it yet
		h.Kind, h.Word = "running", "Running"
	}
	return h
}

// healths asks the manager how the running instances do.
func (e *edge) healths(ctx context.Context) (map[string]managerapi.Health, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	all, err := e.manager.Health(ctx)
	if err != nil {
		slog.Warn("reading the health of the instances", "error", err)
		return nil, err
	}
	for id, h := range all {
		if !h.Ended {
			continue
		}
		// How the last run ended says nothing about data that was restored since.
		if restored, err := e.store.RestoredSince(id, h.OutOfMemory); err != nil {
			return nil, err
		} else if restored {
			delete(all, id)
		}
	}
	return all, nil
}

// budget is what a key of the AI gateway has spent, in words.
type budget struct {
	Unknown  bool   // the gateway did not answer
	Limit    string // "" when there is none, and then the gateway does not say what was spent
	Spent    string
	Share    size
	Resets   string // RFC 3339, "" when not known
	Expected bool   // Resets may turn out wrong
	Partial  bool   // it covers only some of the key's models
}

func (b budget) Word() string {
	switch {
	case b.Share.Over:
		return "Used up"
	case b.Share.Near():
		return "Nearly used up"
	}
	return ""
}

func usd(amount float64) string {
	if amount > 0 && amount < 0.005 {
		return "less than $0.01"
	}
	return "$" + strings.TrimSuffix(strconv.FormatFloat(amount, 'f', 2, 64), ".00")
}

// budgetOf is nil for a key that has none to know: only the gateway counts.
func budgetOf(k aikeys.Entry) *budget {
	if k.BudgetError {
		return &budget{Unknown: true}
	}
	if k.Budget == nil {
		return nil
	}
	if k.Budget.Limit <= 0 {
		return &budget{}
	}
	b := &budget{Limit: usd(k.Budget.Limit), Spent: usd(k.Budget.Spent), Partial: k.Budget.Partial}
	b.Share = size{Percent: int(min(k.Budget.Spent/k.Budget.Limit, 1) * 100), Over: k.Budget.Spent >= k.Budget.Limit}
	if _, err := time.Parse(time.RFC3339, k.Budget.Resets); err == nil {
		b.Resets, b.Expected = k.Budget.Resets, k.Budget.ResetsExpected
	}
	return b
}
