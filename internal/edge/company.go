package edge

// Company login with OpenID Connect, and the check that the people it let in still may be here.

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"

	"github.com/faetschi/agentruntime/internal/store"
)

const (
	loginCookie   = cookiePrefix + "-login" // binds a started login to the browser
	loginLifetime = 10 * time.Minute
	maxLogins     = 10000
	googleIssuer  = "https://accounts.google.com"
)

type companySettings struct {
	issuer, clientID, clientSecret string // issuer "" means no company login
	personal                       bool   // a first login makes a personal instance
}

type company struct {
	client *http.Client
	seal   cipher.AEAD

	mu       sync.Mutex // guards the discovery result
	oauth    *oauth2.Config
	verifier *oidc.IDTokenVerifier
	failed   time.Time
	err      error

	pmu     sync.Mutex
	pending map[string]pendingLogin // by state
}

type pendingLogin struct {
	browser         [sha256.Size]byte
	nonce, verifier string
	expires         time.Time
}

func newCompany(key []byte) *company {
	block, err := aes.NewCipher(key)
	if err != nil {
		panic(err) // the key has 32 bytes
	}
	seal, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		panic(err)
	}
	return &company{client: &http.Client{Timeout: 10 * time.Second}, seal: seal, pending: map[string]pendingLogin{}}
}

// discover asks the provider for its endpoints once it is needed, so edge starts while the provider is down.
func (e *edge) discover() (*oauth2.Config, *oidc.IDTokenVerifier, error) {
	c := e.sso
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.oauth != nil {
		return c.oauth, c.verifier, nil
	}
	// Those queued behind a failed attempt must not each wait for another.
	if time.Since(c.failed) < 2*time.Second {
		return nil, nil, c.err
	}
	// Not a request's context: the provider keeps it for fetching keys.
	provider, err := oidc.NewProvider(oidc.ClientContext(context.Background(), c.client), e.company.issuer)
	var meta struct {
		Scopes []string `json:"scopes_supported"`
		Auth   []string `json:"token_endpoint_auth_methods_supported"`
	}
	if err == nil {
		err = provider.Claims(&meta)
	}
	if err != nil {
		c.failed, c.err = time.Now(), err
		return nil, nil, err
	}
	endpoint := provider.Endpoint()
	// Set, not guessed: guessing sends a single-use code or refresh token twice.
	endpoint.AuthStyle = oauth2.AuthStyleInHeader
	if !slices.Contains(meta.Auth, "client_secret_basic") && slices.Contains(meta.Auth, "client_secret_post") {
		endpoint.AuthStyle = oauth2.AuthStyleInParams
	}
	scopes := []string{oidc.ScopeOpenID, "profile", "email"}
	if slices.Contains(meta.Scopes, oidc.ScopeOfflineAccess) {
		scopes = append(scopes, oidc.ScopeOfflineAccess)
	}
	c.oauth = &oauth2.Config{
		ClientID: e.company.clientID, ClientSecret: e.company.clientSecret, Endpoint: endpoint, Scopes: scopes,
		RedirectURL: "https://" + e.host + "/oidc/callback",
	}
	c.verifier = provider.Verifier(&oidc.Config{ClientID: e.company.clientID})
	return c.oauth, c.verifier, nil
}

const unreachable = "The company login service can't be reached right now. Try again in a moment."

func (e *edge) startCompanyLogin(w http.ResponseWriter, r *http.Request) {
	oauth, _, err := e.discover()
	if err != nil {
		slog.Error("company login: discovery", "error", err)
		e.loginPage(w, http.StatusServiceUnavailable, unreachable)
		return
	}
	// One value per browser, so logins started in two tabs both work.
	var browser string
	if c, err := r.Cookie(loginCookie); err == nil && len(c.Value) == 26 {
		browser = c.Value
	} else {
		browser = rand.Text()
	}
	state := rand.Text()
	login := pendingLogin{sha256.Sum256([]byte(browser)), rand.Text(), oauth2.GenerateVerifier(), time.Now().Add(loginLifetime)}
	e.sso.add(state, login)
	setCookie(w, loginCookie, browser, int(loginLifetime.Seconds()))
	options := []oauth2.AuthCodeOption{oidc.Nonce(login.nonce), oauth2.S256ChallengeOption(login.verifier)}
	if e.company.issuer == googleIssuer {
		// Google's way to a refresh token: it has no offline_access, and gives one only with consent.
		options = append(options, oauth2.AccessTypeOffline, oauth2.SetAuthURLParam("prompt", "consent"))
	}
	http.Redirect(w, r, oauth.AuthCodeURL(state, options...), http.StatusSeeOther)
}

