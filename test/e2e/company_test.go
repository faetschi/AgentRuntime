//go:build e2e

package e2e

import (
	"html"
	"net/url"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"
)

// The realm, its client and its people are in keycloak.json.
const companySettings = "AGENTRUNTIME_OIDC_ISSUER=https://keycloak:8444/realms/company\nAGENTRUNTIME_OIDC_CLIENT_ID=agentruntime\nAGENTRUNTIME_OIDC_CLIENT_SECRET=e2e-only-client-secret\n"

var (
	formAction   = regexp.MustCompile(`<form[^>]* action="([^"]+)"`)
	openInstance = regexp.MustCompile(`action="/open/([a-z0-9-]+)"`)
)

func (p *person) home() string {
	p.t.Helper()
	_, body := p.do("GET", origin(domain)+"/", "", "", "")
	return body
}

// atKeycloak starts a company login and fills in Keycloak's own form. answer is where Keycloak sends the browser back
// to, not yet opened; without one, Keycloak kept the person on page.
func (p *person) atKeycloak(form url.Values) (answer, page string) {
	p.t.Helper()
	res, body := p.do("GET", origin(domain)+"/oidc/login", "", "", "")
	at, err := res.Location()
	if err != nil {
		p.t.Fatalf("starting a company login: %d", res.StatusCode)
	}
	_, body = p.do("GET", at.String(), "", "", "")
	action := formAction.FindStringSubmatch(body)
	if action == nil {
		p.t.Fatalf("no login form at %s%s", at.Host, at.Path)
	}
	res, body = p.do("POST", html.UnescapeString(action[1]), "", "application/x-www-form-urlencoded", form.Encode())
	if at, err = res.Location(); err != nil {
		return "", body
	}
	if !strings.HasPrefix(at.String(), origin(domain)+"/oidc/callback?") {
		p.t.Fatalf("Keycloak led to %s%s", at.Host, at.Path)
	}
	return at.String(), ""
}

func account(name string) url.Values { return url.Values{"username": {name}, "password": {pass}} }

// companyLogin returns the page the person sees then.
func (p *person) companyLogin(name string) string {
	p.t.Helper()
	answer, page := p.atKeycloak(account(name))
	if answer == "" {
		p.t.Fatalf("Keycloak does not let %s in: %q", name, page)
	}
	if res, _ := p.do("GET", answer, "", "", ""); res.StatusCode != 303 || res.Header.Get("Location") != "/" {
		p.t.Fatalf("%s's company login: %d", name, res.StatusCode)
	}
	return p.home()
}

// edgeLog returns a reader of only what edge writes from now on, so an older line can't satisfy a step.
func edgeLog() func() string {
	read := func() string {
		log, _ := docker("", "logs", "agentruntime-edge")
		return log
	}
	before := len(read())
	return func() string {
		log := read()
		return log[min(before, len(log)):]
	}
}

