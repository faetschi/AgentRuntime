package edge

import (
	"crypto/rand"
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

const style = `:root{color-scheme:light dark;--line:#8884}
body{font:16px/1.5 system-ui,sans-serif;max-width:32rem;margin:0 auto;padding:1.5rem 1rem}
h1{font-size:1.4rem}
input,button{font:inherit;padding:.6rem .9rem;border:1px solid var(--line);border-radius:.4rem;box-sizing:border-box}
label{display:block;margin-bottom:1rem}label input{display:block;width:100%}
button{cursor:pointer;background:#2563eb;color:#fff;border-color:transparent}
a.button{display:block;text-align:center;padding:.6rem .9rem;border-radius:.4rem;background:#2563eb;color:#fff;text-decoration:none;margin-bottom:1.5rem}
button.quiet{background:none;color:inherit;border-color:var(--line)}
ul{list-style:none;padding:0}
li{display:flex;gap:1rem;align-items:center;justify-content:space-between;padding:.8rem 0;border-bottom:1px solid var(--line)}
li div{min-width:0;overflow-wrap:anywhere}small{display:block;opacity:.7}
.error{color:#dc2626}
:focus-visible{outline:3px solid #d97706;outline-offset:2px}
body:has(.admin){max-width:62rem;overflow-wrap:break-word}
code{overflow-wrap:anywhere}
h2{font-size:1.15rem;margin-top:2rem}
nav{display:flex;flex-wrap:wrap;gap:.25rem 1rem;padding-bottom:.6rem;border-bottom:1px solid var(--line)}
select{font:inherit;padding:.55rem;border:1px solid var(--line);border-radius:.4rem;max-width:100%}
label select{display:block;width:100%}
label.check input{display:inline;width:auto;margin-right:.5rem}
.narrow{max-width:32rem}
.row{display:flex;flex-wrap:wrap;gap:.75rem;align-items:flex-end;margin-bottom:1rem}
.row label{margin:0;min-width:0;max-width:100%}
.row form{margin:0}
table{width:100%;border-collapse:collapse;margin-bottom:1rem}
th,td{text-align:left;vertical-align:top;padding:.5rem .75rem .5rem 0;border-bottom:1px solid var(--line)}
td .row{margin:0;gap:.5rem}
.item{display:inline-block;margin-right:.6rem}
dl{display:flex;flex-wrap:wrap;gap:1rem}dl div{flex:1 1 10rem;border:1px solid var(--line);border-radius:.4rem;padding:.75rem}dd{margin:0;font-size:1.6rem}dd small{font-size:1rem}
.tag{font-size:.8rem;border:1px solid var(--line);border-radius:1rem;padding:0 .5rem;white-space:nowrap}
.done{border-left:4px solid #16a34a;padding-left:.75rem}
.warn{border-left:4px solid #d97706;padding-left:.75rem}
button.danger{background:#dc2626}
@media(min-width:40rem){td[data-label=When]{white-space:nowrap}}
@media(max-width:40rem){
thead{position:absolute;width:1px;height:1px;overflow:hidden;clip-path:inset(50%)}
table,tbody,tr{display:block}
tr{padding:.5rem 0;border-bottom:1px solid var(--line)}
td{display:flex;gap:.75rem;border:0;padding:.15rem 0;overflow-wrap:anywhere}
td[data-label]::before{content:attr(data-label);flex:0 0 5rem;opacity:.7}
td>*{min-width:0}
}
`

var pages = template.Must(template.New("").Parse(`
{{define "head"}}<!doctype html>
<html lang="en">
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>AgentRuntime</title>
<link rel="stylesheet" href="/_agentruntime/style.css">
<main>{{end}}

{{define "login"}}{{template "head"}}
<h1>AgentRuntime</h1>
{{with .Error}}<p class="error" role="alert">{{.}}</p>{{end}}
{{if .Company}}<a class="button" href="/oidc/login">Log in with your company account</a>{{end}}
{{if .Local}}<form method="post" action="/login">
<label>User name <input name="name" autocomplete="username" autocapitalize="none" required></label>
<label>Password <input name="password" type="password" autocomplete="current-password" required></label>
<button>Log in</button>
</form>{{end}}{{end}}

{{define "list"}}{{template "head"}}
<h1>Hello, {{.User}}</h1>
{{if .Admin}}<p><a href="/admin">Admin</a></p>{{end}}
<ul>{{range .Instances}}
<li><div>{{.Name}}<small>{{.State}}</small></div>
<form method="post" action="/open/{{.ID}}"><button>Open</button></form></li>{{else}}
<li>You have no instances yet. Ask your administrator.</li>{{end}}
</ul>
<form method="post" action="/logout"><button class="quiet">Log out</button></form>{{end}}

{{define "starting"}}{{template "head"}}
{{if .}}<meta http-equiv="refresh" content="2;url={{.}}">{{else}}<meta http-equiv="refresh" content="2">{{end}}
<h1>Starting the instance…</h1>
<p role="status">This usually takes 20 seconds, and longer after an update. This page goes on by itself.</p>{{end}}

{{define "enter"}}{{template "head"}}
<h1>Opening the instance…</h1>
<form method="post" action="{{.Action}}"><input type="hidden" name="t" value="{{.Ticket}}"><button>Continue</button></form>
<script nonce="{{.Nonce}}">document.forms[0].submit()</script>{{end}}

{{define "error"}}{{template "head"}}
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
		if states[i.ID] == unknownState {
			rows[n].State = "state unknown"
		}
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
