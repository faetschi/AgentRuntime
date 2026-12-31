//go:build e2e

// The whole stack in real containers: go test -tags e2e -count=1 -timeout 30m -v ./test/e2e
// It uses the deployment's fixed container names, so it refuses to run beside a real one.
package e2e

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

const (
	domain = "agentruntime.localhost"
	port   = "8443"
	bridge = "/_pi-roam/sign-in/agentruntime/"
	pass   = "correct horse battery"
)

var enterForm = regexp.MustCompile(`action="(https://[^"]+)"><input type="hidden" name="t" value="([A-Z0-9]+)"`)

var instances = []string{"it", "alice", "ops"}

func origin(host string) string { return "https://" + host + ":" + port }

func docker(stdin string, args ...string) (string, error) {
	c := exec.Command("docker", args...)
	c.Stdin = strings.NewReader(stdin)
	out, err := c.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func compose(args ...string) (string, error) {
	base := []string{"compose", "-p", "agentruntime-e2e", "-f", "../../deploy/docker-compose.yml", "-f", "compose.yml", "--env-file", envFile}
	return docker("", append(base, args...)...)
}

var envFile string

func cleanup() {
	os.Remove(caFile)
	// The services first, or they start a keep-running instance again.
	compose("--profile", "company", "down", "-v", "--remove-orphans") // without it, down leaves Keycloak
	for _, id := range instances {
		docker("", "rm", "-f", "ar-i-"+id)
	}
	docker("", "volume", "rm", "agentruntime-e2e-backups")
	for _, id := range instances {
		docker("", "network", "rm", "ar-n-"+id)
		volumes, _ := docker("", "volume", "ls", "-q", "--filter", "label=agentruntime.instance="+id)
		for _, v := range strings.Fields(volumes) {
			docker("", "volume", "rm", v)
		}
	}
}

const caFile = "../../deploy/ca/e2e-test.pem"

// companyCA puts a certificate authority of its own where an administrator would, and returns the settings with which
// the fake AI and Keycloak use a certificate from it. Its key is thrown away.
func companyCA() string {
	must := func(err error) {
		if err != nil {
			panic(err)
		}
	}
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	must(err)
	ca := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "AgentRuntime e2e test"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	raw, err := x509.CreateCertificate(rand.Reader, ca, ca, &caKey.PublicKey, caKey)
	must(err)
	must(os.WriteFile(caFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: raw}), 0o644))

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	must(err)
	leaf := &x509.Certificate{SerialNumber: big.NewInt(2), DNSNames: []string{"fakeai", "keycloak"}, NotBefore: ca.NotBefore, NotAfter: ca.NotAfter}
	cert, err := x509.CreateCertificate(rand.Reader, leaf, ca, &key.PublicKey, caKey)
	must(err)
	secret, err := x509.MarshalPKCS8PrivateKey(key)
	must(err)
	encoded := func(kind string, raw []byte) string {
		return base64.StdEncoding.EncodeToString(pem.EncodeToMemory(&pem.Block{Type: kind, Bytes: raw}))
	}
	return "FAKEAI_CERT=" + encoded("CERTIFICATE", cert) + "\nFAKEAI_KEY=" + encoded("PRIVATE KEY", secret) + "\n"
}

// testCompanyCA: the tools people and agents use in an instance accept a certificate from the company's authority.
// Run beside the fake AI, because egress refuses private addresses to instances.
func testCompanyCA(t *testing.T) {
	for tool, script := range map[string]string{
		"curl":     `curl -sS https://fakeai:8000/v1/models`,
		"git":      `GIT_TERMINAL_PROMPT=0 git ls-remote https://fakeai:8000/x 2>&1 | tee /dev/stderr | grep -q Username`,
		"node":     `node -e 'fetch("https://fakeai:8000/v1/models").catch((e) => { console.log(e.cause); process.exit(1) })'`,
		"npm":      `npm view x --registry https://fakeai:8000 --fetch-retries 0 2>&1 | tee /dev/stderr | grep -q E401`,
		"python":   `python3 -c 'import urllib.request as u; u.urlopen("https://fakeai:8000/v1/models")'`,
		"requests": `python3 -m venv /tmp/v && /tmp/v/bin/python -c 'from pip._vendor import requests; requests.get("https://fakeai:8000/v1/models")'`,
		"go":       `GOPROXY=https://fakeai:8000 GOSUMDB=off go mod download x.test/x@v1.0.0 2>&1 | tee /dev/stderr | grep -q 401`,
	} {
		if out, err := docker("", "run", "--rm", "--network", "agentruntime-e2e_world", "agentruntime-instance:dev", "bash", "-c", script); err != nil {
			t.Errorf("%s: %v %s", tool, err, out)
		}
	}
}