// testCompanyLogin gives edge the company login of a real Keycloak, which it reaches through the company proxy and
// trusts by the authority in deploy/ca. Run last: it ends with password login turned off and Keycloak stopped.
func testCompanyLogin(t *testing.T, pi func(id, token, want string) (string, error)) {
	const button, loginForm, hello = `href="/oidc/login"`, `action="/login"`, "Hello, "
	env, err := os.ReadFile(envFile)
	if err != nil {
		t.Fatal(err)
	}
	edgeIsBack := func() {
		t.Helper()
		eventually(t, 30*time.Second, "edge answers again", func() bool {
			res, _ := newPerson(t).do("GET", origin(domain)+"/", "", "", "")
			return res.StatusCode == 200
		})
	}
	settings := func(more string) {
		t.Helper()
		if err := os.WriteFile(envFile, []byte(string(env)+companySettings+more), 0o600); err != nil {
			t.Fatal(err)
		}
		if out, err := compose("up", "-d", "--wait", "edge"); err != nil {
			t.Fatal(out)
		}
		edgeIsBack()
	}
	// checkNow makes every session due, as if 15 minutes had passed. edge looks for due ones every 15 seconds.
	checkNow := func() {
		t.Helper()
		if out, err := docker("", "run", "--rm", "--network", "none", "--user", "10001:10001", "--workdir", "/", "-v", "agentruntime-e2e_data:/data", "agentruntime-instance:dev", "python3", "-c",
			`import sqlite3; db = sqlite3.connect("/data/agentruntime.db", timeout=10); db.execute("UPDATE refresh_tokens SET checked = 0"); db.commit()`); err != nil {
			t.Fatal(out)
		}
	}

	// The local bob has an instance. The company's bob must not get at it.
	admin(t, "", "member", "add", "it", "bob")
	// Only now, so a failed image download or a taken port stops this part alone.
	if out, err := compose("up", "-d", "--wait", "keycloak"); err != nil {
		t.Fatal(out)
	}
	settings("")
	eventually(t, 3*time.Minute, "Keycloak is up", func() bool {
		res, _ := newPerson(t).do("GET", origin(domain)+"/oidc/login", "", "", "")
		return res.StatusCode == 303
	})
	if page := newPerson(t).home(); !strings.Contains(page, button) || !strings.Contains(page, loginForm) {
		t.Error("the login page does not offer both logins:", page)
	}

	bob := newPerson(t)
	for _, browser := range []*person{bob, newPerson(t)} {
		if page := browser.companyLogin("bob"); !strings.Contains(page, hello+"Bob Company") || openInstance.MatchString(page) {
			t.Error("the company's bob sees:", page)
		}
	}
	if list := admin(t, "", "user", "list"); !regexp.MustCompile(`(?m)^bob +bob +local `).MatchString(list) ||
		!regexp.MustCompile(`(?m)^bob-2 +Bob Company +company `).MatchString(list) || strings.Count(list, "Bob Company") != 1 {
		t.Error("not one local and one company bob:\n" + list)
	}

	t.Run("refused", func(t *testing.T) {
		refused := func(what string, p *person, answer string) {
			t.Helper()
			res, page := p.do("GET", answer, "", "", "")
			if res.StatusCode != 401 || !strings.Contains(page, "Company login failed. Try again.") || !strings.Contains(page, button) {
				t.Errorf("%s: %d %s", what, res.StatusCode, page)
			}
			if strings.Contains(p.home(), hello) {
				t.Errorf("%s: logged in", what)
			}
		}
		if answer, page := newPerson(t).atKeycloak(url.Values{"username": {"bob"}, "password": {"wrong password!"}}); answer != "" || !strings.Contains(page, "Invalid username or password") {
			t.Error("Keycloak on a wrong password:", page)
		}

		// Keycloak shows a cancel button only on some of its pages, but takes it on each.
		quitter := newPerson(t)
		answer, _ := quitter.atKeycloak(url.Values{"cancel": {"true"}})
		if !strings.Contains(answer, "error=access_denied") {
			t.Error("Keycloak did not cancel")
		}
		since := edgeLog()
		refused("cancelled", quitter, answer)
		eventually(t, 5*time.Second, "edge saw the cancellation", func() bool { return strings.Contains(since(), "the provider answered access_denied") })

		tess := newPerson(t)
		answer, _ = tess.atKeycloak(account("tess"))
		portal, _ := url.Parse(origin(domain) + "/")
		started := tess.jar.Cookies(portal)
		if len(started) != 1 || !strings.HasPrefix(started[0].Name, "__Host-agentruntime-login-") {
			t.Fatal("not one login cookie:", started)
		}
		refused("another browser's answer", newPerson(t), answer)
		wrong, _ := url.Parse(answer)
		q := wrong.Query()
		q.Set("state", "WRONG")
		wrong.RawQuery = q.Encode()
		refused("wrong state", tess, wrong.String())
		if res, _ := tess.do("GET", answer, "", "", ""); res.StatusCode != 303 || !strings.Contains(tess.home(), hello+"Tess Company") {
			t.Fatal("tess's own answer:", res.StatusCode)
		}
		// With the login's cookie back in place, it is Keycloak that refuses the used code.
		thief := newPerson(t)
		thief.jar.SetCookies(portal, started)
		since = edgeLog()
		refused("replayed", thief, answer)
		eventually(t, 5*time.Second, "edge asked Keycloak", func() bool { return strings.Contains(since(), "code exchange: the token endpoint answered") })
	})

	settings("AGENTRUNTIME_PERSONAL_INSTANCES=on\n")
	// Only a first login makes an instance, and bob's was before.
	if page := newPerson(t).companyLogin("bob"); !strings.Contains(page, hello+"Bob Company") || openInstance.MatchString(page) {
		t.Error("after personal instances were switched on, bob sees:", page)
	}
	eve := newPerson(t)
	var own string
	for _, browser := range []*person{eve, newPerson(t)} {
		page := browser.companyLogin("eve")
		found := openInstance.FindAllStringSubmatch(page, -1)
		if len(found) != 1 || !strings.HasPrefix(found[0][1], "eve-") || own != "" && found[0][1] != own {
			t.Fatal("not one instance of her own:", page)
		}
		if own == "" {
			own = found[0][1]
			instances = append(instances, own) // for cleanup
		}
	}
	token, ok := eve.open(own)
	if !ok {
		t.Fatal("eve cannot open her own")
	}
	if out, _ := pi(own, token, "role"); out != "admin" {
		t.Errorf("in her own instance eve is %q", out)
	}

	t.Run("disabled at Keycloak", func(t *testing.T) {
		if out, err := compose("exec", "-T", "keycloak", "bash", "-c", `/opt/keycloak/bin/kcadm.sh update users/6f0c1d1e-5a55-4c3b-9d0a-0e2e0e2e0e2e -r company -s enabled=false `+
			`--no-config --server http://localhost:8080 --realm master --user admin --password "$KC_BOOTSTRAP_ADMIN_PASSWORD"`); err != nil {
			t.Fatal(out)
		}
		s, closed, hangUp := eve.live(own, token, origin(own+"."+domain))
		defer hangUp()
		if s != 101 || isClosed(closed) {
			t.Fatalf("before the check: %d", s)
		}
		checkNow()
		// edge checks every 15s. Pi Roam itself drops this simple client only after about half a minute.
		eventually(t, 25*time.Second, "eve is cut off", func() bool { return isClosed(closed) })
		if s, _, _ := eve.live(own, token, origin(own+"."+domain)); s != 401 {
			t.Errorf("eve's connection again: %d", s)
		}
		if strings.Contains(eve.home(), hello) {
			t.Error("eve is still logged in")
		}
		if answer, page := newPerson(t).atKeycloak(account("eve")); answer != "" || !strings.Contains(page, "Account is disabled") {
			t.Error("Keycloak on a disabled account:", page)
		}
		if !strings.Contains(bob.home(), hello) {
			t.Error("bob was logged out too")
		}
	})

	local := newPerson(t)
	t.Run("Keycloak is down", func(t *testing.T) {
		if out, err := compose("stop", "keycloak"); err != nil {
			t.Fatal(out)
		}
		since := edgeLog()
		checkNow()
		eventually(t, 30*time.Second, "edge tried to check", func() bool { return strings.Contains(since(), "can't check a company session") })
		if !strings.Contains(bob.home(), hello) {
			t.Error("bob was logged out")
		}
		if out, err := compose("restart", "edge"); err != nil {
			t.Fatal(out)
		}
		edgeIsBack()
		if !strings.Contains(bob.home(), hello) {
			t.Error("bob was logged out by the restart")
		}
		if s := local.login("bob", pass); s != 303 || !strings.Contains(local.home(), `action="/open/it"`) {
			t.Errorf("local login: %d", s)
		}
		if res, page := newPerson(t).do("GET", origin(domain)+"/oidc/login", "", "", ""); res.StatusCode != 503 || !strings.Contains(page, "be reached right now") {
			t.Errorf("company login: %d %s", res.StatusCode, page)
		}
	})

	t.Run("password login off", func(t *testing.T) {
		settings("AGENTRUNTIME_LOCAL_LOGIN=off\n")
		if page := local.home(); strings.Contains(page, hello) || strings.Contains(page, loginForm) || !strings.Contains(page, button) {
			t.Error("the local bob sees:", page)
		}
		if s := local.login("bob", pass); s != 403 || strings.Contains(local.home(), hello) {
			t.Errorf("password login: %d", s)
		}
		if !strings.Contains(bob.home(), hello) {
			t.Error("the company's bob was logged out")
		}
	})
}
