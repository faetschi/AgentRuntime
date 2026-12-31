package edge

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/faetschi/agentruntime/internal/aikeys"
)

// realKeys is egress's store without the way to it.
type realKeys struct{ aikeys.Store }

func (k realKeys) List(context.Context) (aikeys.Listing, error) {
	list, err := k.Store.List()
	return aikeys.Listing{Keys: list}, err
}

func (k realKeys) Assign(_ context.Context, instance, key string) (bool, error) {
	return k.Reassign(instance, key)
}

func (k realKeys) Save(_ context.Context, name string, key aikeys.Key, replace bool) error {
	return k.Store.Save(name, key, replace)
}

func (k realKeys) Remove(_ context.Context, name string, inUse []string) error {
	return k.Store.Remove(name, inUse...)
}

func keySetup(t *testing.T) (*env, realKeys) {
	k := realKeys{aikeys.Store{Dir: t.TempDir()}}
	return setup(t, func(c *config) { c.keyStore = k }), k
}

func TestAdminKeys(t *testing.T) {
	var mu sync.Mutex
	var logs bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(writer(func(b []byte) (int, error) {
		mu.Lock()
		defer mu.Unlock()
		return logs.Write(b)
	}), nil)))
	defer slog.SetDefault(old)

	v, k := keySetup(t)
	ann := v.boss()
	const secret = "sk-very-secret"
	var seen []string // every answer and address
	try := func(status int, path string, form ...string) string {
		t.Helper()
		got, out := v.post(ann, path, append([]string{"secret", secret, "password", password}, form...)...)
		seen = append(seen, out)
		if got != status {
			t.Fatalf("POST %s %v: %d %s", path, form, got, out)
		}
		return out
	}
	uses := func(instance, name, want string) {
		t.Helper()
		n, key, _, err := k.For(instance)
		if err != nil || n != name || key.Secret != want {
			t.Fatalf("%s uses %q, %v", instance, n, err)
		}
	}

	// Refused, with what was typed but for the secrets. Nothing is stored.
	if out := try(401, "/admin/new-key", "name", "team", "provider", aikeys.Anthropic, "password", "wrong"); !strings.Contains(out, "not your password") ||
		!strings.Contains(out, `value="team"`) || !strings.Contains(out, "<option selected>anthropic") {
		t.Fatal(out)
	}
	try(401, "/admin/new-key", "name", "team", "provider", aikeys.Anthropic, "password", "")
	try(400, "/admin/new-key", "name", "Bad name", "provider", aikeys.Anthropic)
	try(400, "/admin/new-key", "name", "team", "provider", "other")
	try(400, "/admin/new-key", "name", "team", "provider", aikeys.Gateway)
	try(400, "/admin/new-key", "name", "team", "provider", aikeys.Anthropic, "secret", secret+" x")
	if out := try(400, "/admin/new-key", "name", "team", "provider", aikeys.Anthropic, "secret", strings.Repeat(secret, 400)); !strings.Contains(out, "too long") {
		t.Fatal(out)
	}
	// A key in the address is not taken.
	try(400, "/admin/new-key?secret=in-the-address", "name", "team", "provider", aikeys.Anthropic, "secret", "")
	if l, err := k.Store.List(); err != nil || len(l) != 0 {
		t.Fatal(l, err)
	}

	try(303, "/admin/new-key", "name", "team", "provider", aikeys.Anthropic, "secret", " "+secret+"\n")
	try(303, "/admin/new-key", "name", "budget", "provider", aikeys.Gateway, "use", "openai azure/gpt-x")
	try(400, "/admin/new-key", "name", "team", "provider", aikeys.OpenCode, "secret", secret+"-2")
	v.done(ann, "/admin/instances/it/key", "key", "team")
	uses("it", "team", secret)

	try(401, "/admin/keys/team/replace", "provider", aikeys.OpenCode, "secret", secret+"-2", "password", "wrong")
	uses("it", "team", secret)
	try(303, "/admin/keys/team/replace", "provider", aikeys.OpenCode, "secret", secret+"-2")
	uses("it", "team", secret+"-2")
	try(404, "/admin/keys/nope/replace", "provider", aikeys.OpenCode)
	if page := v.view(ann, "/admin/keys/budget/replace", 200); !strings.Contains(page, `value="openai azure/gpt-x"`) || !strings.Contains(page, "<option selected>gateway") {
		t.Fatal(page)
	}

	// Deleting one in use names who uses it and takes only that as confirmed.
	if page := v.view(ann, "/admin/keys/team/delete", 200); !strings.Contains(page, `name="instance" value="it"`) || !strings.Contains(page, "No company key") {
		t.Fatal(page)
	}
	try(409, "/admin/keys/team/delete")
	v.done(ann, "/admin/instances/legal/key", "key", "team") // meanwhile
	if out := try(409, "/admin/keys/team/delete", "instance", "it"); !strings.Contains(out, `value="legal"`) {
		t.Fatal(out)
	}
	uses("it", "team", secret+"-2")
	v.done(ann, "/admin/instances/legal/key", "key", "default")
	try(303, "/admin/keys/team/delete", "instance", "it")
	uses("it", aikeys.None, "")
	try(303, "/admin/keys/budget/delete")
	v.view(ann, "/admin/keys/none/delete", 404)

	v.logged("ann: key create team ", "ann: key create budget ", "ann: key replace team ", "ann: key delete team ", "ann: key assign none it", "ann: key delete budget ")
	changes := 0
	for _, l := range v.log() {
		if strings.HasPrefix(l, "ann: key ") && !strings.HasPrefix(l, "ann: key assign ") {
			changes++
		}
	}
	if changes != 5 {
		t.Error("a refused change is in the audit log:", v.log())
	}

	for _, p := range []string{"/admin", "/admin/keys", "/admin/audit", "/admin/new-key"} {
		seen = append(seen, v.view(ann, p, 200))
	}
	mu.Lock()
	seen = append(append(seen, logs.String()), v.log()...)
	mu.Unlock()
	for _, s := range seen {
		if strings.Contains(s, secret) || strings.Contains(s, password) {
			t.Fatal("shows a secret:", s)
		}
	}
}

