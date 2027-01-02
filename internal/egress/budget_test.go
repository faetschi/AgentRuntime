package egress

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/faetschi/agentruntime/internal/aikeys"
)

func TestBudgets(t *testing.T) {
	logs := captureLogs(t)
	var mu sync.Mutex
	asked := map[string]int{}
	hang := make(chan struct{})
	e, f := setup(t, realKey, "", func(w http.ResponseWriter, r *http.Request) {
		key := r.Header.Get("X-Bf-Vk")
		mu.Lock()
		asked[key]++
		mu.Unlock()
		if r.Method != "GET" || r.URL.RequestURI() != "/api/governance/virtual-keys/quota" || r.Host != "agentruntime-gateway:8080" {
			t.Errorf("asked %s %s %s", r.Method, r.Host, r.URL)
		}
		switch key {
		case "sk-bf-good":
			io.WriteString(w, `{"budgets":[{"max_limit":100,"current_usage":12.5,"reset_duration":"1M"}],"rate_limit":{"token_max_limit":5000,"token_current_usage":4000,"token_reset_duration":"1w"}}`)
		case "sk-bf-free":
			io.WriteString(w, `{"budgets":[]}`)
		case "sk-bf-hangs":
			<-hang
		case "sk-bf-moved":
			http.Redirect(w, r, "http://example.com/", http.StatusTemporaryRedirect)
		case "sk-bf-other":
			io.WriteString(w, `{}`)
		default:
			http.Error(w, "no key "+key, 401)
		}
	})
	defer close(hang)
	set := func(name, provider, secret string) {
		k := aikeys.Key{Provider: provider, Secret: secret}
		if provider == aikeys.Gateway {
			k.Use = []string{"openai"}
		}
		if err := e.keys.Set(name, k); err != nil {
			t.Fatal(err)
		}
	}
	set("plain", aikeys.Anthropic, "plain-secret")
	for _, name := range []string{"good", "free", "hangs", "moved", "other", "gone"} {
		set(name, aikeys.Gateway, "sk-bf-"+name)
	}
	url := aiServer(t, e)

	// An instance's token opens none of it, and doesn't make egress ask.
	for _, path := range []string{aikeys.ListPath, "/gateway/api/governance/virtual-keys/quota", "/api/governance/virtual-keys/quota"} {
		if status, out := send(t, url, "GET", path, "Authorization", "Bearer "+secret.LLMToken("it")); status != 401 && status != 404 || len(asked) != 0 {
			t.Fatal(path, status, out, asked)
		}
	}

	c := aikeys.Client{BaseURL: url, Token: secret.KeyAdmin()}
	start := time.Now()
	list, err := c.List(context.Background())
	if took := time.Since(start); err != nil || took > 2*budgetWait {
		t.Fatal(took, err)
	}
	for _, k := range list.Keys {
		switch k.Name {
		case "plain":
			if k.Budget != nil || k.BudgetError {
				t.Errorf("%+v", k)
			}
		case "good":
			if k.Budget == nil || *k.Budget != (aikeys.Budget{Limit: 100, Spent: 12.5, Period: "1M"}) || k.BudgetError ||
				k.Tokens == nil || *k.Tokens != (aikeys.Budget{Limit: 5000, Spent: 4000, Period: "1w"}) {
				t.Errorf("%+v %+v", k, k.Budget)
			}
		case "free":
			if k.Budget == nil || *k.Budget != (aikeys.Budget{}) || k.BudgetError || k.Tokens != nil {
				t.Errorf("%+v %+v", k, k.Budget)
			}
		default:
			if k.Budget != nil || !k.BudgetError {
				t.Errorf("%+v %+v", k, k.Budget)
			}
		}
	}
	// The next list has the same answers without asking, failures too.
	start = time.Now()
	again, err := c.List(context.Background())
	if err != nil || time.Since(start) > budgetWait/2 || len(again.Keys) != 7 {
		t.Fatal(time.Since(start), err)
	}
	set("good", aikeys.Gateway, "sk-bf-free") // but a replaced key has no old answer
	if again, err = c.List(context.Background()); err != nil || again.Keys[2].Name != "good" || again.Keys[2].Budget == nil || again.Keys[2].Budget.Limit != 0 {
		t.Fatal(again, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(asked) != 6 {
		t.Error("asked for", asked)
	}
	for key, n := range asked {
		if n != 1 {
			t.Error(key, "asked", n, "times")
		}
	}
	if slices.ContainsFunc(f.dialed, func(a string) bool { return a != "agentruntime-gateway:8080" }) {
		t.Error("dialed", f.dialed)
	}
	if strings.Contains(logs.String(), "sk-bf-") || strings.Contains(logs.String(), "plain-secret") {
		t.Error("the log shows a key")
	}
	for secret, answer := range e.budgets {
		answer.until = time.Now().Add(-time.Second)
		e.budgets[secret] = answer
	}
	if err := e.addBudgets(nil); err != nil || len(e.budgets) != 0 {
		t.Error("old answers are kept", err)
	}
}

// A broken gateway must not use up the memory egress needs for everyone's AI.
func TestBudgetAnswerSize(t *testing.T) {
	captureLogs(t)
	const budget = `{"id":"b92bb8e5-8f13-42ff-878f-2f3c8272e8bb","max_limit":2,"reset_duration":"1M","last_reset":"2026-12-31T17:25:20.192085559Z","current_usage":0.018000000000000002,"model_config_id":"ff4ef301-f223-48a7-8e71-d1dfc981219e","config_hash":"","created_at":"2026-12-31T17:25:20.192085559Z","updated_at":"2026-12-31T17:25:20.192085559Z"`
	list := func(n int, s string) string { return "[" + strings.TrimSuffix(strings.Repeat(s+",", n), ",") + "]" }
	// 100 models, each with its own budget and used: the gateway gives model budgets twice, and each model's use in
	// each of the key's budgets.
	model := `{"model_name":"claude-sonnet-4-6-20260101","provider":"anthropic","budgets":[` + budget + `}]}`
	used := budget + `,"per_model_usage":` + list(100, `{"model":"claude-sonnet-4-6-20260101","provider":"anthropic","total_requests":123456,"total_tokens":1234567890,"total_cost":1234.567890123456,"input_cost":1234.567890123456,"output_cost":1234.567890123456,"additional_cost":0}`) + "}"
	big := `{"budgets":` + list(2, used) + `,"provider_configs":[{"model_budgets":` + list(100, model) + `}],"model_configs":` + list(100, model) + `}`
	for name, c := range map[string]struct {
		answer string
		ok     bool
	}{
		"many models":     {big, true},
		"longest":         {`{"budgets":[]}` + strings.Repeat(" ", maxQuota-14), true},
		"longer":          {`{"budgets":[]}` + strings.Repeat(" ", maxQuota-13), false},
		"4 MB of nothing": {`{"budgets":` + list(4<<20/3, "{}") + `}`, false},
	} {
		e, _ := setup(t, realKey, "", func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, c.answer) })
		if a, reason := e.askBudget(context.Background(), "sk-bf-x"); (a.budget != nil) != c.ok {
			t.Errorf("%s, %d KB: %+v %s", name, len(c.answer)>>10, a.budget, reason)
		}
	}
	t.Log("a real answer with 100 models has", len(big)>>10, "KB")
}

