package egress

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/faetschi/agentruntime/internal/aikeys"
)

const (
	budgetWait = 2 * time.Second // the key list waits this long at most for the gateway
	budgetFor  = 30 * time.Second
	// A real answer has about 1 KB for a model with its own budget and 250 bytes for a used one. In memory a hostile
	// one is 40 times as long.
	maxQuota = 256 << 10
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

	// A token limit on the calendar is only put on it at its first start there. Until then its last start is its creation.
	lateStart bool

	// What was used since its last start, only given for the whole key's budgets.
	Models []struct {
		Provider string  `json:"provider"`
		Model    string  `json:"model"`
		Tokens   int64   `json:"total_tokens"`
		Cost     float64 `json:"total_cost"`
	} `json:"per_model_usage"`
}

// quotaTokens is what the gateway calls a rate limit. It can limit tokens, requests or both.
type quotaTokens struct {
	MaxLimit      float64   `json:"token_max_limit"` // missing without one
	CurrentUsage  float64   `json:"token_current_usage"`
	ResetDuration string    `json:"token_reset_duration"`
	LastReset     time.Time `json:"token_last_reset"`
	CreatedAt     time.Time `json:"created_at"`
}

// quotaLimits are of the whole key, of a provider or of a model.
type quotaLimits struct {
	Provider string `json:"provider"`   // missing for the whole key, and for a model of any provider
	Model    string `json:"model_name"` // only for a model

	Budgets []quotaBudget `json:"budgets"`
	Tokens  *quotaTokens  `json:"rate_limit"`
}

type quota struct {
	quotaLimits               // of all the key's requests; the budgets are [] without one
	Providers   []quotaLimits `json:"provider_configs"`
	Models      []quotaLimits `json:"model_configs"`
}

// budgetAnswer has no budget when the gateway gave none.
type budgetAnswer struct {
	budget, tokens *aikeys.Budget
	limited        []quotaLimits   // the providers and models with a token limit of their own
	priced         map[string]bool // of the models used: whether the gateway counted money for them
	until          time.Time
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
				e.budget(ctx, entry.Name, secrets[entry.Name]).describe(entry)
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

// describe writes the answer into the list.
func (a budgetAnswer) describe(entry *aikeys.Entry) {
	entry.Budget, entry.Tokens, entry.BudgetError = a.budget, a.tokens, a.budget == nil
	if a.budget == nil || a.budget.Limit == 0 || a.tokens != nil && !a.tokens.Partial {
		return
	}
	for _, model := range slices.Sorted(maps.Keys(a.priced)) {
		if !a.priced[model] && !a.stops(model) {
			entry.NoPrice = append(entry.NoPrice, model)
		}
	}
	for _, model := range entry.Use {
		if _, used := a.priced[model]; !used && strings.Contains(model, "/") && !a.stops(model) {
			entry.PriceUnknown = append(entry.PriceUnknown, model)
		}
	}
}

// stops says whether a model, given as <provider>/<model>, has a token limit of its own or of its provider.
func (a budgetAnswer) stops(name string) bool {
	provider, model, _ := strings.Cut(name, "/")
	return slices.ContainsFunc(a.limited, func(l quotaLimits) bool {
		return (l.Provider == "" || l.Provider == provider) && (l.Model == "" || l.Model == model)
	})
}

func (e *egress) budget(ctx context.Context, name, secret string) budgetAnswer {
	e.budgetsMu.Lock()
	known, ok := e.budgets[secret]
	e.budgetsMu.Unlock()
	if ok && time.Now().Before(known.until) {
		return known
	}
	a, reason := e.askBudget(ctx, secret)
	if a.budget == nil {
		slog.Warn("asking the gateway for a budget", "key", name, "reason", reason)
	}
	e.budgetsMu.Lock()
	defer e.budgetsMu.Unlock()
	a.until = time.Now().Add(budgetFor)
	e.budgets[secret] = a
	return a
}

func (e *egress) askBudget(ctx context.Context, secret string) (a budgetAnswer, reason string) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, gatewayURL+"/api/governance/virtual-keys/quota", nil)
	if err != nil {
		return a, "bad request"
	}
	req.Header.Set("X-Bf-Vk", secret)
	res, err := e.toGateway.RoundTrip(req) // no client: it would follow a redirect, with the key
	if err != nil {
		return a, "no answer"
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return a, strconv.Itoa(res.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, maxQuota+1))
	if err != nil {
		return a, "no answer"
	}
	if len(raw) > maxQuota {
		return a, "answer too long"
	}
	e.budgetsMu.Lock() // one answer at a time, as this multiplies its size
	defer e.budgetsMu.Unlock()
	var q quota
	if json.Unmarshal(raw, &q) != nil || q.Budgets == nil {
		return a, "unexpected answer"
	}
	return q.show(time.Now()), ""
}

