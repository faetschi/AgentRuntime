package edge

import (
	"crypto/rand"
	_ "embed"
	"html/template"
	"io"
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/faetschi/agentruntime/internal/store"
)

//go:embed style.css
var style string

// The policy allows no style attributes and no images but those drawn here.
var pages = template.Must(template.New("").Parse(`
{{define "head"}}<!doctype html>
<html lang="en">
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="color-scheme" content="light dark">
<title>{{with .}}{{.}} – {{end}}AgentRuntime</title>
<link rel="stylesheet" href="/_agentruntime/style.css">{{end}}

{{define "brand"}}<svg class="mark" viewBox="0 0 22 22" aria-hidden="true"><rect x="1" y="1" width="20" height="20" rx="4"/><circle cx="7" cy="7" r="2.6" class="lit"/><circle cx="15" cy="7" r="2.6" class="lit"/><circle cx="7" cy="15" r="2.6" class="lit"/><circle cx="15" cy="15" r="2.6"/></svg>AgentRuntime{{end}}

{{define "state"}}<span class="state {{.}}">{{if eq . "running"}}Running{{else if eq . "stopped"}}Stopped{{else}}State unknown{{end}}</span>{{end}}

{{define "gate"}}{{template "head" .}}
<body class="gate">
<main>
<p class="brand">{{template "brand"}}</p>{{end}}

{{define "login"}}{{template "gate" "Log in"}}
<h1>Log in</h1>
<p class="lead">Your company's workspaces for people and AI agents.</p>
{{with .Error}}<p class="error" role="alert">{{.}}</p>{{end}}
{{if .Company}}<a class="button" href="/oidc/login">Log in with your company account</a>{{end}}
{{if .Local}}{{if .Company}}<h2>Or with a password</h2>
<p class="lead">Only for accounts your administrator made here.</p>{{end}}
<form method="post" action="/login">
<label>User name <input name="name" autocomplete="username" autocapitalize="none" required></label>
<label>Password <input name="password" type="password" autocomplete="current-password" required></label>
<button{{if .Company}} class="quiet"{{end}}>Log in</button>
</form>{{end}}{{end}}

{{define "list"}}{{template "head" "My instances"}}
<body class="portal">
<header class="bar-top"><p class="brand">{{template "brand"}}</p>
{{if .Admin}}<a href="/admin">Admin</a>{{end}}
<form method="post" action="/logout"><button class="quiet">Log out</button></form></header>
<main>
<h1>Hello, {{.User}}</h1>
{{if .Instances}}<p class="lead">These are your instances. An instance is a workspace where you and AI agents work together. Files and chats stay when it stops.</p>{{end}}
<ul>{{range .Instances}}
<li><div><strong>{{.Name}}</strong>{{template "state" .State}}<small>{{if eq .State "running"}}Opens at once{{else if eq .State "stopped"}}Starts when you open it, in about 20 seconds{{else}}Try to open it, or come back in a moment{{end}}</small></div>
<form method="post" action="/open/{{.ID}}"><button aria-label="Open {{.Name}}">Open</button></form></li>{{else}}
<li class="empty"><div><strong>You have no instances yet</strong>An instance is a workspace where you and AI agents work together. Ask your administrator to add you to one, then reload this page.</div></li>{{end}}
</ul>{{end}}

{{define "starting"}}{{template "head" "Starting"}}
{{if .}}<meta http-equiv="refresh" content="2;url={{.}}">{{else}}<meta http-equiv="refresh" content="2">{{end}}
<body class="gate">
<main>
<p class="brand">{{template "brand"}}</p>
<h1>Starting the instance…</h1>
<p role="status"><span class="state busy">Starting</span></p>
<p>This usually takes 20 seconds, and longer after an update. This page goes on by itself.</p>{{end}}

{{define "enter"}}{{template "gate" "Opening"}}
<h1>Opening the instance…</h1>
<form method="post" action="{{.Action}}"><input type="hidden" name="t" value="{{.Ticket}}"><button>Continue</button></form>
<script nonce="{{.Nonce}}">document.forms[0].submit()</script>{{end}}

{{define "error"}}{{template "gate" ""}}
<h1>{{.}}</h1>
<p><a href="/">Back to AgentRuntime</a></p>{{end}}
`))

func render(w http.ResponseWriter, status int, name string, data any) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	if err := pages.ExecuteTemplate(w, name, data); err != nil {
		slog.Error("rendering page", "page", name, "error", err)
	}
}

