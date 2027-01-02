package edge

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/faetschi/agentruntime/internal/aikeys"
	"github.com/faetschi/agentruntime/internal/store"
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
	// A key in the wrong field. The answer shows it, as it is what they typed; the logs, checked below, must not.
	if status, out := v.post(ann, "/admin/new-key", "name", secret+"-X", "provider", aikeys.Anthropic, "secret", secret, "password", password); status != 400 {
		t.Fatal(status, out)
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
	if page := v.view(ann, "/admin/keys/budget", 200); !strings.Contains(page, `href="`+gatewayGuide+`"`) {
		t.Fatal("no link to the guide about budgets")
	}
	if page := v.view(ann, "/admin/keys/budget/replace", 200); !strings.Contains(page, `value="openai azure/gpt-x"`) || !strings.Contains(page, "<option selected>gateway") {
		t.Fatal(page)
	}

	// Deleting one in use names who uses it and takes only that as confirmed.
	if page := v.view(ann, "/admin/keys/team/delete", 200); !strings.Contains(page, `name="users" value="`+fingerprint([]string{"it"})+`"`) || !strings.Contains(page, "no company key") {
		t.Fatal(page)
	}
	try(409, "/admin/keys/team/delete")
	v.done(ann, "/admin/instances/legal/key", "key", "team") // meanwhile
	if out := try(409, "/admin/keys/team/delete", "users", fingerprint([]string{"it"})); !strings.Contains(out, "have changed, look again") || !strings.Contains(out, `href="/admin/instances/legal"`) {
		t.Fatal(out)
	}
	uses("it", "team", secret+"-2")
	try(303, "/admin/keys/team/delete", "users", fingerprint([]string{"it", "legal"}))
	uses("it", aikeys.None, "")
	uses("legal", aikeys.None, "")
	try(303, "/admin/keys/budget/delete")
	v.view(ann, "/admin/keys/none/delete", 404)

	v.logged("ann: key create team ", "ann: key create budget ", "ann: key replace team ", "ann: key delete team ", "ann: key assign none it", "ann: key assign none legal", "ann: key delete budget ")
	changes := 0
	for _, l := range v.log() {
		if strings.HasPrefix(l, "ann: key ") && !strings.HasPrefix(l, "ann: key assign ") && !strings.HasPrefix(l, "ann: key try ") {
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

// hookedKeys calls the hooks first. A Save's error comes instead of the answer: the key is stored.
type hookedKeys struct {
	realKeys
	list func()
	save func(context.Context) error
}

func (k hookedKeys) List(ctx context.Context) (aikeys.Listing, error) {
	if k.list != nil {
		k.list()
	}
	return k.realKeys.List(ctx)
}

func (k hookedKeys) Save(ctx context.Context, name string, key aikeys.Key, replace bool) error {
	return errors.Join(k.realKeys.Save(ctx, name, key, replace), k.save(ctx))
}

func (v *env) keyNames(k realKeys) (names []string) {
	v.t.Helper()
	l, err := k.Store.List()
	v.must(err)
	for _, e := range l {
		names = append(names, e.Name)
	}
	return names
}

// Someone whose role is taken away while their request is under way changes nothing.
func TestAdminKeysRoleGone(t *testing.T) {
	v, k := keySetup(t)
	ann := v.boss()
	for range cap(v.e.hashing) { // the password check has to wait
		v.e.hashing <- struct{}{}
	}
	status := make(chan int)
	go func() {
		s, _ := v.post(ann, "/admin/new-key", "name", "team", "provider", aikeys.OpenCode, "secret", "s", "password", password)
		status <- s
	}()
	eventually(t, func() bool {
		v.e.clients.mu.Lock()
		defer v.e.clients.mu.Unlock()
		return len(v.e.clients.gates) > 0
	})
	v.must(v.db.SetPlatformAdmin("ann", false))
	for range cap(v.e.hashing) {
		<-v.e.hashing
	}
	if s := <-status; s != 404 || len(v.keyNames(k)) != 0 {
		t.Fatal("created:", s, v.keyNames(k))
	}

	v.must(k.Set("team", aikeys.Key{Provider: aikeys.OpenCode, Secret: "s"}))
	v.must(v.db.SetPlatformAdmin("ann", true))
	v.e.keyStore = hookedKeys{realKeys: k, list: func() { v.must(v.db.SetPlatformAdmin("ann", false)) }}
	if s, _ := v.post(ann, "/admin/keys/team/delete"); s != 404 || len(v.keyNames(k)) != 1 {
		t.Fatal("deleted:", s, v.keyNames(k))
	}
}

func TestAdminKeysNoAnswer(t *testing.T) {
	v, k := keySetup(t)
	ann := v.boss()
	v.e.keyStore = hookedKeys{realKeys: k, save: func(context.Context) error { return aikeys.ErrNoAnswer }}
	for _, path := range []string{"/admin/new-key", "/admin/keys/team/replace"} {
		status, out := v.post(ann, path, "name", "team", "provider", aikeys.OpenCode, "secret", "s", "password", password)
		if status != 503 || !strings.Contains(out, "This may have been done, check the list.") || !strings.Contains(out, `<a href="/admin/keys/team">team</a>`) {
			t.Fatal(path, status, out)
		}
	}
	v.logged("ann: key try create team ", "ann: key try replace team ")
	if log := strings.Join(v.log(), "\n"); strings.Contains(log, "key create") || strings.Contains(log, "key replace") {
		t.Fatal(log)
	}
}

// The browser may be gone: what began is finished and recorded.
func TestAdminKeysRequestCancelled(t *testing.T) {
	v, k := keySetup(t)
	ann := v.boss()
	ctx, cancel := context.WithCancel(context.Background())
	v.e.keyStore = hookedKeys{realKeys: k, save: func(ctx context.Context) error { cancel(); return ctx.Err() }}
	form := url.Values{"name": {"team"}, "provider": {aikeys.OpenCode}, "secret": {"s"}, "password": {password}}
	r := httptest.NewRequestWithContext(ctx, "POST", "https://"+host+"/admin/new-key", strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	portalOrigin(r)
	cookie(portalCookie, ann)(r)
	v.e.ServeHTTP(httptest.NewRecorder(), r)
	v.logged("ann: key create team ")
}

// Whatever shows the form again must not have them at hand.
func TestAdminKeysSecretsRemoved(t *testing.T) {
	v, _ := keySetup(t)
	form := url.Values{"name": {"team"}, "secret": {"s3cret"}, "password": {"wrong"}}
	r := httptest.NewRequest("POST", "/admin/new-key", strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	a := &admin{v.e, httptest.NewRecorder(), r, store.User{Name: "ann"}, v.db}
	refused := false
	a.setKey(false, func(int, string) {
		refused = true
		for _, f := range []url.Values{r.Form, r.PostForm} {
			if f.Has("secret") || f.Has("password") || f.Get("name") != "team" {
				t.Error(f)
			}
		}
	})
	if !refused {
		t.Fatal("not refused")
	}
}

// All IDs of this many instances are longer than a form may be, and than egress takes for other calls.
func TestAdminKeysManyInstances(t *testing.T) {
	v, k := keySetup(t)
	ann := v.boss()
	v.must(k.Set("team", aikeys.Key{Provider: aikeys.OpenCode, Secret: "s"}))
	for n := range 200 {
		v.must(k.Store.Assign(fmt.Sprintf("a-rather-long-instance-%d", n), "team"))
	}
	users := regexp.MustCompile(`name="users" value="([^"]+)"`).FindStringSubmatch(v.view(ann, "/admin/keys/team/delete", 200))
	v.done(ann, "/admin/keys/team/delete", "users", users[1])
}

type writer func([]byte) (int, error)

func (w writer) Write(b []byte) (int, error) { return w(b) }
