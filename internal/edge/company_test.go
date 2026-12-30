package edge

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/faetschi/agentruntime/internal/store"
)

var key, otherKey = newKey(), newKey()

func newKey() *rsa.PrivateKey {
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		panic(err)
	}
	return k
}

type claims map[string]any

type grant struct {
	challenge, idToken, sub string
}

// idp is a small identity provider.
type idp struct {
	url string

	mu             sync.Mutex
	codes          map[string]grant
	refresh        map[string]string // current refresh tokens, to their subject
	down, noTokens bool              // unreachable; hands out no refresh tokens
	rotate, revoke bool              // new refresh token on every use; invalid_grant
	refreshed      int
}

func newIDP(t *testing.T) *idp {
	p := &idp{codes: map[string]grant{}, refresh: map[string]string{}}
	server := httptest.NewServer(p)
	t.Cleanup(server.Close)
	p.url = server.URL
	return p
}

func (p *idp) set(f func()) {
	p.mu.Lock()
	defer p.mu.Unlock()
	f()
}

func (p *idp) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	defer p.mu.Unlock()
	answer := func(status int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		json.NewEncoder(w).Encode(v)
	}
	if p.down {
		answer(503, claims{})
		return
	}
	switch r.URL.Path {
	case "/.well-known/openid-configuration":
		answer(200, claims{
			"issuer": p.url, "authorization_endpoint": p.url + "/authorize", "token_endpoint": p.url + "/token",
			"jwks_uri": p.url + "/keys", "scopes_supported": []string{"openid", "offline_access"},
			"id_token_signing_alg_values_supported": []string{"RS256", "none", "HS256"},
		})
	case "/keys":
		answer(200, claims{"keys": []claims{{
			"kty": "RSA", "alg": "RS256", "use": "sig", "kid": "1",
			"n": encode(key.N.Bytes()), "e": encode(big.NewInt(int64(key.E)).Bytes()),
		}}})
	case "/token":
		if id, secret, ok := r.BasicAuth(); !ok || id != "client" || secret != "s3cret" {
			answer(401, claims{"error": "invalid_client"})
			return
		}
		refused := func() { answer(400, claims{"error": "invalid_grant"}) }
		reply := claims{"access_token": "a", "token_type": "Bearer", "expires_in": 60}
		var sub string
		switch r.PostFormValue("grant_type") {
		case "authorization_code":
			g, ok := p.codes[r.PostFormValue("code")]
			delete(p.codes, r.PostFormValue("code"))
			hash := sha256.Sum256([]byte(r.PostFormValue("code_verifier")))
			if !ok || encode(hash[:]) != g.challenge || r.PostFormValue("redirect_uri") != "https://"+host+"/oidc/callback" {
				refused()
				return
			}
			reply["id_token"], sub = g.idToken, g.sub
		case "refresh_token":
			p.refreshed++
			old := r.PostFormValue("refresh_token")
			var ok bool
			if sub, ok = p.refresh[old]; !ok || p.revoke {
				refused()
				return
			}
			if !p.rotate {
				answer(200, reply)
				return
			}
			delete(p.refresh, old)
		}
		if !p.noTokens {
			token := "refresh-" + rand.Text()
			p.refresh[token], reply["refresh_token"] = sub, token
		}
		answer(200, reply)
	default:
		w.WriteHeader(404)
	}
}