func fail(w http.ResponseWriter, err error) {
	slog.Error("portal", "error", err)
	render(w, http.StatusServiceUnavailable, "error", "Something went wrong. Try again in a moment.")
}

func (e *edge) portalHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", e.home)
	mux.HandleFunc("GET "+stylePath, serveStyle)
	mux.HandleFunc("POST /login", e.login)
	if e.sso != nil {
		mux.HandleFunc("GET /oidc/login", e.startCompanyLogin)
		mux.HandleFunc("GET /oidc/callback", e.companyCallback)
	}
	mux.HandleFunc("POST /logout", e.logout)
	mux.HandleFunc("POST /open/{id}", e.openInstance)
	mux.HandleFunc("GET /open/{id}", e.openInstance)
	admin := e.adminHandler()
	mux.Handle("/admin", admin)
	mux.Handle("/admin/", admin)
	mux.HandleFunc("/", notFound)
	csp := e.csp("'none'")
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", csp)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		// Anything stricter makes browsers send "Origin: null" to the instance's enter page, which checks it.
		h.Set("Referrer-Policy", "strict-origin")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		h.Set("Strict-Transport-Security", "max-age=31536000")
		h.Set("Cache-Control", "no-store")
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			if r.Header.Get("Origin") != "https://"+e.host {
				render(w, http.StatusForbidden, "error", "Request refused")
				return
			}
			r.Body = http.MaxBytesReader(w, r.Body, 4096)
		}
		mux.ServeHTTP(w, r)
	})
}

func serveStyle(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/css; charset=utf-8")
	io.WriteString(w, style)
}

// csp is the portal's policy. Opening an instance posts a form to its host, which form-action must allow.
func (e *edge) csp(scripts string) string {
	return "default-src 'none'; style-src 'self'; script-src " + scripts + "; form-action 'self' https://*." + e.host + "; base-uri 'none'; frame-ancestors 'none'"
}

// session returns the portal session, or ok false after answering.
func (e *edge) session(w http.ResponseWriter, r *http.Request) (token string, u store.User, ok bool) {
	if c, err := r.Cookie(portalCookie); err == nil {
		token = c.Value
	}
	u, ok, err := e.store.PortalSession(token)
	if err != nil {
		fail(w, err)
		return "", u, false
	}
	if !ok {
		if r.Method == http.MethodGet {
			e.loginPage(w, http.StatusOK, "")
		} else {
			http.Redirect(w, r, "/", http.StatusSeeOther)
		}
	}
	return token, u, ok
}

func (e *edge) home(w http.ResponseWriter, r *http.Request) {
	_, u, ok := e.session(w, r)
	if !ok {
		return
	}
	mine, err := e.store.InstancesOf(u.ID)
	if err != nil {
		fail(w, err)
		return
	}
	type row struct{ ID, Name, State string }
	rows := make([]row, len(mine))
	states := e.states(r.Context(), mine)
	for n, i := range mine {
		rows[n] = row{i.ID, i.Name, states[i.ID]}
	}
	render(w, http.StatusOK, "list", map[string]any{"User": u.Display, "Admin": u.Admin, "Instances": rows})
}

func (e *edge) loginPage(w http.ResponseWriter, status int, message string) {
	render(w, status, "login", struct {
		Error          string
		Company, Local bool
	}{message, e.sso != nil, !e.localOff})
}

// startSession replaces the browser's earlier session with a new one of u.
func (e *edge) startSession(w http.ResponseWriter, r *http.Request, u store.User) (string, error) {
	if c, err := r.Cookie(portalCookie); err == nil {
		if err := e.store.EndSession(c.Value); err != nil {
			return "", err
		}
	}
	return e.store.NewSession(u.ID)
}