// show chooses the budget nearest to its limit, and so the token limit.
func (q quota) show(now time.Time) budgetAnswer {
	a := budgetAnswer{budget: &aikeys.Budget{}, priced: map[string]bool{}}
	parts := slices.Concat(q.Providers, q.Models)
	var budgets, tokens []quotaBudget
	for _, p := range parts {
		budgets, tokens = append(budgets, p.Budgets...), append(tokens, p.tokens()...)
		if p.tokens() != nil {
			a.limited = append(a.limited, p)
		}
	}
	if b := nearest(q.Budgets, budgets, now); b != nil {
		a.budget = b
	}
	a.tokens = nearest(q.tokens(), tokens, now)
	for _, b := range q.Budgets {
		for _, m := range b.Models {
			if m.Tokens > 0 {
				name := m.Provider + "/" + m.Model
				a.priced[name] = a.priced[name] || m.Cost > 0
			}
		}
	}
	return a
}

// tokens is the token limit in the form of a budget, or none.
func (l quotaLimits) tokens() []quotaBudget {
	if l.Tokens == nil || l.Tokens.MaxLimit <= 0 { // one for requests only
		return nil
	}
	t := *l.Tokens
	return []quotaBudget{{MaxLimit: t.MaxLimit, CurrentUsage: t.CurrentUsage, ResetDuration: t.ResetDuration, LastReset: t.LastReset, CreatedAt: t.CreatedAt, lateStart: true}}
}

// nearest is the budget nearest to its limit, of those for the whole key. Only without one, of those for a provider or
// model: what such a budget has spent is not what the key has spent. It is nil if there is none at all.
func nearest(whole, parts []quotaBudget, now time.Time) (out *aikeys.Budget) {
	budgets := whole
	if len(whole) == 0 {
		budgets = parts
	}
	most := -1.0
	for _, b := range budgets {
		limit := b.MaxLimit
		if b.OverrideMode == "forever" || b.OverrideMode == "cycles" && b.OverrideCycles > 0 {
			limit += b.OverrideAmount
		}
		if used := b.CurrentUsage / limit; limit > 0 && used > most {
			most = used
			out = &aikeys.Budget{Limit: limit, Spent: b.CurrentUsage, Period: b.ResetDuration, Partial: len(whole) == 0}
			if at, expected := b.resets(now); at.After(now) {
				out.Resets, out.ResetsExpected = at.UTC().Format(time.RFC3339), expected
			}
		}
	}
	return out
}

// resets is when the budget starts again, or zero. The gateway does not say, nor whether the budget follows the
// calendar; its last start tells: on the calendar that is midnight UTC on the first day of the period, else periods
// are counted from the budget's creation, a month as 30 days. Then it is only expected if the period could follow the
// calendar: that may have been turned on since.
// shortcut: wrong until the next start after that setting is changed, on or off, until the gateway gives it here.
func (b quotaBudget) resets(now time.Time) (at time.Time, expected bool) {
	start, end := calendar(b.ResetDuration, b.LastReset.UTC())
	first := b.LastReset.Before(b.CreatedAt.Add(rolling(b.ResetDuration)))
	if !end.IsZero() && (start.Equal(b.LastReset) || b.lateStart && first && end.After(now)) {
		return end, !start.Equal(b.LastReset)
	}
	period := rolling(b.ResetDuration)
	if period <= 0 || b.CreatedAt.IsZero() || now.Before(b.CreatedAt) {
		return time.Time{}, false
	}
	return b.CreatedAt.Add((now.Sub(b.CreatedAt)/period + 1) * period), !end.IsZero()
}

// calendar is the period of the calendar that t is in, or zero for one that can't follow it. A quarter may start with
// any month.
func calendar(period string, t time.Time) (start, end time.Time) {
	y, m, d := t.Date()
	day := func(y int, m time.Month, d int) time.Time { return time.Date(y, m, d, 0, 0, 0, 0, time.UTC) }
	switch period {
	case "1d":
		return day(y, m, d), day(y, m, d+1)
	case "1w":
		monday := d - (int(t.Weekday())+6)%7
		return day(y, m, monday), day(y, m, monday+7)
	case "1M":
		return day(y, m, 1), day(y, m+1, 1)
	case "1Q":
		return day(y, m, 1), day(y, m+3, 1)
	case "1Y":
		return day(y, 1, 1), day(y+1, 1, 1)
	}
	return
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
