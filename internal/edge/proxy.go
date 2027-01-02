package edge

import (
	"cmp"
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/faetschi/agentruntime/internal/managerapi"
	"github.com/faetschi/agentruntime/internal/note"
)

const (
	internalHost   = "pi.agentruntime.internal"
	bridgePath     = "/_pi-roam/sign-in/agentruntime/"
	enterPath      = "/_agentruntime/enter"
	stylePath      = "/_agentruntime/style.css"
	scriptPath     = "/_agentruntime/admin.js" // on the portal's host only
	cookiePrefix   = "__Host-agentruntime"
	portalCookie   = cookiePrefix
	instanceCookie = cookiePrefix + "-instance"

	// Pi Roam's live connection, which an open page makes again whenever it ends, and where the page asks at the same time
	// for the version of its code. If that is another one, it loads itself again.
	livePath    = "/chord"
	versionPath = "/_chord/web/base"
)

var slashes = regexp.MustCompile(`//+`)

// ownerLink reports whether p is, in any spelling, Pi Roam's owner sign-in or something below it.
func ownerLink(p string) bool {
	p = slashes.ReplaceAllString(strings.ToLower(strings.ReplaceAll("/"+p, `\`, "/")), "/")
	// Both ways, because the backend may or may not resolve dot segments.
	for _, form := range []string{p, path.Clean(p)} {
		for _, blocked := range []string{"/_pi-roam/sign-in/owner", "/_p4/sign-in/owner"} {
			if form == blocked || strings.HasPrefix(form, blocked+"/") {
				return true
			}
		}
	}
	return false
}

// pageVisit reports whether a person is navigating, as opposed to a script or a reconnecting socket.
func pageVisit(r *http.Request) bool {
	if r.Method != http.MethodGet || r.Header.Get("Upgrade") != "" {
		return false
	}
	html := strings.Contains(r.Header.Get("Accept"), "text/html")
	switch r.Header.Get("Sec-Fetch-Mode") {
	case "navigate":
		return true
	case "same-origin": // a visit that Pi Roam's service worker passes on in Firefox
		return html && r.Header.Get("Upgrade-Insecure-Requests") == "1"
	case "":
		return html
	}
	return false
}

// reconnects reports whether an open page wants its live connection back. Browsers always send the Origin, which
// serveInstance has checked.
func reconnects(r *http.Request) bool {
	return r.Method == http.MethodGet && r.URL.Path == livePath && strings.EqualFold(r.Header.Get("Upgrade"), "websocket") && r.Header.Get("Origin") != ""
}

func (e *edge) serveInstance(w http.ResponseWriter, r *http.Request, id string) {
	if r.Method == http.MethodConnect || ownerLink(r.URL.Path) {
		http.NotFound(w, r)
		return
	}
	// Posted by the portal's page only: a ticket in a link someone sent would sign the reader in as the sender.
	if r.URL.Path == enterPath && r.Method == http.MethodPost && r.Header.Get("Origin") == "https://"+e.host {
		e.enter(w, r, id)
		return
	}
	// For the starting page, which is shown before the instance can serve anything.
	if r.URL.Path == stylePath && r.Method == http.MethodGet {
		serve("text/css", style)(w, r)
		return
	}
	origin := "https://" + id + "." + e.host
	if o := r.Header.Values("Origin"); len(o) > 1 || len(o) == 1 && o[0] != origin {
		http.Error(w, "foreign origin", http.StatusForbidden)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/_agentruntime/") {
		http.NotFound(w, r)
		return
	}

	var token string
	if c, err := r.Cookie(instanceCookie); err == nil {
		token = c.Value
	}
	ok, err := e.store.InstanceSession(token, id)
	if err != nil {
		slog.Error("checking session", "instance", id, "error", err)
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return
	}
	if !ok {
		if pageVisit(r) {
			http.Redirect(w, r, "https://"+e.host+"/", http.StatusSeeOther)
		} else {
			http.Error(w, "not signed in", http.StatusUnauthorized)
		}
		return
	}

	// Registered before admit: from here the instance is in use, and a revocation cancels the request.
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	i, c := e.instance(id), &conn{token: token, cancel: cancel}
	e.mu.Lock()
	i.conns[c] = struct{}{}
	e.mu.Unlock()
	defer func() {
		e.mu.Lock()
		delete(i.conns, c)
		e.mu.Unlock()
		e.touch(i)
	}()

	if pageVisit(r) {
		s := e.startInstance(id, byVisit)
		done := e.await(ctx, r, s)
		if !done || s.err != nil {
			h := w.Header()
			h.Set("Content-Security-Policy", e.csp("'none'"))
			h.Set("Cache-Control", "no-store")
			if !done {
				e.starting(w, r, id, "")
				return
			}
			render(w, http.StatusServiceUnavailable, "refused", map[string]string{"Why": unavailableMessage(s.err), "Portal": "https://" + e.host + "/"})
			return
		}
	}
	err = e.admit(ctx, id, byNobody)
	if errors.Is(err, errStopped) && reconnects(r) {
		if s := e.startInstance(id, byReconnect); s != nil && e.await(ctx, r, s) {
			err = e.admit(ctx, id, byNobody)
		}
	}
	if errors.Is(err, errStopped) && r.URL.Path == versionPath && e.reloads(id) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		io.WriteString(w, `"stopped"`)
		return
	}
	if err != nil {
		e.unavailable(w, id, err)
		return
	}
	// Starting can take long; look again before letting them in.
	if ok, err := e.store.InstanceSession(token, id); err != nil || !ok {
		http.Error(w, "not signed in", http.StatusUnauthorized)
		return
	}
	e.proxy(id, origin).ServeHTTP(w, r.WithContext(ctx))
}

func (e *edge) unavailable(w http.ResponseWriter, id string, err error) {
	if errors.Is(err, errStopped) {
		http.Error(w, "The instance is stopped. Open it again from AgentRuntime.", http.StatusServiceUnavailable)
		return
	}
	slog.Error("instance not available", "instance", id, "error", err)
	http.Error(w, unavailableMessage(err), http.StatusServiceUnavailable)
}

func unavailableMessage(err error) string {
	return cmp.Or(refusal(err), "The instance is not available right now. Try again in a moment. If this goes on, ask your administrator to stop the instance.")
}

// refusal says why an instance is not started, or "" if that failed and may work in a moment.
func refusal(err error) string {
	if errors.Is(err, errOnPurpose) {
		return "This instance was stopped."
	}
	var over overLimit
	if errors.As(err, &over) {
		return "This instance holds " + over.holds() + " and the server's disk is almost full, so it can't start. " +
			"Ask your administrator to make space on the server. Then open it and delete files you don't need."
	}
	var refused *managerapi.Error
	if errors.As(err, &refused) {
		switch refused.Code {
		case managerapi.CodeCapacity:
			return "Too many instances are running right now. Try again later."
		case managerapi.CodeDisk:
			return "The server's disk is almost full, so the instance can't start. Tell your administrator."
		case managerapi.CodeNetwork:
			return "The server has no free network for this instance. Tell your administrator."
		case managerapi.CodeRestore:
			return "This instance was being restored from a backup, and that could not be finished. Tell your administrator."
		}
	}
	return ""
}

func (e *edge) enter(w http.ResponseWriter, r *http.Request, id string) {
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	w.Header().Set("Cache-Control", "no-store")
	token, member, ok, err := e.store.Redeem(r.PostFormValue("t"), id)
	if err != nil {
		slog.Error("redeeming ticket", "instance", id, "error", err)
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return
	}
	if !ok {
		http.Redirect(w, r, "https://"+e.host+"/", http.StatusSeeOther)
		return
	}
	if err := e.admit(r.Context(), id, byPortal); err != nil {
		e.unavailable(w, id, err)
		return
	}
	if err := e.store.Audit(member.Name, "enter", id); err != nil {
		slog.Error("audit", "error", err)
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: instanceCookie, Value: token, Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode})
	_, _, projects, err := e.store.Allowed(id)
	if err != nil {
		slog.Error("reading members", "instance", id, "error", err)
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return
	}
	role := "member"
	if member.Admin {
		role = "admin"
	}
	http.Redirect(w, r, bridgePath+"#"+note.Login(e.secret.Bridge(id), id, member.ID, member.Display, role, projects[member.ID]), http.StatusSeeOther)
}

// The dial timeout: an instance that is gone must not hang a request. No proxy from the environment.
var transport = &http.Transport{
	DialContext:        (&net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
	DisableCompression: true, IdleConnTimeout: 90 * time.Second, MaxIdleConnsPerHost: 16,
	// Pi Roam sends less than 1 KB. In memory, tiny headers take 50 times their size.
	MaxResponseHeaderBytes: 16 << 10,
}

func (e *edge) proxy(id, origin string) *httputil.ReverseProxy {
	return &httputil.ReverseProxy{
		Transport:     transport,
		FlushInterval: -1,
		Rewrite: func(p *httputil.ProxyRequest) {
			target, err := url.Parse(e.backend(id))
			if err != nil {
				panic(err) // built from a valid instance ID
			}
			p.SetURL(target)
			p.Out.Host = internalHost
			h := p.Out.Header
			for name := range h {
				if strings.HasPrefix(name, "X-Forwarded-") || name == "Forwarded" || name == "X-Real-Ip" {
					delete(h, name)
				}
			}
			if h.Get("Origin") != "" {
				h.Set("Origin", "https://"+internalHost)
			}
			stripCookies(h)
		},
		ModifyResponse: func(res *http.Response) error {
			if loc, err := url.Parse(res.Header.Get("Location")); err == nil && strings.EqualFold(loc.Hostname(), internalHost) {
				public, err := url.Parse(origin)
				if err != nil {
					return err
				}
				loc.Scheme, loc.Host = public.Scheme, public.Host
				res.Header.Set("Location", loc.String())
			}
			// Pi Roam names its own address in the page's policy, for https and wss.
			for i, csp := range res.Header["Content-Security-Policy"] {
				res.Header["Content-Security-Policy"][i] = strings.ReplaceAll(csp, "://"+internalHost, strings.TrimPrefix(origin, "https"))
			}
			// An instance may not log people out of the portal, or set cookies under our names or for other hosts.
			res.Header.Del("Clear-Site-Data")
			cookies := res.Header.Values("Set-Cookie")
			res.Header.Del("Set-Cookie")
			for _, c := range cookies {
				if parsed, err := http.ParseSetCookie(c); err == nil && parsed.Domain == "" && !strings.HasPrefix(parsed.Name, cookiePrefix) {
					res.Header.Add("Set-Cookie", c)
				}
			}
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			if r.Context().Err() == nil {
				// The error can quote the URL with its query, so only its kind is logged.
				var op *url.Error
				if errors.As(err, &op) {
					err = op.Err
				}
				slog.Warn("proxy", "instance", id, "error", err)
				e.forget(id)
			}
			http.Error(w, "The instance did not answer.", http.StatusBadGateway)
		},
	}
}

func stripCookies(h http.Header) {
	var keep []string
	for _, line := range h.Values("Cookie") {
		for _, pair := range strings.Split(line, ";") {
			if pair = strings.TrimSpace(pair); pair != "" && !strings.HasPrefix(pair, cookiePrefix) {
				keep = append(keep, pair)
			}
		}
	}
	h.Del("Cookie")
	if len(keep) > 0 {
		h.Set("Cookie", strings.Join(keep, "; "))
	}
}