func TestMain(m *testing.M) {
	if out, _ := docker("", "ps", "-aq", "--filter", "name=^agentruntime-", "--filter", "name=^ar-i-"); out != "" {
		fmt.Println("AgentRuntime containers already exist on this machine; not touching them")
		os.Exit(1)
	}
	// A removed installation leaves its instances' data behind, and cleanup deletes these instances' volumes.
	for _, id := range instances {
		if out, _ := docker("", "volume", "ls", "-q", "--filter", "label=agentruntime.instance="+id); out != "" {
			fmt.Printf("%s already exist on this machine; not touching them\n", out)
			os.Exit(1)
		}
	}
	// eve's personal instance has a random end.
	if out, _ := docker("", "volume", "ls", "-q", "--filter", "name=ar-v-eve-"); out != "" {
		fmt.Printf("volume %s already exists on this machine; not touching it\n", out)
		os.Exit(1)
	}
	dir, err := os.MkdirTemp("", "ar-e2e")
	if err != nil {
		panic(err)
	}
	envFile = filepath.Join(dir, "env")
	env := "AGENTRUNTIME_SECRET=" + rand.Text() + rand.Text() + "\nAGENTRUNTIME_DOMAIN=" + domain +
		"\nAGENTRUNTIME_HTTPS_PORT=" + port + "\nAGENTRUNTIME_HTTP_PORT=8088\nOPENCODE_API_KEY=real-company-key\nAGENTRUNTIME_BACKUP_VOLUME=agentruntime-e2e-backups\n" +
		"COMPOSE_PROFILES=gateway\nAGENTRUNTIME_GATEWAY_PORT=" + gatewayPort + "\nAGENTRUNTIME_GATEWAY_PASSWORD=" + gatewayPassword + "\nAGENTRUNTIME_GATEWAY_KEY=" + rand.Text() + rand.Text() + "\n"
	// The images are built beforehand, without the proxy: it is one of the services they are built for.
	env += companyCA()
	if err := os.WriteFile(envFile, []byte(env), 0o600); err != nil {
		panic(err)
	}
	code := 1
	out, err := compose("build")
	if err == nil {
		err = os.WriteFile(envFile, []byte(env+"AGENTRUNTIME_PROXY=http://e2e:proxy-password@company-proxy:3128\n"), 0o600)
	}
	if err != nil {
		fmt.Println(err, out)
	} else if out, err := compose("up", "-d", "--wait"); err != nil {
		fmt.Println(out)
	} else {
		code = m.Run()
	}
	if code != 0 {
		out, _ := compose("logs", "--tail", "60", "edge", "manager", "egress", "gateway", "keycloak")
		fmt.Println(out)
	}
	if os.Getenv("E2E_KEEP") == "" {
		cleanup()
	}
	os.RemoveAll(dir)
	os.Exit(code)
}

func admin(t *testing.T, stdin string, args ...string) string {
	t.Helper()
	out, err := docker(stdin, append([]string{"exec", "-i", "agentruntime-edge", "agentruntime"}, args...)...)
	if err != nil {
		t.Fatalf("agentruntime %v: %v\n%s", args, err, out)
	}
	return out
}

func inside(id, script string) (string, error) {
	return docker("", "exec", "ar-i-"+id, "bash", "-c", script)
}