func (c *company) add(state string, login pendingLogin) {
	c.pmu.Lock()
	defer c.pmu.Unlock()
	if len(c.pending) >= maxLogins {
		now := time.Now()
		for s, p := range c.pending {
			if now.After(p.expires) {
				delete(c.pending, s)
			}
		}
	}
	// shortcut: a flood of started logins pushes out real ones; limit per address if that ever happens.
	for s := range c.pending {
		if len(c.pending) < maxLogins {
			break
		}
		delete(c.pending, s)
	}
	c.pending[state] = login
}

// take uses up the login with this state, if the browser is the one that started it.
func (c *company) take(state, browser string) (pendingLogin, string) {
	c.pmu.Lock()
	defer c.pmu.Unlock()
	p, ok := c.pending[state]
	switch {
	case browser == "":
		return p, "no login cookie"
	case !ok:
		return p, "unknown or used state"
	case p.browser != sha256.Sum256([]byte(browser)):
		return p, "state of another browser"
	}
	delete(c.pending, state)
	if time.Now().After(p.expires) {
		return p, "login took too long"
	}
	return p, ""
}

var errorCode = regexp.MustCompile(`^[a-z_]{1,40}$`)

// quiet describes an error from the token endpoint without its body, which may quote what was sent.
func quiet(err error) string {
	var refused *oauth2.RetrieveError
	if errors.As(err, &refused) {
		return fmt.Sprintf("the token endpoint answered %d %q", refused.Response.StatusCode, refused.ErrorCode)
	}
	var transport *url.Error
	if errors.As(err, &transport) {
		return transport.Err.Error()
	}
	return "unexpected answer from the token endpoint"
}

// refuse answers a failed company login and records why. reason must not contain anything secret.
func (e *edge) refuse(w http.ResponseWriter, status int, actor, reason, message string) {
	slog.Warn("company login failed", "reason", reason)
	if err := e.store.Audit(actor, "company login failed", reason); err != nil {
		fail(w, err)
		return
	}
	e.loginPage(w, status, message)
}

