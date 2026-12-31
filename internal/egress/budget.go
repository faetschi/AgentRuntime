package egress

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/faetschi/agentruntime/internal/aikeys"
)

const (
	budgetWait = 2 * time.Second // the key list waits this long at most for the gateway
	budgetFor  = 30 * time.Second
)

// quotaBudget is a budget as the gateway gives it, with the amount an admin added for a time.
type quotaBudget struct {
	MaxLimit      float64   `json:"max_limit"`
	CurrentUsage  float64   `json:"current_usage"`
	ResetDuration string    `json:"reset_duration"`
	LastReset     time.Time `json:"last_reset"`
	CreatedAt     time.Time `json:"created_at"`

	OverrideAmount float64 `json:"override_amount"`
	OverrideMode   string  `json:"override_mode"`
	OverrideCycles int     `json:"override_cycles_remaining"`
}

type quota struct {
	Budgets   []quotaBudget `json:"budgets"` // of all the key's requests; [] without one
	Providers []struct {
		Budgets []quotaBudget `json:"budgets"`
	} `json:"provider_configs"`
	Models []struct {
		Budgets []quotaBudget `json:"budgets"`
	} `json:"model_configs"`
}

// budgetAnswer has no budget when the gateway gave none.
type budgetAnswer struct {
	budget *aikeys.Budget
	until  time.Time
}

// addBudgets asks the gateway about all its keys at once. It logs no error text: that could quote the gateway's answer.
func (e *egress) addBudgets(list []aikeys.Entry) error {
	secrets, err := e.keys.GatewaySecrets()
	if err != nil {
		return err
	}
	// Not the caller's context: an answer is kept for others too.
	ctx, cancel := context.WithTimeout(context.Background(), budgetWait)
	defer cancel()
	var wg sync.WaitGroup
	for i := range list {
		if entry := &list[i]; entry.Provider == aikeys.Gateway {
			wg.Go(func() {
				entry.Budget = e.budget(ctx, entry.Name, secrets[entry.Name])
				entry.BudgetError = entry.Budget == nil
			})
		}
	}
	wg.Wait()
	e.budgetsMu.Lock()
	defer e.budgetsMu.Unlock()
	for secret, answer := range e.budgets {
		if time.Now().After(answer.until) {
			delete(e.budgets, secret)
		}
	}
	return nil
}

func (e *egress) budget(ctx context.Context, name, secret string) *aikeys.Budget {
	e.budgetsMu.Lock()
	known, ok := e.budgets[secret]
	e.budgetsMu.Unlock()
	if ok && time.Now().Before(known.until) {
		return known.budget
	}
	b, reason := e.askBudget(ctx, secret)
	if b == nil {
		slog.Warn("asking the gateway for a budget", "key", name, "reason", reason)
	}
	e.budgetsMu.Lock()
	defer e.budgetsMu.Unlock()
	e.budgets[secret] = budgetAnswer{b, time.Now().Add(budgetFor)}
	return b
}

func (e *egress) askBudget(ctx context.Context, secret string) (b *aikeys.Budget, reason string) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, gatewayURL+"/api/governance/virtual-keys/quota", nil)
	if err != nil {
		return nil, "bad request"
	}
	req.Header.Set("X-Bf-Vk", secret)
	res, err := e.toGateway.RoundTrip(req) // no client: it would follow a redirect, with the key
	if err != nil {
		return nil, "no answer"
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, strconv.Itoa(res.StatusCode)
	}
	var q quota
	if json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(&q) != nil || q.Budgets == nil {
		return nil, "unexpected answer"
	}
	return q.show(time.Now()), ""
}

// show chooses the budget nearest to its limit, of those for the whole key. Only without one, of those for a
// provider or model: what such a budget has spent is not what the key has spent.
func (q quota) show(now time.Time) *aikeys.Budget {
	budgets := q.Budgets
	if len(budgets) == 0 {
		for _, p := range q.Providers {
			budgets = append(budgets, p.Budgets...)
		}
		for _, m := range q.Models {
			budgets = append(budgets, m.Budgets...)
		}
	}
	out, nearest := &aikeys.Budget{}, -1.0
	for _, b := range budgets {
		limit := b.MaxLimit
		if b.OverrideMode == "forever" || b.OverrideMode == "cycles" && b.OverrideCycles > 0 {
			limit += b.OverrideAmount
		}
		if used := b.CurrentUsage / limit; limit > 0 && used > nearest {
			nearest = used
			*out = aikeys.Budget{Limit: limit, Spent: b.CurrentUsage, Period: b.ResetDuration}
			if at := b.resets(now); at.After(now) {
				out.Resets = at.UTC().Format(time.RFC3339)
			}
		}
	}
	return out
}

// resets is when the budget starts again, or zero. The gateway does not say, nor whether the budget follows the
// calendar; its last start tells: on the calendar that is midnight UTC on the first day of the period, else periods
// are counted from the budget's creation, a month as 30 days.
// shortcut: wrong for one period after "calendar aligned" is turned off, until the gateway gives that setting here.
func (b quotaBudget) resets(now time.Time) time.Time {
	last := b.LastReset.UTC()
	if last.Equal(last.Truncate(24 * time.Hour)) {
		switch {
		case b.ResetDuration == "1d":
			return last.AddDate(0, 0, 1)
		case b.ResetDuration == "1w" && last.Weekday() == time.Monday:
			return last.AddDate(0, 0, 7)
		case b.ResetDuration == "1M" && last.Day() == 1:
			return last.AddDate(0, 1, 0)
		case b.ResetDuration == "1Q" && last.Day() == 1:
			return last.AddDate(0, 3, 0)
		case b.ResetDuration == "1Y" && last.YearDay() == 1:
			return last.AddDate(1, 0, 0)
		}
	}
	period := rolling(b.ResetDuration)
	if period <= 0 || b.CreatedAt.IsZero() || now.Before(b.CreatedAt) {
		return time.Time{}
	}
	return b.CreatedAt.Add((now.Sub(b.CreatedAt)/period + 1) * period)
}

// rolling is the length of a period such as 1M, 7d or 12h as the gateway counts it, or 0, also for "never".
func rolling(period string) time.Duration {
	if period == "" {
		return 0
	}
	last := len(period) - 1
	if days := map[byte]int{'d': 1, 'w': 7, 'M': 30, 'Q': 90, 'Y': 365}[period[last]]; days > 0 {
		n, err := strconv.Atoi(period[:last])
		if err != nil || n > 100 { // also keeps it from overflowing
			return 0
		}
		return time.Duration(n*days) * 24 * time.Hour
	}
	d, _ := time.ParseDuration(period)
	return d
}
