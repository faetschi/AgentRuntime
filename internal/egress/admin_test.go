package egress

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/faetschi/agentruntime/internal/aikeys"
)

func TestKeyAdmin(t *testing.T) {
	logs := captureLogs(t)
	e, _ := setup(t, "default-secret", "test", func(http.ResponseWriter, *http.Request) {})
	if err := e.keys.Set("team", aikeys.Key{Provider: aikeys.Anthropic, Secret: "team-secret"}); err != nil {
		t.Fatal(err)
	}
	url := aiServer(t, e)
	auth := "Bearer " + secret.KeyAdmin()

	for _, header := range [][]string{
		nil,
		{"Authorization", "Bearer " + secret.LLMToken("it")}, // an instance's own token
		{"Authorization", "Bearer " + secret.Manager()},
		{"Authorization", secret.KeyAdmin()},
		{"X-Api-Key", secret.KeyAdmin()},
	} {
		for _, call := range [][2]string{{"GET", aikeys.ListPath}, {"POST", aikeys.AssignPath}, {"POST", aikeys.SavePath}, {"POST", aikeys.RemovePath}, {"GET", "/_agentruntime/x"}} {
			if status, out := send(t, url, call[0], call[1], header...); status != 401 || strings.Contains(out, "team") {
				t.Errorf("%v %v: %d %s", header, call, status, out)
			}
		}
	}
	// Nothing gives a key out.
	for _, call := range [][2]string{{"POST", aikeys.ListPath}, {"GET", aikeys.AssignPath}, {"GET", aikeys.SavePath}, {"GET", aikeys.RemovePath}, {"PUT", aikeys.ListPath}, {"GET", "/_agentruntime/keys/team"}} {
		if status, _ := send(t, url, call[0], call[1], "Authorization", auth); status != 404 {
			t.Errorf("%v: %d", call, status)
		}
	}

	c := aikeys.Client{BaseURL: url, Token: secret.KeyAdmin()}
	ctx := context.Background()
	reopen, err := c.Assign(ctx, "it", "team")
	if err != nil || !reopen {
		t.Fatal("assign:", reopen, err)
	}
	if _, err := c.Assign(ctx, "legal", aikeys.None); err != nil {
		t.Fatal(err)
	}
	for _, bad := range [][2]string{{"it", "nope"}, {"Bad ID", "team"}, {"it", ""}} {
		if _, err := c.Assign(ctx, bad[0], bad[1]); err == nil {
			t.Errorf("assigned %v", bad)
		}
	}
	list, err := c.List(ctx)
	if err != nil || list.DefaultProvider != aikeys.OpenCode || len(list.Keys) != 2 || list.Keys[0].Name != "team" || list.Keys[0].Instances[0] != "it" || list.Keys[1].Name != aikeys.None {
		t.Fatal(list, err)
	}
	if _, out := send(t, url, "GET", aikeys.ListPath, "Authorization", auth); strings.Contains(out, "secret") {
		t.Fatal("the list shows a key:", out)
	}

	// Saving and deleting.
	lab := aikeys.Key{Provider: aikeys.Gateway, Secret: "lab-secret", Use: []string{"openai"}}
	if err := c.Save(ctx, "lab", lab, false); err != nil {
		t.Fatal(err)
	}
	for _, refused := range []error{
		c.Save(ctx, "lab", lab, false),
		c.Save(ctx, "nope", lab, true),
		c.Save(ctx, "x", aikeys.Key{Provider: aikeys.OpenCode, Secret: "x lab-secret"}, false),
		c.Save(ctx, "Pasted lab-secret", lab, false),
		c.Remove(ctx, "team", nil),
		c.Remove(ctx, "team", []string{"it", "legal"}),
	} {
		if refused == nil || strings.Contains(refused.Error(), "lab-secret") {
			t.Fatal(refused)
		}
	}
	if _, out := send(t, url, "POST", aikeys.SavePath, "Authorization", auth); !strings.Contains(out, "invalid request") {
		t.Fatal(out)
	}
	if err := c.Remove(ctx, "team", []string{"it"}); err != nil {
		t.Fatal(err)
	}
	if name, _, ok, err := e.keys.For("it"); name != aikeys.None || ok || err != nil {
		t.Fatal("after deleting its key:", name, ok, err)
	}
	if strings.Contains(logs.String(), "lab-secret") {
		t.Fatal("the log shows a key")
	}
	if strings.Contains(logs.String(), "team-secret") || strings.Contains(logs.String(), secret.KeyAdmin()) {
		t.Fatal("the log shows a secret")
	}
	if _, err := (aikeys.Client{BaseURL: url, Token: "wrong"}).List(ctx); err == nil {
		t.Fatal("listed with a wrong token")
	}
}