func (e *edge) companyCallback(w http.ResponseWriter, r *http.Request) {
	const again = "Company login failed. Try again."
	refuse := func(reason string) { e.refuse(w, http.StatusUnauthorized, "?", reason, again) }
	q := r.URL.Query()
	var browser string
	if c, err := r.Cookie(loginCookie); err == nil {
		browser = c.Value
	}
	login, problem := e.sso.take(q.Get("state"), browser)
	if problem != "" {
		// Not in the audit log, which nobody can shorten: anyone could fill the disk with these.
		slog.Warn("company login failed", "reason", problem)
		e.loginPage(w, http.StatusUnauthorized, again)
		return
	}
	if iss := q.Get("iss"); iss != "" && iss != e.company.issuer {
		refuse("answer from another provider")
		return
	}
	if code := q.Get("error"); code != "" {
		if !errorCode.MatchString(code) {
			code = "unreadable"
		}
		refuse("the provider answered " + code)
		return
	}
	oauth, verifier, err := e.discover()
	if err != nil {
		e.refuse(w, http.StatusServiceUnavailable, "?", "provider unreachable", unreachable)
		return
	}
	ctx, cancel := context.WithTimeout(oidc.ClientContext(r.Context(), e.sso.client), 15*time.Second)
	defer cancel()
	token, err := oauth.Exchange(ctx, q.Get("code"), oauth2.VerifierOption(login.verifier))
	if err != nil {
		refuse("code exchange: " + quiet(err))
		return
	}
	raw, _ := token.Extra("id_token").(string)
	id, err := verifier.Verify(ctx, raw)
	if err != nil {
		slog.Warn("company login: ID token", "error", err)
		refuse("invalid ID token")
		return
	}
	if id.Nonce != login.nonce {
		refuse("wrong nonce")
		return
	}
	var claims struct {
		Username string `json:"preferred_username"`
		Email    string `json:"email"`
		Name     string `json:"name"`
	}
	if err := id.Claims(&claims); err != nil || id.Subject == "" {
		refuse("unreadable ID token")
		return
	}
	user, _, err := e.store.CompanyLogin(store.Identity{
		Issuer: e.company.issuer, Subject: id.Subject,
		Names: []string{claims.Username, claims.Email, claims.Name}, Display: claims.Name,
	}, e.company.personal)
	if err != nil {
		fail(w, err)
		return
	}
	if user.Disabled {
		e.refuse(w, http.StatusForbidden, user.Name, "user disabled", "Your account is disabled. Ask your administrator.")
		return
	}
	session, err := e.startSession(w, r, user)
	if token.RefreshToken == "" {
		slog.Warn("the provider gave no refresh token: this session is not checked again and lasts up to 12 hours", "user", user.Name)
	}
	if err == nil && token.RefreshToken != "" {
		err = e.store.SetRefresh(session, e.sso.sealToken(token.RefreshToken, user.ID))
	}
	if err == nil {
		err = e.store.Audit(user.Name, "company login", "")
	}
	if err != nil {
		fail(w, err)
		return
	}
	setPortalCookie(w, session, int(store.SessionLifetime.Seconds()))
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// The user ID is bound in, so a token moved to another user's row does not open.
func (c *company) sealToken(token, user string) []byte {
	return c.seal.Seal(nil, nil, []byte(token), []byte(user))
}

func (c *company) openToken(sealed []byte, user string) (string, error) {
	b, err := c.seal.Open(nil, nil, sealed, []byte(user))
	return string(b), err
}

// checkCompany asks the provider about the sessions that are due. A refusal ends the person's sessions;
// anything else, such as a provider that is down, leaves them to run out.
func (e *edge) checkCompany(ctx context.Context) {
	// First, as asking for the due sessions marks them checked.
	oauth, _, err := e.discover()
	if err != nil {
		slog.Warn("the company login service can't be reached, its sessions stay until they run out", "error", err)
		return
	}
	due, err := e.store.DueRefreshes(e.recheckEvery)
	if err != nil {
		slog.Error("company sessions", "error", err)
		return
	}
	var wg sync.WaitGroup
	slots := make(chan struct{}, 8)
	for _, session := range due {
		slots <- struct{}{}
		if ctx.Err() != nil {
			break
		}
		wg.Go(func() {
			defer func() { <-slots }()
			e.refresh(oauth, session)
		})
	}
	wg.Wait()
}

func (e *edge) refresh(oauth *oauth2.Config, s store.Refresh) {
	old, err := e.sso.openToken(s.Token, s.User)
	if err != nil {
		slog.Error("can't decrypt a refresh token, was AGENTRUNTIME_SECRET changed?", "user", s.Name)
		return
	}
	// Not edge's context: once sent, a rotated token must be received and saved, also while shutting down.
	ctx, cancel := context.WithTimeout(oidc.ClientContext(context.Background(), e.sso.client), 10*time.Second)
	defer cancel()
	token, err := oauth.TokenSource(ctx, &oauth2.Token{RefreshToken: old}).Token()
	var refused *oauth2.RetrieveError
	switch {
	case errors.As(err, &refused) && refused.ErrorCode == "invalid_grant":
		slog.Info("the provider ended a person's sessions", "user", s.Name)
		err = e.store.EndSessionsByProvider(s.User, s.Name)
	case err != nil:
		slog.Warn("can't check a company session, it stays until it runs out", "user", s.Name, "error", quiet(err))
		return
	case token.RefreshToken != "" && token.RefreshToken != old:
		err = e.store.SaveRefresh(s.Session, e.sso.sealToken(token.RefreshToken, s.User))
	}
	if err != nil {
		slog.Error("company sessions", "user", s.Name, "error", err)
	}
}