// Two admins at once: of two who create one name, one is refused, and no change is lost.
func TestAdminKeysAtOnce(t *testing.T) {
	v, k := keySetup(t)
	ann := v.boss()
	var wg sync.WaitGroup
	status := make([]int, 4)
	for n := range status {
		name := []string{"same", "same", "one", "two"}[n]
		wg.Go(func() {
			status[n], _ = v.post(ann, "/admin/new-key", "name", name, "provider", aikeys.OpenCode, "secret", "s", "password", password)
		})
	}
	wg.Wait()
	if status[0]+status[1] != 303+400 || status[2] != 303 || status[3] != 303 {
		t.Fatal(status)
	}
	if l, err := k.Store.List(); err != nil || len(l) != 3 {
		t.Fatal(l, err)
	}
}

// Someone with a stolen session can't guess the password any faster than at the login.
func TestAdminKeysGuessing(t *testing.T) {
	v, _ := keySetup(t)
	ann := v.boss()
	for range freeAttempts {
		v.post(ann, "/admin/new-key", "name", "team", "password", "wrong")
	}
	if status, out := v.post(ann, "/admin/new-key", "name", "team", "password", password); status != http.StatusTooManyRequests || !strings.Contains(out, "Too many attempts") {
		t.Fatal(status, out)
	}
}

// A company user has no password here. They must have logged in a moment ago.
func TestAdminKeysCompanyLogin(t *testing.T) {
	v, p := companySetup(t)
	k := realKeys{aikeys.Store{Dir: t.TempDir()}}
	v.e.keyStore = k
	person := claims{"sub": "1", "preferred_username": "cy"}
	cy := v.companyLogin(p, person)
	v.must(v.db.SetPlatformAdmin("cy", true))
	if strings.Contains(v.view(cy, "/admin/new-key", 200), `name="password"`) {
		t.Fatal("asks for a password")
	}
	v.done(cy, "/admin/new-key", "name", "team", "provider", aikeys.OpenCode, "secret", "s")
	v.ahead.Store(int64(companyProof + time.Minute))
	if status, out := v.post(cy, "/admin/keys/team/replace", "provider", aikeys.OpenCode, "secret", "s2"); status != 401 || !strings.Contains(out, "log in again") {
		t.Fatal(status, out)
	}
	v.done(v.companyLogin(p, person), "/admin/keys/team/replace", "provider", aikeys.OpenCode, "secret", "s2")
}

type writer func([]byte) (int, error)

func (w writer) Write(b []byte) (int, error) { return w(b) }