func TestShownBudget(t *testing.T) {
	now := time.Date(2027, 1, 20, 12, 0, 0, 0, time.UTC)
	const made = `"created_at":"2026-12-31T17:25:19.8Z"`
	for name, c := range map[string]struct {
		answer string
		want   aikeys.Budget
	}{
		"the nearest of the whole key's, not a provider's": {
			`{"budgets":[{"max_limit":100,"current_usage":50,"reset_duration":"1M"},{"max_limit":5,"current_usage":4,"reset_duration":"1d"},{"max_limit":9,"current_usage":1,"reset_duration":"1w"}],
			"provider_configs":[{"budgets":[{"max_limit":1,"current_usage":1}]}]}`, aikeys.Budget{Limit: 5, Spent: 4, Period: "1d"}},
		"only for parts": {
			`{"budgets":[],"provider_configs":[{},{"budgets":[{"max_limit":10,"current_usage":1}]}],"model_configs":[{"budgets":[{"max_limit":2,"current_usage":1}]}]}`, aikeys.Budget{Limit: 2, Spent: 1, Partial: true}},
		"more for a time": {
			`{"budgets":[{"max_limit":10,"current_usage":11,"override_amount":5,"override_mode":"cycles","override_cycles_remaining":1}]}`, aikeys.Budget{Limit: 15, Spent: 11}},
		"that time is over": {
			`{"budgets":[{"max_limit":10,"override_amount":5,"override_mode":"cycles"}]}`, aikeys.Budget{Limit: 10}},
		"calendar month": {
			`{"budgets":[{"max_limit":10,"reset_duration":"1M","last_reset":"2027-01-01T00:00:00Z",` + made + `}]}`, aikeys.Budget{Limit: 10, Period: "1M", Resets: "2027-02-01T00:00:00Z"}},
		"calendar week": {
			`{"budgets":[{"max_limit":10,"reset_duration":"1w","last_reset":"2027-01-18T00:00:00Z",` + made + `}]}`, aikeys.Budget{Limit: 10, Period: "1w", Resets: "2027-01-25T00:00:00Z"}},
		"calendar turned on since, or never": {
			`{"budgets":[{"max_limit":10,"reset_duration":"1M","last_reset":"2027-01-10T08:00:00Z","created_at":"2027-01-10T08:00:00Z"}]}`, aikeys.Budget{Limit: 10, Period: "1M", Resets: "2027-02-09T08:00:00Z", ResetsExpected: true}},
		"30 days from its creation": {
			`{"budgets":[{"max_limit":10,"reset_duration":"1M","last_reset":"2026-12-31T17:25:19.8Z",` + made + `}]}`, aikeys.Budget{Limit: 10, Period: "1M", Resets: "2027-01-30T17:25:19Z", ResetsExpected: true}},
		"the third period": {
			`{"budgets":[{"max_limit":10,"reset_duration":"7d","last_reset":"2027-01-14T17:25:19.8Z",` + made + `}]}`, aikeys.Budget{Limit: 10, Period: "7d", Resets: "2027-01-21T17:25:19Z"}},
		"never": {
			`{"budgets":[{"max_limit":10,"reset_duration":"never","last_reset":"2026-12-31T17:25:19.8Z",` + made + `}]}`, aikeys.Budget{Limit: 10, Period: "never"}},
		"not started again yet": {
			`{"budgets":[{"max_limit":10,"reset_duration":"1M","last_reset":"2026-12-01T00:00:00Z",` + made + `}]}`, aikeys.Budget{Limit: 10, Period: "1M"}},
	} {
		var q quota
		if err := json.Unmarshal([]byte(c.answer), &q); err != nil {
			t.Fatal(name, err)
		}
		if got := q.show(now).budget; *got != c.want {
			t.Errorf("%s: %+v", name, *got)
		}
	}
}