func encode(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

// sign makes an ID token; alg "none" leaves it unsigned.
func sign(k *rsa.PrivateKey, alg string, c claims) string {
	header, _ := json.Marshal(claims{"alg": alg, "kid": "1"})
	body, _ := json.Marshal(c)
	signed := encode(header) + "." + encode(body)
	if alg == "none" {
		return signed + "."
	}
	hash := sha256.Sum256([]byte(signed))
	sig, err := rsa.SignPKCS1v15(rand.Reader, k, crypto.SHA256, hash[:])
	if err != nil {
		panic(err)
	}
	return signed + "." + encode(sig)
}

func companySetup(t *testing.T, change ...func(*config)) (*env, *idp) {
	p := newIDP(t)
	return setup(t, append([]func(*config){func(c *config) {
		c.company = companySettings{issuer: p.url, clientID: "client", clientSecret: "s3cret"}
		c.recheckEvery = time.Hour
	}}, change...)...), p
}

// attempt is a company login that the browser has started and the provider not yet answered.
type attempt struct {
	name   string // of the login cookie
	cookie string
	params url.Values // what the browser was sent to the provider with
}

func (v *env) start(cookies ...attempt) attempt {
	v.t.Helper()
	var opts []opt
	for _, c := range cookies {
		opts = append(opts, cookie(c.name, c.cookie))
	}
	res := v.want(v.do("GET", host, "/oidc/login", "", opts...), 303)
	to, err := url.Parse(res.Header.Get("Location"))
	v.must(err)
	set := res.Cookies()
	c := set[len(set)-1]
	if c.Name != loginCookie+to.Query().Get("state") || !c.Secure || !c.HttpOnly || c.Path != "/" || c.Domain != "" || c.SameSite != http.SameSiteLaxMode || c.MaxAge != 600 {
		v.t.Fatalf("login cookie %v", c)
	}
	q := to.Query()
	if to.Path != "/authorize" || q.Get("code_challenge_method") != "S256" || q.Get("state") == "" || q.Get("nonce") == "" ||
		q.Get("response_type") != "code" || q.Get("scope") != "openid profile email offline_access" || q.Get("prompt") != "" {
		v.t.Fatal("authorization request:", to)
	}
	return attempt{c.Name, c.Value, q}
}

// code is what the provider hands the browser once the person has logged in. change spoils the ID token.
func (p *idp) code(a attempt, person claims, change ...func(claims, *string, **rsa.PrivateKey)) string {
	c := claims{"iss": p.url, "aud": "client", "nonce": a.params.Get("nonce"), "exp": time.Now().Add(time.Minute).Unix(), "iat": time.Now().Unix()}
	for k, val := range person {
		c[k] = val
	}
	alg, signer := "RS256", key
	for _, f := range change {
		f(c, &alg, &signer)
	}
	sub, _ := c["sub"].(string)
	code := rand.Text()
	p.set(func() { p.codes[code] = grant{a.params.Get("code_challenge"), sign(signer, alg, c), sub} })
	return code
}

func (v *env) callback(query url.Values, logins ...attempt) *http.Response {
	v.t.Helper()
	var opts []opt
	for _, a := range logins {
		opts = append(opts, cookie(a.name, a.cookie))
	}
	return v.do("GET", host, "/oidc/callback?"+query.Encode(), "", opts...)
}

func answer(a attempt, code string) url.Values {
	return url.Values{"state": {a.params.Get("state")}, "code": {code}}
}

func sessionOf(res *http.Response) string {
	for _, c := range res.Cookies() {
		if c.Name == portalCookie {
			return c.Value
		}
	}
	return ""
}

var carl = claims{"sub": "1", "preferred_username": "carl", "name": "Carl C"}

func (v *env) companyLogin(p *idp, person claims) string {
	v.t.Helper()
	a := v.start()
	res := v.want(v.callback(answer(a, p.code(a, person)), a), 303)
	if res.Header.Get("Location") != "/" || sessionOf(res) == "" {
		v.t.Fatal("no session", res.Header)
	}
	return sessionOf(res)
}

func (v *env) page(session string) string {
	v.t.Helper()
	res := v.want(v.do("GET", host, "/", "", cookie(portalCookie, session)), 200)
	b, _ := io.ReadAll(res.Body)
	return string(b)
}

func (v *env) loggedIn(session string) bool { return strings.Contains(v.page(session), "Hello, ") }

func (v *env) user(name string) (store.User, bool) {
	v.t.Helper()
	users, err := v.db.Users()
	v.must(err)
	for _, u := range users {
		if u.Name == name {
			return u, true
		}
	}
	return store.User{}, false
}

func TestCompanyLogin(t *testing.T) {
	v, p := companySetup(t)
	session := v.companyLogin(p, carl)
	if page := v.page(session); !strings.Contains(page, "Hello, Carl C") {
		t.Fatal(page)
	}
	if u, ok := v.user("carl"); !ok || !u.Company || u.Display != "Carl C" {
		t.Fatal(u)
	}
	// Once a member, a company user opens instances like anyone else.
	v.must(v.db.AddMember("it", "carl", false))
	v.enter(session, "it")

	// The same person again, renamed: the same user, with the new display name.
	v.companyLogin(p, claims{"sub": "1", "preferred_username": "karl", "name": "Karl K"})
	if u, ok := v.user("carl"); !ok || u.Display != "Karl K" {
		t.Fatal(u)
	}
	if _, ok := v.user("karl"); ok {
		t.Fatal("second user for one subject")
	}
	// Someone who calls themselves like a local user gets an account of their own.
	other := v.companyLogin(p, claims{"sub": "2", "preferred_username": "ann", "email": "ann@example.com"})
	if u, ok := v.user("ann-2"); !ok || !u.Company || !v.loggedIn(other) {
		t.Fatal("not a new user")
	}
	if u, _ := v.user("ann"); u.Company {
		t.Fatal("linked to the local user")
	}
	// Company users have no password.
	v.want(v.do("POST", host, "/login", url.Values{"name": {"carl"}, "password": {""}}.Encode(), portalOrigin), 401)
	if err := v.db.SetPassword("carl", password); err == nil {
		t.Fatal("password set for a company user")
	}

	v.want(v.do("POST", host, "/logout", "", portalOrigin, cookie(portalCookie, session)), 303)
	if v.loggedIn(session) {
		t.Fatal("logout")
	}
}

func TestCompanyLoginRefused(t *testing.T) {
	v, p := companySetup(t)
	change := func(k string, val any) func(claims, *string, **rsa.PrivateKey) {
		return func(c claims, _ *string, _ **rsa.PrivateKey) { c[k] = val }
	}
	with := func(f func(claims, *string, **rsa.PrivateKey)) func(attempt) *http.Response {
		return func(a attempt) *http.Response { return v.callback(answer(a, p.code(a, carl, f)), a) }
	}
	for name, try := range map[string]func(attempt) *http.Response{
		"wrong state": func(a attempt) *http.Response {
			q := answer(a, p.code(a, carl))
			q.Set("state", "other")
			return v.callback(q, a)
		},
		"missing cookie": func(a attempt) *http.Response { return v.callback(answer(a, p.code(a, carl))) },
		"another browser's cookie": func(a attempt) *http.Response {
			return v.callback(answer(a, p.code(a, carl)), v.start())
		},
		"wrong nonce":    with(change("nonce", "other")),
		"wrong audience": with(change("aud", "someone-else")),
		"wrong issuer":   with(change("iss", "https://evil.test")),
		"expired":        with(change("exp", time.Now().Add(-time.Minute).Unix())),
		"no subject":     with(change("sub", "")),
		"bad signature":  with(func(_ claims, _ *string, k **rsa.PrivateKey) { *k = otherKey }),
		"alg none":       with(func(_ claims, alg *string, _ **rsa.PrivateKey) { *alg = "none" }),
		"alg HS256":      with(func(_ claims, alg *string, _ **rsa.PrivateKey) { *alg = "HS256" }),
		"provider error": func(a attempt) *http.Response {
			return v.callback(url.Values{"state": {a.params.Get("state")}, "error": {"access_denied"}}, a)
		},
		"another provider's answer": func(a attempt) *http.Response {
			q := answer(a, p.code(a, carl))
			q.Set("iss", "https://evil.test")
			return v.callback(q, a)
		},
		"code of another login": func(a attempt) *http.Response {
			b := v.start(a)
			return v.callback(answer(a, p.code(b, carl)), a)
		},
		"expired login": func(a attempt) *http.Response {
			state := a.params.Get("state")
			a.cookie = v.e.sso.sealLogin(state, pendingLogin{a.params.Get("nonce"), "v", time.Now().Add(-time.Second).UnixNano()})
			return v.callback(answer(a, p.code(a, carl)), a)
		},
		"another login's cookie under this name": func(a attempt) *http.Response {
			a.cookie = v.start().cookie
			return v.callback(answer(a, p.code(a, carl)), a)
		},
	} {
		t.Run(name, func(t *testing.T) {
			res := try(v.start())
			if res.StatusCode != 401 || sessionOf(res) != "" {
				t.Fatal(res.StatusCode, res.Header)
			}
			if _, ok := v.user("carl"); ok {
				t.Fatal("user created")
			}
			if log := v.log(); strings.Contains(strings.Join(log, "\n"), "company") {
				t.Fatal("in the audit log before anyone is known:", log)
			}
		})
	}
}

func TestCompanyCallbackOnce(t *testing.T) {
	v, p := companySetup(t)
	// Two tabs of one browser, finished in either order.
	first := v.start()
	second := v.start(first)
	if second.name == first.name {
		t.Fatal("tabs")
	}
	q := answer(second, p.code(second, carl))
	res := v.want(v.callback(q, first, second), 303)
	if c := res.Cookies()[0]; c.Name != second.name || c.MaxAge >= 0 {
		t.Fatal("the used login's cookie stays:", res.Cookies())
	}
	v.want(v.callback(answer(first, p.code(first, carl)), first), 303)
	// Replayed with a kept cookie, the provider refuses the code.
	if res := v.want(v.callback(q, second), 401); sessionOf(res) != "" {
		t.Fatal("callback used twice")
	}
	// A foreign cookie does not use up someone's login.
	a := v.start()
	q = answer(a, p.code(a, carl))
	v.want(v.callback(q, v.start()), 401)
	v.want(v.callback(q, a), 303)
}

// A started login takes no memory, so a flood displaces nobody, and a browser keeps only its newest few.
func TestCompanyLoginFlood(t *testing.T) {
	v, p := companySetup(t)
	a := v.start()
	for range 200 {
		v.start()
	}
	v.want(v.callback(answer(a, p.code(a, carl)), a), 303)

	var tabs []attempt
	for range loginsPerBrowser {
		tabs = append(tabs, v.start(tabs...))
	}
	var opts []opt
	for _, c := range tabs {
		opts = append(opts, cookie(c.name, c.cookie))
	}
	opts = append(opts, cookie(loginCookie+"junk", "x"))
	res := v.want(v.do("GET", host, "/oidc/login", "", opts...), 303)
	var dropped []string
	for _, c := range res.Cookies() {
		if c.MaxAge < 0 {
			dropped = append(dropped, c.Name)
		}
	}
	if !slices.Equal(dropped, []string{loginCookie + "junk", tabs[0].name}) {
		t.Fatal("dropped", dropped)
	}
}

func TestCompanyDisabledUser(t *testing.T) {
	v, p := companySetup(t)
	session := v.companyLogin(p, carl)
	v.must(v.db.SetDisabled("carl", true))
	a := v.start()
	res := v.want(v.callback(answer(a, p.code(a, carl)), a), 403)
	if sessionOf(res) != "" || v.loggedIn(session) {
		t.Fatal("disabled user got in")
	}
}

func TestProviderDown(t *testing.T) {
	v, p := companySetup(t)
	p.set(func() { p.down = true })
	v.want(v.do("GET", host, "/oidc/login", ""), 503)
	v.login("ann") // local login goes on
	p.set(func() { p.down = false })
	v.e.sso.mu.Lock()
	v.e.sso.failed = time.Time{}
	v.e.sso.mu.Unlock()
	v.companyLogin(p, carl)
}

func TestCompanySessionChecks(t *testing.T) {
	soon := func(c *config) { c.recheckEvery = 100 * time.Millisecond }
	count := func(p *idp) (n int) { p.set(func() { n = p.refreshed }); return }
	checks := func(t *testing.T, p *idp, more int) {
		t.Helper()
		until := count(p) + more
		eventually(t, func() bool { return count(p) >= until })
	}
	t.Run("valid, then rotated", func(t *testing.T) {
		v, p := companySetup(t, soon)
		session := v.companyLogin(p, carl)
		checks(t, p, 3)
		p.set(func() { p.rotate = true })
		checks(t, p, 4) // each use would be refused if the newest token were not the one saved
		if !v.loggedIn(session) {
			t.Fatal("logged out")
		}
		saved, err := v.db.DueRefreshes(0)
		v.must(err)
		if len(saved) != 1 || strings.Contains(string(saved[0].Token), "refresh-") {
			t.Fatal("token not stored encrypted")
		}
	})
	t.Run("invalid_grant", func(t *testing.T) {
		v, p := companySetup(t, soon)
		session := v.companyLogin(p, carl)
		second := v.companyLogin(p, carl)
		v.must(v.db.AddMember("it", "carl", false))
		c, r := v.upgrade(v.enter(session, "it"))
		ann := v.login("ann")
		p.set(func() { p.revoke = true })
		c.SetDeadline(time.Now().Add(3 * time.Second))
		if _, err := r.ReadByte(); err == nil || strings.Contains(err.Error(), "timeout") {
			t.Fatal("connection still open:", err)
		}
		if v.loggedIn(session) || v.loggedIn(second) || !v.loggedIn(ann) {
			t.Fatal("wrong sessions ended")
		}
	})
	t.Run("provider down", func(t *testing.T) {
		v, p := companySetup(t, soon)
		session := v.companyLogin(p, carl)
		checks(t, p, 1)
		p.set(func() { p.down = true })
		time.Sleep(500 * time.Millisecond)
		if !v.loggedIn(session) {
			t.Fatal("logged out while the provider was down")
		}
		p.set(func() { p.down = false })
		checks(t, p, 1)
		if !v.loggedIn(session) {
			t.Fatal("logged out")
		}
		v.db.Now = func() time.Time { return time.Now().Add(store.SessionLifetime) }
		if v.loggedIn(session) {
			t.Fatal("outlived its maximum")
		}
	})
	t.Run("no refresh token", func(t *testing.T) {
		v, p := companySetup(t, soon)
		p.set(func() { p.noTokens = true })
		session := v.companyLogin(p, carl)
		time.Sleep(400 * time.Millisecond)
		if count(p) != 0 || !v.loggedIn(session) {
			t.Fatal("refreshes:", count(p))
		}
	})
	t.Run("not before it is due", func(t *testing.T) {
		v, p := companySetup(t, func(c *config) { c.recheckEvery = time.Hour })
		v.companyLogin(p, carl)
		v.e.checkCompany(t.Context())
		if count(p) != 0 {
			t.Fatal("checked at once")
		}
		v.db.Now = func() time.Time { return time.Now().Add(time.Hour) }
		v.e.checkCompany(t.Context())
		v.e.checkCompany(t.Context())
		if count(p) != 1 {
			t.Fatal("checks:", count(p))
		}
	})
}

func TestLocalLoginOff(t *testing.T) {
	get := func(v *env) string {
		b, _ := io.ReadAll(v.want(v.do("GET", host, "/", ""), 200).Body)
		return string(b)
	}
	v, _ := companySetup(t)
	if page := get(v); strings.Index(page, "/oidc/login") < 0 || strings.Index(page, "/oidc/login") > strings.Index(page, `action="/login"`) {
		t.Fatal("company button not first:", page)
	}
	v, p := companySetup(t, func(c *config) { c.localOff = true })
	if page := get(v); strings.Contains(page, "password") || !strings.Contains(page, "/oidc/login") {
		t.Fatal(page)
	}
	res := v.want(v.do("POST", host, "/login", url.Values{"name": {"ann"}, "password": {password}}.Encode(), portalOrigin), 403)
	if sessionOf(res) != "" {
		t.Fatal("session")
	}
	v.companyLogin(p, carl)

	plain := setup(t)
	if strings.Contains(get(plain), "/oidc/") {
		t.Fatal("button without company login")
	}
	plain.want(plain.do("GET", host, "/oidc/login", ""), 404)
}

func TestStaleSessions(t *testing.T) {
	v, p := companySetup(t)
	carlSession, ann := v.companyLogin(p, carl), v.login("ann")
	v.must(v.db.EndStaleSessions(p.url, false))
	if !v.loggedIn(carlSession) || !v.loggedIn(ann) {
		t.Fatal("ended although nothing changed")
	}
	v.must(v.db.EndStaleSessions("https://new.test", false))
	if v.loggedIn(carlSession) || !v.loggedIn(ann) {
		t.Fatal("another provider")
	}
	carlSession = v.companyLogin(p, carl)
	v.must(v.db.EndStaleSessions(p.url, true))
	if !v.loggedIn(carlSession) || v.loggedIn(ann) {
		t.Fatal("local login off")
	}
}

func TestLoginSettings(t *testing.T) {
	all := map[string]string{"AGENTRUNTIME_OIDC_ISSUER": "https://id.test", "AGENTRUNTIME_OIDC_CLIENT_ID": "c", "AGENTRUNTIME_OIDC_CLIENT_SECRET": "s"}
	for _, c := range []struct {
		name, value string
		company, ok bool
	}{
		{"", "", true, true},
		{"", "", false, true},
		{"AGENTRUNTIME_LOCAL_LOGIN", "off", true, true},
		{"AGENTRUNTIME_PERSONAL_INSTANCES", "on", true, true},
		{"AGENTRUNTIME_LOCAL_LOGIN", "off", false, false},
		{"AGENTRUNTIME_PERSONAL_INSTANCES", "on", false, false},
		{"AGENTRUNTIME_LOCAL_LOGIN", "no", true, false},
		{"AGENTRUNTIME_OIDC_CLIENT_SECRET", "", true, false},
		{"AGENTRUNTIME_OIDC_ISSUER", "", true, false},
		{"AGENTRUNTIME_OIDC_ISSUER", "http://id.test", true, false},
		{"AGENTRUNTIME_OIDC_CLIENT_ID", "c", false, false},
	} {
		env := map[string]string{}
		if c.company {
			for k, v := range all {
				env[k] = v
			}
		}
		if c.name != "" {
			env[c.name] = c.value
		}
		_, _, err := loginSettings(func(k string) string { return env[k] })
		if (err == nil) != c.ok {
			t.Error(c.name, c.value, c.company, err)
		}
	}
}
