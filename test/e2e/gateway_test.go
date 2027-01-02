//go:build e2e

package e2e

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/faetschi/agentruntime/internal/aikeys"
	"github.com/faetschi/agentruntime/internal/keys"
)

const (
	gatewayPort     = "8091"
	gatewayPassword = "e2e-only-gateway-password"
)

// gatewayAPI is what the gateway's web page calls, at the server's own address.
func gatewayAPI(t *testing.T, method, path, body string) string {
	t.Helper()
	req, err := http.NewRequest(method, "http://127.0.0.1:"+gatewayPort+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.SetBasicAuth("admin", gatewayPassword)
	req.Header.Set("Content-Type", "application/json")
	res, err := (&http.Client{Timeout: 30 * time.Second}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	out, _ := io.ReadAll(res.Body)
	if res.StatusCode >= 300 {
		t.Fatalf("%s %s: %d %.400s", method, path, res.StatusCode, out)
	}
	return string(out)
}

// testGateway sets up providers and two virtual keys as an admin would, and lets the agent in "it" work with them.
func testGateway(t *testing.T, ada *person) {
	for name, path := range map[string]string{"anthropic": "", "openai": "", "gemini": "/v1beta", "office": ""} {
		custom := ""
		if name == "office" { // an OpenAI-compatible server of one's own; closed until it says which routes
			custom = `,"custom_provider_config":{"base_provider_type":"openai"},"passthrough":{"allowed_routes":[{"methods":["POST"],"path":"/v1/chat/completions"}]}`
		}
		gatewayAPI(t, "POST", "/api/providers", `{"provider":"`+name+`","network_config":{"base_url":"https://fakeai:8000`+path+`","allow_private_network":true},"proxy_config":{"type":"environment"}`+custom+`}`)
		gatewayAPI(t, "POST", "/api/providers/"+name+"/keys", `{"name":"e2e-`+name+`","value":"real-provider-key","models":["*"],"weight":1}`)
	}
	virtualKey := func(name, limits string) string {
		var configs []string
		for _, p := range []string{"anthropic", "openai", "gemini", "office"} {
			configs = append(configs, `{"provider":"`+p+`","allowed_models":["*"],"key_ids":["*"],"weight":1}`)
		}
		var out struct {
			Key struct{ Value string } `json:"virtual_key"`
		}
		answer := gatewayAPI(t, "POST", "/api/governance/virtual-keys", `{"name":"`+name+`","is_active":true,"calendar_aligned":true,`+
			limits+`,"provider_configs":[`+strings.Join(configs, ",")+`]}`)
		if err := json.Unmarshal([]byte(answer), &out); err != nil || !strings.HasPrefix(out.Key.Value, "sk-bf-") {
			t.Fatalf("no virtual key: %v", err)
		}
		return out.Key.Value
	}
	key := func(stdin string, args ...string) {
		t.Helper()
		if out, err := docker(stdin, append([]string{"exec", "-i", "agentruntime-egress", "agentruntime", "key"}, args...)...); err != nil {
			t.Fatal(out)
		}
	}
	add := func(name, value string) {
		key(value+"\n", "add", name, "--gateway", "--use", "anthropic", "--use", "openai", "--use", "google", "--use", "office/local-model")
	}
	dollars := func(limit string) string { return `"budgets":[{"max_limit":` + limit + `,"reset_duration":"1M"}]` }
	team, poor := virtualKey("team", dollars("100")), virtualKey("poor", dollars("0.0005"))
	add("team-gateway", team)
	add("poor-gateway", poor)
	key("", "assign", "it", "team-gateway")
	admin(t, "", "instance", "stop", "it")
	token, ok := ada.open("it")
	if !ok {
		t.Fatal("cannot open it with a gateway key")
	}
	script, err := os.ReadFile("agent.mjs")
	if err != nil {
		t.Fatal(err)
	}
	turn := func(provider, model, want string) (string, error) {
		return docker(string(script), "exec", "-i", "-e", "PI_TOKEN="+token, "-e", "WANT="+want, "-e", "PROVIDER="+provider, "-e", "MODEL="+model, "ar-i-it", "node", "-")
	}
	// Anthropic Messages, OpenAI Responses, Gemini and Chat Completions.
	for _, m := range [][2]string{{"Anthropic", "claude-sonnet-4-6"}, {"OpenAI", "gpt-5.4"}, {"Google", "gemini-2.5-pro"}, {"gw-office", "local-model"}} {
		if out, err := turn(m[0], m[1], "hello-from-it"); err != nil {
			t.Errorf("%s: %s", m[1], out)
		}
	}
	for _, name := range []string{"egress", "gateway"} {
		if out, err := docker("", "exec", "agentruntime-"+name, "wget", "-T", "5", "-qO-", "--no-check-certificate", "https://fakeai:8000/v1/models"); err == nil {
			t.Errorf("%s has a way around the company proxy: %s", name, out)
		}
	}
	for _, secret := range []string{team, "real-provider-key"} {
		if out, err := inside("it", "grep -rqsF "+secret+" /proc/*/environ /run/agentruntime /etc/pi ~"); err == nil {
			t.Error("a gateway secret is in the instance", out)
		}
	}
	if out, err := inside("it", "curl -sf -m 5 --noproxy '*' http://agentruntime-gateway:8080/health || curl -sf -m 5 http://agentruntime-gateway:8080/health"); err == nil {
		t.Error("the instance reaches the gateway directly:", out)
	}
	if out, err := docker("", "exec", "agentruntime-edge", "wget", "-T", "5", "-qO-", "http://agentruntime-gateway:8080/health"); err == nil {
		t.Error("edge reaches the gateway:", out)
	}
	eventually(t, 30*time.Second, "the request log names the team", func() bool {
		return strings.Contains(gatewayAPI(t, "GET", "/api/logs?limit=50", ""), `"virtual_key_name":"team"`)
	})
	// Its own site is out of reach here, so these prices are the ones we ship.
	if out, _ := docker("", "logs", "agentruntime-gateway"); !strings.Contains(out, "failed to fetch pricing from URL, falling back") {
		t.Error("the gateway reached getbifrost.ai, so this doesn't test a start without it")
	}
	eventually(t, 30*time.Second, "a cost for each provider's model, none for the one without a price", func() bool {
		var log struct {
			Logs []struct {
				Model string
				Cost  float64
			}
		}
		if err := json.Unmarshal([]byte(gatewayAPI(t, "GET", "/api/logs?limit=50", "")), &log); err != nil {
			t.Fatal(err)
		}
		cost := map[string]float64{}
		for _, l := range log.Logs {
			cost[l.Model] += l.Cost
		}
		return cost["claude-sonnet-4-6"] > 0 && cost["gpt-5.4"] > 0 && cost["gemini-2.5-pro"] > 0 && cost["local-model"] == 0
	})
	// What the admin page gets, asked the way edge does. poor-gateway has not been used yet.
	secret, err := docker("", "exec", "agentruntime-edge", "printenv", "AGENTRUNTIME_SECRET")
	if err != nil {
		t.Fatal("no secret in edge")
	}
	eventually(t, 60*time.Second, "the key's budget shows what was spent", func() bool {
		out, err := docker("", "exec", "agentruntime-edge", "sh", "-c", `wget -T 10 -qO- --header "Authorization: Bearer $1" http://egress-admin:3129/_agentruntime/keys`, "sh", keys.Secret(secret).KeyAdmin())
		if err != nil {
			t.Fatal(out)
		}
		var list aikeys.Listing
		if err := json.Unmarshal([]byte(out), &list); err != nil {
			t.Fatal(err)
		}
		budgets := map[string]aikeys.Budget{}
		var noPrice []string
		for _, k := range list.Keys {
			if k.Name == "team-gateway" {
				noPrice = k.NoPrice
			}
			if k.Budget != nil {
				budgets[k.Name] = *k.Budget
			}
		}
		used, poor := budgets["team-gateway"], budgets["poor-gateway"]
		now := time.Now().UTC()
		next := time.Date(now.Year(), now.Month()+1, 1, 0, 0, 0, 0, time.UTC).Format(time.RFC3339)
		return used.Limit == 100 && used.Spent > 0 && used.Spent < 1 && used.Period == "1M" && used.Resets == next && poor.Limit == 0.0005 && poor.Spent == 0 &&
			slices.Equal(noPrice, []string{"office/local-model"})
	})
	if out, _ := docker("", "exec", "agentruntime-gateway", "sh", "-c", "grep -l -a -F 'Run the check command' /app/data/*"); out != "" {
		t.Error("a prompt is stored:", out)
	}

	// Same models, another budget: it takes effect with the next request. The tool call goes through and costs more
	// than the budget, so the answer after it is refused with a message the person sees.
	key("", "assign", "it", "poor-gateway")
	if out, err := turn("Anthropic", "claude-sonnet-4-6", "hello-from-it"); err == nil || !strings.Contains(out, "Budget exceeded") {
		t.Errorf("a reached budget: %v %s", err, out)
	}
	// A model without a price never reaches a budget in money. The token limit stops it, and the admin sees why.
	add("token-gateway", virtualKey("token", dollars("100")+`,"rate_limit":{"token_max_limit":400,"token_reset_duration":"1M"}`))
	key("", "assign", "it", "token-gateway")
	if out, err := turn("gw-office", "local-model", "hello-from-it"); err == nil || !strings.Contains(out, "token limit exceeded (442/400") {
		t.Errorf("a reached token limit: %v %s", err, out)
	}
	boss := newPerson(t)
	boss.login("root", pass)
	eventually(t, 60*time.Second, "the key's page says that the tokens are used up, not the money", func() bool {
		_, body := boss.do("GET", origin(domain)+"/admin/keys/token-gateway", "", "", "")
		return strings.Contains(body, "<strong>$0</strong> of $100") && strings.Contains(body, "<strong>442</strong> of 400 tokens") && strings.Contains(body, "Used up") &&
			!strings.Contains(body, "may have no price")
	})
	key("", "assign", "it", "default")
}