func TestTokenLimit(t *testing.T) {
	now := time.Date(2027, 1, 20, 12, 0, 0, 0, time.UTC)
	limit := func(rest string) string {
		return `{"budgets":[],"rate_limit":{"token_max_limit":1000,"token_current_usage":442,` + rest + `}}`
	}
	for name, c := range map[string]struct {
		answer string
		want   *aikeys.Budget
	}{
		"none":              {`{"budgets":[],"rate_limit":null}`, nil},
		"only for requests": {`{"budgets":[],"rate_limit":{"request_max_limit":5,"request_reset_duration":"1M","token_current_usage":442}}`, nil},
		"on the calendar":   {limit(`"token_reset_duration":"1M","token_last_reset":"2027-01-01T00:00:00Z"`), &aikeys.Budget{Limit: 1000, Spent: 442, Period: "1M", Resets: "2027-02-01T00:00:00Z"}},
		// As real ones are: the calendar is not in them yet, and nothing says whether it will be.
		"new, by month": {limit(`"token_reset_duration":"1M","token_last_reset":"2027-01-10T09:45:08.5Z","created_at":"2027-01-10T09:45:08.5Z"`),
			&aikeys.Budget{Limit: 1000, Spent: 442, Period: "1M", Resets: "2027-02-01T00:00:00Z", ResetsExpected: true}},
		"new, by week": {limit(`"token_reset_duration":"1w","token_last_reset":"2027-01-19T09:45:08.5Z","created_at":"2027-01-19T09:45:08.5Z"`),
			&aikeys.Budget{Limit: 1000, Spent: 442, Period: "1w", Resets: "2027-01-25T00:00:00Z", ResetsExpected: true}},
		"not on the calendar, as it did not start again on the 1st": {limit(`"token_reset_duration":"1M","token_last_reset":"2026-12-28T09:45:08Z","created_at":"2026-12-28T09:45:08Z"`),
			&aikeys.Budget{Limit: 1000, Spent: 442, Period: "1M", Resets: "2027-01-27T09:45:08Z", ResetsExpected: true}},
		"not on the calendar, in its second period": {limit(`"token_reset_duration":"1M","token_last_reset":"2027-01-10T09:45:08Z","created_at":"2026-12-11T09:45:08Z"`),
			&aikeys.Budget{Limit: 1000, Spent: 442, Period: "1M", Resets: "2027-02-09T09:45:08Z", ResetsExpected: true}},
		"a provider's, as the key's own is only for requests": {
			`{"budgets":[],"rate_limit":{"request_max_limit":5},"provider_configs":[{"rate_limit":{"token_max_limit":1000,"token_current_usage":2000}}]}`,
			&aikeys.Budget{Limit: 1000, Spent: 2000, Partial: true}},
		"by hour": {limit(`"token_reset_duration":"1h","token_last_reset":"2027-01-20T11:30:00Z","created_at":"2027-01-10T09:30:00Z"`),
			&aikeys.Budget{Limit: 1000, Spent: 442, Period: "1h", Resets: "2027-01-20T12:30:00Z"}},
		"the nearest of a provider's and a model's": {
			`{"budgets":[],"rate_limit":null,"provider_configs":[{"rate_limit":{"token_max_limit":1000,"token_current_usage":1}}],"model_configs":[{"rate_limit":{"token_max_limit":50,"token_current_usage":9}}]}`,
			&aikeys.Budget{Limit: 50, Spent: 9, Partial: true}},
	} {
		var q quota
		if err := json.Unmarshal([]byte(c.answer), &q); err != nil {
			t.Fatal(name, err)
		}
		if got := q.show(now).tokens; (got == nil) != (c.want == nil) || got != nil && *got != *c.want {
			t.Errorf("%s: %+v", name, got)
		}
	}
}

