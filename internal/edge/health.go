package edge

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"slices"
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
	Kind, Word  string
	Running     bool
	Measured    bool // the rest is known
	JustStarted bool // so nobody can know more
	Silent      bool
	Memory      *size
	Limit       string // of the memory
	Answered    string // when it last answered, RFC 3339 like the next ones; "" if never
	Since       string // when it was started; "" when not known
	RanOut      string // when its memory last ran out; "" if not known to have
}

// Wrong reports that someone should look at it.
func (h health) Wrong() bool { return h.Kind == "failed" || h.Kind == "warn" }

const (
	notKnown    = "Running, health not known"
	justStarted = "Just started"
)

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
	case h.Measured && m.StartedAt != "": // asked, and not silent for long
		h.Kind, h.Word, h.JustStarted = "unchecked", justStarted, true
	default:
		h.Kind, h.Word = "unchecked", notKnown
	}
	return h
}

// healthNow is healthOf for an instance nobody asked too: it may just have started. known is whether the manager said how
// the instances do: if it did not, asking it about each of them would only take long.
func (a *admin) healthNow(id string, known bool, state, job string, m managerapi.Health, disk diskRow) health {
	h := healthOf(state, job, m, disk)
	if known && h.Running && !h.Measured && job == "" && a.justStarted(id) {
		h.JustStarted = true
		if h.Kind == "unchecked" {
			h.Word = justStarted
		}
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

// budget is what a key of the AI gateway has used of its budget or of its token limit, in words.
type budget struct {
	Unknown  bool   // the gateway did not answer
	Limit    string // "" when there is none, and then the gateway does not say what was spent
	Spent    string
	Share    size
	Resets   string // RFC 3339, "" when not known
	Expected bool   // Resets may turn out wrong
	Partial  bool   // it covers only some of the key's models
	Note     string // what it may not stop
	Rate     string // how dollars became euros, if they did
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

func money(dollars, euros float64) string {
	sign, amount := "$", dollars
	if euros > 0 {
		sign, amount = "€", dollars*euros
	}
	if amount > 0 && amount < 0.005 {
		return "less than " + sign + "0.01"
	}
	return sign + strings.TrimSuffix(strconv.FormatFloat(amount, 'f', 2, 64), ".00")
}

// tokens never rounds up, so that nothing looks used up before it is.
func tokens(n float64) string {
	if n >= 1e6 {
		return strconv.FormatFloat(math.Floor(n/1e4)/100, 'f', -1, 64) + " million"
	}
	s := strconv.Itoa(int(n))
	if len(s) > 3 {
		s = s[:len(s)-3] + "," + s[len(s)-3:]
	}
	return s
}

// rate says how dollars become euros, or nothing if they don't.
func rate(euros float64) string {
	if euros == 0 {
		return ""
	}
	return "$1 = €" + strconv.FormatFloat(euros, 'f', -1, 64)
}

// budgetsOf are the budget and the token limit of a key, one that says there is neither, or none for a key that has none
// to know: only the gateway counts. euros is how many of them a dollar is, or 0 to show dollars.
func budgetsOf(k aikeys.Entry, euros float64) (all []budget) {
	if k.BudgetError {
		return []budget{{Unknown: true}}
	}
	if k.Budget == nil {
		return nil
	}
	of := func(from aikeys.Budget, spent, limit string) *budget {
		b := budget{Limit: limit, Spent: spent, Partial: from.Partial}
		b.Share = size{Percent: int(min(from.Spent/from.Limit, 1) * 100), Over: from.Spent >= from.Limit}
		if _, err := time.Parse(time.RFC3339, from.Resets); err == nil {
			b.Resets, b.Expected = from.Resets, from.ResetsExpected
		}
		all = append(all, b)
		return &all[len(all)-1]
	}
	if m := *k.Budget; m.Limit > 0 {
		b := of(m, money(m.Spent, euros), money(m.Limit, euros))
		b.Rate = rate(euros)
		if models := slices.Concat(k.NoPrice, k.PriceUnknown); len(models) == 1 {
			b.Note = models[0] + " may have no price. Then only a token limit stops it, not money."
		} else if len(models) > 1 {
			b.Note = fmt.Sprintf("%s and %d more may have no price. Then only a token limit stops them, not money.", models[0], len(models)-1)
		}
	}
	if t := k.Tokens; t != nil && t.Limit > 0 {
		of(*t, tokens(t.Spent), tokens(t.Limit)+" tokens")
	}
	if all == nil {
		all = []budget{{}}
	}
	return all
}

// refuses says what the gateway does once a budget is used up. On the 31st Bifrost 2.10.0 does not enforce a token limit
// for a calendar month, as it counts a month as 30 days.
func refuses(keys []aikeys.Entry, now time.Time) string {
	const until = "The AI gateway refuses requests until the budget starts again"
	if now.UTC().Day() == 31 && slices.ContainsFunc(keys, func(k aikeys.Entry) bool {
		t := k.Tokens
		return t != nil && t.Period == "1M" && t.Resets != "" && !t.ResetsExpected && t.Spent >= t.Limit
	}) {
		return until + ", but not today for a monthly token limit: it does not enforce one on the 31st. "
	}
	return until + ". "
}

// inLine is a key's budgets for a list of links.
func inLine(all []budget) string {
	var parts []string
	for _, b := range all {
		text := b.Spent + " of " + b.Limit
		if b.Resets != "" {
			text += map[bool]string{false: " until ", true: " until about "}[b.Expected] + day(b.Resets).Text
		}
		parts = append(parts, text)
	}
	return strings.Join(parts, ", ")
}