func eventually(t *testing.T, limit time.Duration, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(limit); time.Now().Before(end); time.Sleep(250 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("not within %v: %s", limit, what)
}

// person is one browser.
type person struct {
	t   *testing.T
	jar *cookiejar.Jar
	c   *http.Client
	at  string // where Pi Roam's page went after the last sign-in, if not to the start page
}

var tlsConfig = &tls.Config{InsecureSkipVerify: true} // Caddy's own authority

// Every name leads to this machine: Caddy and Keycloak differ in the port.
func dial(ctx context.Context, _, address string) (net.Conn, error) {
	_, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	return (&net.Dialer{}).DialContext(ctx, "tcp", "127.0.0.1:"+port)
}

func newPerson(t *testing.T) *person {
	jar, _ := cookiejar.New(nil)
	return &person{t: t, jar: jar, c: &http.Client{
		Jar: jar, Timeout: 3 * time.Minute,
		Transport:     &http.Transport{DialContext: dial, TLSClientConfig: tlsConfig},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

func (p *person) do(method, target, from, contentType, body string) (*http.Response, string) {
	p.t.Helper()
	req, err := http.NewRequest(method, target, strings.NewReader(body))
	if err != nil {
		p.t.Fatal(err)
	}
	if from != "" {
		req.Header.Set("Origin", from)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	req.Header.Set("Accept", "text/html")
	res, err := p.c.Do(req)
	if err != nil {
		p.t.Fatal(err)
	}
	defer res.Body.Close()
	out, _ := io.ReadAll(res.Body)
	return res, string(out)
}

func (p *person) login(name, password string) int {
	p.t.Helper()
	form := url.Values{"name": {name}, "password": {password}}.Encode()
	res, _ := p.do("POST", origin(domain)+"/login", origin(domain), "application/x-www-form-urlencoded", form)
	return res.StatusCode
}

// open goes from the portal into the instance as a browser does and returns the Pi Roam token.
func (p *person) open(id string) (string, bool) {
	p.t.Helper()
	res, body := p.do("POST", origin(domain)+"/open/"+id, origin(domain), "application/x-www-form-urlencoded", "")
	// A start that takes longer shows a page that reloads itself until the instance is ready.
	for until := time.Now().Add(3 * time.Minute); strings.Contains(body, `http-equiv="refresh"`) && time.Now().Before(until); {
		time.Sleep(2 * time.Second)
		res, body = p.do("GET", origin(domain)+"/open/"+id, "", "", "")
	}
	form := enterForm.FindStringSubmatch(body)
	if form == nil {
		p.t.Logf("open %s: %d", id, res.StatusCode)
		return "", false
	}
	res, body = p.do("POST", form[1], origin(domain), "application/x-www-form-urlencoded", "t="+form[2])
	at, err := res.Location()
	if err != nil {
		p.t.Fatalf("enter %s: %d %.200s", id, res.StatusCode, body)
	}
	host := id + "." + domain
	if at.Path != bridge || at.Fragment == "" {
		p.t.Fatalf("enter led to %s", at.Path)
	}
	raw, _ := json.Marshal(map[string]string{"note": at.Fragment})
	res, body = p.do("POST", origin(host)+bridge, origin(host), "application/json", string(raw))
	var answer struct{ Token, Open string }
	if json.Unmarshal([]byte(body), &answer); res.StatusCode != 200 || answer.Token == "" {
		p.t.Fatalf("bridge: %d %.200s", res.StatusCode, body)
	}
	p.at = answer.Open
	return answer.Token, true
}

// live opens Pi Roam's live connection. closed is closed when the server ends it.
func (p *person) live(id, token, from string) (status int, closed chan struct{}, hangUp func()) {
	p.t.Helper()
	host := id + "." + domain
	conn, err := tls.Dial("tcp", "127.0.0.1:"+port, &tls.Config{InsecureSkipVerify: true, ServerName: host, NextProtos: []string{"http/1.1"}})
	if err != nil {
		p.t.Fatal(err)
	}
	req, _ := http.NewRequest("GET", origin(host)+"/chord", nil)
	for _, c := range p.jar.Cookies(req.URL) {
		req.AddCookie(c)
	}
	for k, v := range map[string]string{
		"Origin": from, "Connection": "Upgrade", "Upgrade": "websocket", "Sec-WebSocket-Version": "13",
		"Sec-WebSocket-Key": "dGhlIHNhbXBsZSBub25jZQ==", "Sec-WebSocket-Protocol": "pi-roam, pi.token." + token,
	} {
		req.Header.Set(k, v)
	}
	if err := req.Write(conn); err != nil {
		p.t.Fatal(err)
	}
	r := bufio.NewReader(conn)
	res, err := http.ReadResponse(r, req)
	if err != nil {
		p.t.Fatal(err)
	}
	closed = make(chan struct{})
	if res.StatusCode != http.StatusSwitchingProtocols {
		conn.Close()
		close(closed)
		return res.StatusCode, closed, func() {}
	}
	go func() { io.Copy(io.Discard, r); close(closed) }()
	return res.StatusCode, closed, func() { conn.Close() }
}

func isClosed(c chan struct{}) bool {
	select {
	case <-c:
		return true
	default:
		return false
	}
}

func running(id string) bool {
	out, _ := docker("", "inspect", "-f", "{{.State.Running}}", "ar-i-"+id)
	return out == "true"
}

func TestStack(t *testing.T) {
	for _, name := range []string{"ada", "bob"} {
		admin(t, pass+"\n", "user", "add", name)
	}
	admin(t, "", "instance", "create", "it", "--name", "IT")
	admin(t, "", "instance", "create", "alice", "--name", "Personal")
	admin(t, "", "member", "add", "it", "ada", "--admin")
	admin(t, "", "member", "add", "it", "bob")
	admin(t, "", "member", "add", "alice", "ada")

	ada, bob := newPerson(t), newPerson(t)
	itOrigin := origin("it." + domain)

	if ada.login("ada", "wrong password!"); true {
		if res, body := ada.do("GET", origin(domain)+"/", "", "", ""); strings.Contains(body, "Personal") {
			t.Fatalf("wrong password let in: %d", res.StatusCode)
		}
	}
	ada.login("ada", pass)
	bob.login("bob", pass)
	if _, body := bob.do("GET", origin(domain)+"/", "", "", ""); !strings.Contains(body, "IT") || strings.Contains(body, "Personal") {
		t.Fatal("bob's list is wrong")
	}

	start := time.Now()
	adaToken, ok := ada.open("it")
	if !ok {
		t.Fatal("ada cannot open it")
	}
	t.Logf("first start: %v", time.Since(start).Round(time.Millisecond))
	bobToken, ok := bob.open("it")
	if !ok {
		t.Fatal("bob cannot open it")
	}
	if _, ok := ada.open("alice"); !ok {
		t.Fatal("ada cannot open her own")
	}

	t.Run("access", func(t *testing.T) {
		if _, ok := bob.open("alice"); ok {
			t.Error("bob opened ada's instance")
		}
		if s, _, _ := bob.live("alice", bobToken, origin("alice."+domain)); s != 401 {
			t.Errorf("bob's connection to ada's instance: %d", s)
		}
		if s, _, _ := newPerson(t).live("it", adaToken, itOrigin); s != 401 {
			t.Errorf("a stolen Pi Roam token without membership: %d", s)
		}
		if s, _, _ := ada.live("it", adaToken, "https://evil.example"); s != 403 {
			t.Errorf("foreign origin: %d", s)
		}
		for _, p := range []string{"/_pi-roam/sign-in/owner/", "/_p4/sign-in/owner/", "//_pi-roam/sign-in/owner/", "/_pi-roam/sign-in/%6fwner/", "/x/../_pi-roam/sign-in/owner/"} {
			if res, body := ada.do("GET", itOrigin+p, "", "", ""); strings.Contains(body, "link.css") {
				t.Errorf("owner page reachable at %s: %d", p, res.StatusCode)
			}
		}
		if res, body := ada.do("GET", itOrigin+"/", "", "", ""); res.StatusCode != 200 || !strings.Contains(body, "<script") {
			t.Errorf("page: %d", res.StatusCode)
		}
	})

	t.Run("isolation", func(t *testing.T) {
		works := map[string]string{
			"web through egress": "curl -sf -m 20 -o /dev/null https://github.com",
			"git":                "cd /tmp && rm -rf r && git clone -q --depth 1 https://github.com/octocat/Hello-World r",
			"npm":                "cd /tmp && npm view is-odd version",
			"home is writable":   "touch ~/x",
		}
		for name, script := range works {
			if out, err := inside("it", script); err != nil {
				t.Errorf("%s: %v %.300s", name, err, out)
			}
		}
		refused := map[string]string{
			"direct internet":      "curl -s -m 5 --noproxy '*' https://1.1.1.1",
			"other instance":       "curl -s -m 5 --noproxy '*' http://ar-i-alice:8799",
			"other via egress":     "curl -sf -m 5 http://ar-i-alice/",
			"manager":              "curl -s -m 5 --noproxy '*' http://agentruntime-manager:8081/healthz || curl -s -m 5 --noproxy '*' http://manager:8081/healthz",
			"manager via egress":   "curl -sf -m 5 http://agentruntime-manager/ || curl -sf -m 5 http://agentruntime-edge/",
			"host":                 "curl -s -m 5 --noproxy '*' http://host.docker.internal:" + port,
			"host via egress":      "curl -sf -m 5 -k https://host.docker.internal",
			"metadata":             "curl -s -m 5 --noproxy '*' http://169.254.169.254/",
			"metadata via egress":  "curl -sf -m 5 http://169.254.169.254/",
			"private via egress":   "curl -sf -m 5 -k https://10.0.0.1/",
			"policy":               "echo x >> /etc/pi/pi.json",
			"plugin":               "touch /opt/agentruntime/plugins/bridge/x",
			"bridge key":           "echo x >> /run/agentruntime/bridge-key",
			"root":                 "test $(id -u) = 0 || sudo -n true",
			"company key":          "grep -rqs real-company-key /proc/*/environ /run/agentruntime /etc/pi ~",
			"wrong AI token":       "curl -sf -m 5 -H 'Authorization: Bearer nope' -d '{}' http://egress:3129/opencode/chat/completions",
			"instance knows peers": "getent hosts ar-i-alice",
		}
		for name, script := range refused {
			if out, err := inside("it", script); err == nil {
				t.Errorf("%s was possible: %.200s", name, out)
			}
		}
	})

	t.Run("optional look", func(t *testing.T) {
		maui := regexp.MustCompile(`tk\.maui +on `)
		listed := func() string {
			t.Helper()
			out, err := inside("it", "pi-roam plugin list")
			if err != nil {
				t.Fatal(err, out)
			}
			return out
		}
		if out := listed(); strings.Contains(out, "tk.maui") {
			t.Error("not off by default:", out)
		}
		// Also fails if the server or the page can't load it.
		if out, err := inside("it", "pi-roam plugin install /opt/agentruntime/optional/maui --yes"); err != nil || !maui.MatchString(listed()) {
			t.Error("on:", err, out)
		}
		if out, err := inside("it", "cp -r /opt/agentruntime/optional/maui ~/own && pi-roam plugin install ~/own --yes"); err == nil || !strings.Contains(out, "not allowed by device policy") {
			t.Error("a member's own plugin:", err, out)
		}
		if out, err := inside("it", "pi-roam plugin remove /opt/agentruntime/optional/maui"); err != nil || strings.Contains(listed(), "tk.maui") {
			t.Error("off:", err, out)
		}
	})

	t.Run("company AI key", func(t *testing.T) {
		ask := "curl -sN -m 10 -H \"Authorization: Bearer $(cat /run/agentruntime/llm-token)\" -d '{\"messages\":[]}' http://egress:3129/opencode/chat/completions"
		// The fake AI refuses anything but the real key at the real path.
		if out, err := inside("it", ask); err != nil || !strings.Contains(out, "data: [DONE]") || strings.Contains(out, "real-company-key") {
			t.Errorf("AI request: %v %.300s", err, out)
		}
		stolen, _ := inside("it", "cat /run/agentruntime/llm-token")
		if out, err := inside("alice", strings.Replace(strings.Replace(ask, "$(cat /run/agentruntime/llm-token)", stolen, 1), "-sN", "-sfN", 1)); err == nil {
			t.Errorf("it's token worked in alice: %.200s", out)
		}
	})

	pi := func(id, token, want string) (string, error) {
		script, err := os.ReadFile("agent.mjs")
		if err != nil {
			t.Fatal(err)
		}
		return docker(string(script), "exec", "-i", "-e", "PI_TOKEN="+token, "-e", "WANT="+want, "ar-i-"+id, "node", "-")
	}

	t.Run("agent works", func(t *testing.T) {
		// The fake AI asks for a shell command and repeats what it printed.
		if out, err := pi("it", bobToken, "hello-from-it"); err != nil {
			t.Error(out)
		}
	})

	t.Run("a demoted admin", func(t *testing.T) {
		if out, _ := pi("it", adaToken, "role"); out != "admin" {
			t.Fatalf("ada is %q", out)
		}
		if out, _ := pi("it", bobToken, "role"); out != "member" {
			t.Fatalf("bob is %q", out)
		}
		admin(t, "", "member", "add", "it", "ada")
		eventually(t, 15*time.Second, "her earlier Pi Roam sign-in is no admin's", func() bool {
			out, _ := pi("it", adaToken, "role")
			return out == "member"
		})
		admin(t, "", "member", "add", "it", "ada", "--admin")
		if adaToken, ok = ada.open("it"); !ok {
			t.Fatal("ada cannot open it after a role change")
		}
	})

	t.Run("limited rights for users", func(t *testing.T) {
		table, err := os.ReadFile("../../plugins/bridge/test/rights.mjs")
		if err != nil {
			t.Fatal(err)
		}
		check := func(token, column, place string) {
			t.Helper()
			if out, err := docker(string(table), "exec", "-i", "-w", "/opt/pi-roam", "-e", "BOSS="+adaToken, "-e", "PERSON="+token,
				"-e", "COLUMN="+column, "-e", "PLACE="+place, "ar-i-it", "node", "--input-type=module", "-"); err != nil {
				t.Errorf("%s: %s", column, out)
			}
		}
		check(adaToken, "admin", "")
		check(bobToken, "user", "")

		// Bob stays connected, and what he may do changes without a restart.
		s, closed, hangUp := bob.live("it", bobToken, itOrigin)
		defer hangUp()
		admin(t, "", "instance", "limited-users", "it", "on")
		if bobToken, ok = bob.open("it"); !ok || s != 101 || isClosed(closed) {
			t.Fatal("bob can't go on", s)
		}
		own := regexp.MustCompile(`^/at/w/([^/?]+)\?`).FindStringSubmatch(bob.at)
		if own == nil {
			t.Fatalf("signing in does not lead to his project: %q", bob.at)
		}
		check(adaToken, "admin", "")
		check(bobToken, "limited", "")
		check(bobToken, "own", own[1])
		script, err := os.ReadFile("agent.mjs")
		if err != nil {
			t.Fatal(err)
		}
		if out, err := docker(string(script), "exec", "-i", "-e", "PI_TOKEN="+bobToken, "-e", "WANT=hello-from-it", "-e", "PLACE="+own[1], "ar-i-it", "node", "-"); err != nil {
			t.Error(out)
		}
		if adaToken, ok = ada.open("it"); !ok || ada.at != "" {
			t.Errorf("ada, an admin, was led to %q", ada.at)
		}

		// His project is his after a stop too.
		admin(t, "", "instance", "stop", "it")
		first := bob.at
		if bobToken, ok = bob.open("it"); !ok || bob.at != first {
			t.Errorf("after a restart: %q, was %q", bob.at, first)
		}
		admin(t, "", "instance", "limited-users", "it", "off")
		if bobToken, ok = bob.open("it"); !ok || bob.at != "" {
			t.Errorf("switched off, he was led to %q", bob.at)
		}
		if adaToken, ok = ada.open("it"); !ok {
			t.Fatal("ada cannot open it")
		}
		check(bobToken, "user", "")
	})

	t.Run("a key per team", func(t *testing.T) {
		key := func(stdin string, args ...string) {
			t.Helper()
			if out, err := docker(stdin, append([]string{"exec", "-i", "agentruntime-egress", "agentruntime", "key"}, args...)...); err != nil {
				t.Fatal(out)
			}
		}
		used := func(id, want string) {
			t.Helper()
			if out, err := inside(id, "curl -sfN -m 10 -H \"Authorization: Bearer $(cat /run/agentruntime/llm-token)\" -d '{}' http://egress:3129/opencode/chat/completions"); (err == nil) != (want != "") {
				t.Fatalf("%s: %v %.200s", id, err, out)
			}
			if log, _ := docker("", "logs", "--tail", "1", "agentruntime-egress"); want != "" && !strings.Contains(log, "instance="+id+" key="+want) {
				t.Fatalf("%s should have used %s: %s", id, want, log)
			}
		}
		used("it", "default")
		key("real-team-key\n", "add", "team")
		key("", "assign", "it", "team")
		key("", "assign", "alice", "none")
		used("it", "team")
		used("alice", "")
		key("", "assign", "alice", "team") // one key for several
		used("alice", "team")
		// The manager can read it too, as it must know the plan.
		if out, err := docker("", "exec", "agentruntime-manager", "cat", "/keys/ai-keys.json"); err != nil {
			t.Error(out)
		}
		if out, _ := docker("", "logs", "agentruntime-egress"); strings.Contains(out, "real-team-key") {
			t.Error("the log shows a key")
		}
	})

	t.Run("remove a member", func(t *testing.T) {
		s, adaClosed, adaHangUp := ada.live("it", adaToken, itOrigin)
		defer adaHangUp()
		s2, bobClosed, _ := bob.live("it", bobToken, itOrigin)
		if s != 101 || s2 != 101 {
			t.Fatalf("live connections: %d %d", s, s2)
		}
		time.Sleep(3 * time.Second)
		if isClosed(adaClosed) || isClosed(bobClosed) {
			t.Fatal("connections do not stay open")
		}
		admin(t, "", "member", "remove", "it", "bob", "--no-restart")
		eventually(t, 3*time.Second, "bob is cut off", func() bool { return isClosed(bobClosed) })
		if s, _, _ := bob.live("it", bobToken, itOrigin); s != 401 {
			t.Errorf("bob again: %d", s)
		}
		if isClosed(adaClosed) {
			t.Error("ada was cut off too")
		}
	})

	t.Run("nothing a removed member started goes on", func(t *testing.T) {
		admin(t, "", "member", "add", "it", "bob")
		token, ok := bob.open("it")
		if !ok {
			t.Fatal("bob cannot open it")
		}
		// One program of his own, and one his agent runs in a task.
		sleeping := func() string {
			out, err := inside("it", `cat /proc/[0-9]*/cmdline 2>/dev/null | tr -c '[:alnum:]' ' ' | grep -o 'sleep 9876[56]' | sort -u | xargs`)
			if err != nil {
				t.Fatal(out)
			}
			return strings.TrimSpace(out)
		}
		script, err := os.ReadFile("agent.mjs")
		if err != nil {
			t.Fatal(err)
		}
		if out, err := docker("", "exec", "-d", "ar-i-it", "sleep", "98766"); err != nil {
			t.Fatal(out)
		}
		said := make(chan string, 1)
		go func() {
			out, err := docker(string(script), "exec", "-i", "-e", "PI_TOKEN="+token, "-e", "WANT=never", "-e", "PROMPT=LONG TASK", "ar-i-it", "node", "-")
			said <- fmt.Sprint(out, " (", err, ")")
		}()
		defer func() {
			if t.Failed() {
				select {
				case out := <-said:
					t.Log("the client:", out)
				case <-time.After(2 * time.Minute): // agent.mjs gives up after 90 s
					t.Log("the client is still running")
				}
			}
		}()
		eventually(t, 30*time.Second, "both programs run", func() bool { return sleeping() == "sleep 98765 sleep 98766" })
		// When memory runs out, Linux takes the agent's program first, then its session, and never Pi Roam's server.
		if out, _ := inside("it", `for p in /proc/[0-9]*; do [ "$(tr '\0' ' ' <$p/cmdline)" != "sleep 98765 " ] ||
			cat $p/oom_score_adj /proc/$(awk '/^PPid/ {print $2}' $p/status)/oom_score_adj; done 2>/dev/null; cat /proc/1/oom_score_adj`); out != "500\n0\n-1000" {
			t.Errorf("who is killed first: %q", out)
		}
		admin(t, "", "member", "remove", "it", "bob")
		if out := sleeping(); out != "" {
			t.Errorf("still running: %s", out)
		}
		defer func() {
			// Pi Roam must not take his task up again once others are back.
			time.Sleep(20 * time.Second)
			if out := sleeping(); out != "" {
				t.Errorf("runs again after the restart: %s", out)
			}
		}()
		eventually(t, 60*time.Second, "ada is connected again without doing anything", func() bool {
			s, _, hangUp := ada.live("it", adaToken, itOrigin)
			hangUp()
			return s == 101
		})
	})

	t.Run("services come back", func(t *testing.T) {
		if out, err := compose("up", "-d", "--wait", "--force-recreate", "egress", "edge"); err != nil {
			t.Fatal(out)
		}
		eventually(t, 60*time.Second, "egress reachable again", func() bool {
			_, err := inside("it", "curl -sf -m 5 -o /dev/null https://github.com")
			return err == nil
		})
		eventually(t, 60*time.Second, "edge reaches the instance again", func() bool {
			s, _, hangUp := ada.live("it", adaToken, itOrigin)
			hangUp()
			return s == 101
		})
	})

	t.Run("stop, removal while stopped, wake", func(t *testing.T) {
		admin(t, "", "member", "add", "it", "bob")
		bobToken, ok := bob.open("it")
		if !ok {
			t.Fatal("bob is back but cannot open it")
		}
		inside("it", "echo first > ~/kept")
		admin(t, "", "instance", "stop", "it")
		admin(t, "", "member", "remove", "it", "bob")
		eventually(t, 5*time.Second, "background requests to a stopped instance get 503", func() bool {
			s, _, _ := ada.live("it", adaToken, itOrigin)
			return s == 503
		})
		if running("it") {
			t.Fatal("a background request woke it")
		}
		start := time.Now()
		if adaToken, ok = ada.open("it"); !ok {
			t.Fatal("ada cannot wake it")
		}
		t.Logf("wake: %v", time.Since(start).Round(time.Millisecond))
		if out, _ := inside("it", "cat ~/kept"); out != "first" {
			t.Errorf("data after a stop: %q", out)
		}
		// Ada's own cookie with Bob's token: Pi Roam itself must have forgotten him.
		if s, _, _ := ada.live("it", bobToken, itOrigin); s == 101 {
			t.Error("bob's Pi Roam sign-in survived his removal")
		}
	})

	t.Run("backup and restore", func(t *testing.T) {
		out := admin(t, "", "instance", "backup", "it")
		var file string
		for _, w := range strings.Fields(out) {
			if strings.HasPrefix(w, "it-") && strings.Contains(w, ".tar.gz") {
				file = strings.Trim(w, ".,'\"")
			}
		}
		if file == "" {
			t.Fatalf("no file name in %q", out)
		}
		inside("it", "echo second > ~/kept; echo new > ~/later")
		admin(t, "", "instance", "restore", "it", file)
		if adaToken, ok = ada.open("it"); !ok {
			t.Fatal("cannot open after a restore")
		}
		if out, _ := inside("it", "cat ~/kept; ls ~/later 2>/dev/null; stat -c %U ~/kept"); out != "first\npi" {
			t.Errorf("restored: %q", out)
		}
	})

	t.Run("idle stop", func(t *testing.T) {
		admin(t, "", "instance", "keep-running", "alice", "on")
		if _, ok := ada.open("alice"); !ok {
			t.Fatal("cannot open alice")
		}
		// Starting alice may take longer than the idle timeout, which stops it.
		if adaToken, ok = ada.open("it"); !ok {
			t.Fatal("cannot open it")
		}
		// Pi Roam drops this simple client after about half a minute, so it connects again and again. A browser stays.
		for range 5 {
			s, _, hangUp := ada.live("it", adaToken, itOrigin)
			if s != 101 {
				t.Fatalf("stopped while in use: %d", s)
			}
			time.Sleep(16 * time.Second)
			hangUp()
		}
		eventually(t, 3*time.Minute, "it stops when idle", func() bool { return !running("it") })
		if !running("alice") {
			t.Error("keep-running was ignored")
		}
	})

	t.Run("admin page", func(t *testing.T) {
		admin(t, pass+"\n", "user", "add", "root")
		boss := newPerson(t)
		boss.login("root", pass)
		page := func(path string) (int, string) {
			res, body := boss.do("GET", origin(domain)+path, "", "", "")
			return res.StatusCode, body
		}
		post := func(path string, form url.Values) {
			t.Helper()
			res, body := boss.do("POST", origin(domain)+path, origin(domain), "application/x-www-form-urlencoded", form.Encode())
			if res.StatusCode != http.StatusSeeOther {
				t.Fatalf("POST %s: %d %s", path, res.StatusCode, body)
			}
		}
		if status, _ := page("/admin"); status != http.StatusNotFound {
			t.Fatalf("before being an admin: %d", status)
		}
		admin(t, "", "user", "admin", "root", "on")
		if status, body := page("/admin"); status != 200 || !strings.Contains(body, "of 20 places") {
			t.Fatalf("overview: %d %s", status, body)
		}
		post("/admin/people", url.Values{"name": {"dora"}, "password": {pass}, "again": {pass}})
		post("/admin/instances", url.Values{"id": {"ops"}, "name": {"Operations"}})
		post("/admin/instances/ops/members", url.Values{"user": {"dora"}, "role": {"member"}})
		post("/admin/instances/ops/key", url.Values{"key": {"team"}})
		if _, body := page("/admin/instances/ops"); !strings.Contains(body, `<option value="team" selected`) {
			t.Error("the key is not shown:", body)
		}
		if _, body := page("/admin/keys"); !strings.Contains(body, "team") || strings.Contains(body, "real-team-key") {
			t.Error("keys page:", body)
		}
		post("/admin/new-key", url.Values{"name": {"web"}, "provider": {"opencode"}, "secret": {"real-web-key"}, "password": {pass}})
		post("/admin/keys/web/replace", url.Values{"provider": {"opencode"}, "secret": {"real-web-key-2"}, "password": {pass}})
		post("/admin/keys/web/delete", url.Values{})
		for _, c := range []string{"agentruntime-caddy", "agentruntime-edge", "agentruntime-egress"} {
			if out, err := docker("", "logs", c); err != nil || strings.Contains(out, "real-web-key") {
				t.Errorf("the log of %s shows a key, or can't be read: %v", c, err)
			}
		}
		post("/admin/instances/ops/members/dora/remove", url.Values{})
		eventually(t, 30*time.Second, "the restart is done", func() bool {
			_, body := page("/admin/instances/ops")
			return strings.Contains(body, "It was not running.")
		})
		if _, body := page("/admin/audit?instance=ops"); !strings.Contains(body, "member remove") || !strings.Contains(body, "key assign team") || !strings.Contains(body, ">root<") {
			t.Error("audit log:", body)
		}
		// The key list is closed to instances: they reach that port, without the token.
		if out, err := inside("it", "curl -sf -m 5 -H \"Authorization: Bearer $(cat /run/agentruntime/llm-token)\" http://egress:3129/_agentruntime/keys"); err == nil {
			t.Error("an instance listed the keys:", out)
		}
		if out, err := inside("it", "getent hosts egress-admin"); err == nil {
			t.Error("an instance sees the key admin network:", out)
		}
	})
	t.Run("company certificate authority", testCompanyCA)
	t.Run("AI gateway", func(t *testing.T) { testGateway(t, ada) })

	t.Run("disable a user", func(t *testing.T) {
		admin(t, "", "user", "disable", "ada")
		if _, body := ada.do("GET", origin(domain)+"/", "", "", ""); strings.Contains(body, "Personal") {
			t.Error("a disabled user still sees the list")
		}
	})
	t.Run("company login", func(t *testing.T) { testCompanyLogin(t, pi) })
}