// Money does not stop a model without a price. Only what the gateway counted tells whether it has one.
func TestModelsWithoutPrice(t *testing.T) {
	use := []string{"openai", "office/new", "office/free", "office/paid"}
	const spent = `"per_model_usage":[{"model":"free","provider":"office","total_tokens":442,"total_cost":0},{"model":"paid","provider":"office","total_tokens":442,"total_cost":0.01},
		{"model":"gpt-99","provider":"openai","total_tokens":5,"total_cost":0},{"model":"refused","provider":"openai","total_tokens":0,"total_cost":0}]`
	for name, c := range map[string]struct {
		answer           string
		noPrice, unknown []string
	}{
		"money only":            {`{"budgets":[{"max_limit":10,` + spent + `}]}`, []string{"office/free", "openai/gpt-99"}, []string{"office/new"}},
		"another start":         {`{"budgets":[{"max_limit":10,` + spent + `},{"max_limit":5,"per_model_usage":[{"model":"free","provider":"office","total_tokens":9,"total_cost":0.1}]}]}`, []string{"openai/gpt-99"}, []string{"office/new"}},
		"money for a part only": {`{"budgets":[],"provider_configs":[{"budgets":[{"max_limit":10}]}]}`, nil, use[1:]},
		"a token limit too":     {`{"budgets":[{"max_limit":10,` + spent + `}],"rate_limit":{"token_max_limit":1000}}`, nil, nil},
		"a token limit for another provider": {`{"budgets":[{"max_limit":10,` + spent + `}],"provider_configs":[{"provider":"anthropic","rate_limit":{"token_max_limit":1000}},{"provider":"office","rate_limit":{"request_max_limit":5}}]}`,
			[]string{"office/free", "openai/gpt-99"}, []string{"office/new"}},
		"a token limit for its provider": {`{"budgets":[{"max_limit":10,` + spent + `}],"provider_configs":[{"provider":"office","rate_limit":{"token_max_limit":1000}}]}`, []string{"openai/gpt-99"}, nil},
		"a token limit for one model":    {`{"budgets":[{"max_limit":10,` + spent + `}],"model_configs":[{"provider":"office","model_name":"free","rate_limit":{"token_max_limit":1000}}]}`, []string{"openai/gpt-99"}, []string{"office/new"}},
		"a token limit for a model of any provider": {`{"budgets":[{"max_limit":10,` + spent + `}],"model_configs":[{"model_name":"gpt-99","rate_limit":{"token_max_limit":1000}}]}`,
			[]string{"office/free"}, []string{"office/new"}},
		"no budget": {`{"budgets":[]}`, nil, nil},
	} {
		var q quota
		if err := json.Unmarshal([]byte(c.answer), &q); err != nil {
			t.Fatal(name, err)
		}
		entry := aikeys.Entry{Use: use}
		q.show(time.Now()).describe(&entry)
		if !slices.Equal(entry.NoPrice, c.noPrice) || !slices.Equal(entry.PriceUnknown, c.unknown) {
			t.Errorf("%s: %v %v", name, entry.NoPrice, entry.PriceUnknown)
		}
	}
}