func (e *edge) login(w http.ResponseWriter, r *http.Request) {
	if e.localOff {
		e.loginPage(w, http.StatusForbidden, "Logging in with a password is turned off.")
		return
	}
	name, password := strings.ToLower(r.PostFormValue("name")), r.PostFormValue("password")
	if len(name) > 64 {
		name = name[:64]
	}
	// One client never gets all the password checks at once, so it can't keep the others waiting behind it.
	release, ok := e.clients.acquire(r.Context(), clientAddress(r))
	if !ok {
		w.Header().Set("Retry-After", "5")
		e.loginPage(w, http.StatusTooManyRequests, "Too many logins from your network at once. Try again in a moment.")
		return
	}
	defer release()
	if wait := e.throttle.attempt(name); wait > 0 {
		seconds := strconv.Itoa(int(math.Ceil(wait.Seconds())))
		w.Header().Set("Retry-After", seconds)
		e.loginPage(w, http.StatusTooManyRequests, "Too many attempts. Try again in "+seconds+" seconds.")
		return
	}
	select {
	case e.hashing <- struct{}{}:
	case <-r.Context().Done():
		return
	}
	u, ok, err := e.store.Login(name, password)
	<-e.hashing
	if err != nil {
		fail(w, err)
		return
	}
	if !ok {
		slog.Info("login failed")
		e.loginPage(w, http.StatusUnauthorized, "Wrong user name or password.")
		return
	}
	e.throttle.reset(name)
	token, err := e.startSession(w, r, u)
	if err == nil {
		err = e.store.Audit(u.Name, "login", "")
	}
	if err != nil {
		fail(w, err)
		return
	}
	setPortalCookie(w, token, int(store.SessionLifetime.Seconds()))
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func setPortalCookie(w http.ResponseWriter, value string, maxAge int) {
	setCookie(w, portalCookie, value, maxAge)
}

func setCookie(w http.ResponseWriter, name, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{Name: name, Value: value, Path: "/", MaxAge: maxAge, Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode})
}

func (e *edge) logout(w http.ResponseWriter, r *http.Request) {
	token, u, ok := e.session(w, r)
	if !ok {
		return
	}
	err := e.store.EndSession(token)
	if err == nil {
		err = e.store.Audit(u.Name, "logout", "")
	}
	if err != nil {
		fail(w, err)
		return
	}
	setPortalCookie(w, "", -1)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (e *edge) openInstance(w http.ResponseWriter, r *http.Request) {
	token, u, ok := e.session(w, r)
	if !ok {
		return
	}
	mine, err := e.store.InstancesOf(u.ID)
	if err != nil {
		fail(w, err)
		return
	}
	id := r.PathValue("id")
	member := false
	for _, i := range mine {
		member = member || i.ID == id
	}
	if !member {
		render(w, http.StatusNotFound, "error", "No such instance, or you are not a member")
		return
	}
	var s *start
	if r.Method == http.MethodPost {
		s = e.startInstance(id, 0)
	} else if s = e.lastStart(id); s == nil {
		// A GET only reports on a start: any site can send someone to this address.
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	if !e.await(r.Context(), s) {
		render(w, http.StatusOK, "starting", "/open/"+id)
		return
	}
	if s.err != nil {
		render(w, http.StatusServiceUnavailable, "error", unavailableMessage(s.err))
		return
	}
	ticket, err := e.store.NewTicket(token, id)
	if err != nil {
		fail(w, err)
		return
	}
	// A form and not a redirect: after a redirect to another host, Chrome sends "Origin: null".
	nonce := rand.Text()
	w.Header().Set("Content-Security-Policy", e.csp("'nonce-"+nonce+"'"))
	render(w, http.StatusOK, "enter", map[string]string{"Action": "https://" + id + "." + e.host + enterPath, "Ticket": ticket, "Nonce": nonce})
}

// throttle slows repeated failures per user name. The wait is capped and refused attempts do not extend it,
// so an attacker cannot lock a name out beyond the attack itself.
type throttle struct {
	mu    sync.Mutex
	names map[string]*attempts
}

type attempts struct {
	count int
	next  time.Time
}

const (
	freeAttempts = 5
	maxWait      = 30 * time.Second
	forgetAfter  = 15 * time.Minute
)

// attempt returns how long to wait, or zero and counts this attempt as a failure until reset.
func (t *throttle) attempt(name string) time.Duration {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := time.Now()
	if t.names == nil || len(t.names) >= 10000 {
		old := t.names
		t.names = map[string]*attempts{}
		for n, a := range old {
			if now.Sub(a.next) < forgetAfter && a.count > freeAttempts {
				t.names[n] = a
			}
		}
	}
	a := t.names[name]
	if a == nil || now.Sub(a.next) >= forgetAfter {
		a = &attempts{}
		t.names[name] = a
	}
	if wait := a.next.Sub(now); wait > 0 {
		return wait
	}
	a.count++
	a.next = now
	if over := a.count - freeAttempts; over >= 0 {
		a.next = now.Add(min(time.Second<<min(over, 5), maxWait))
	}
	return 0
}

func (t *throttle) reset(name string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.names, name)
}
