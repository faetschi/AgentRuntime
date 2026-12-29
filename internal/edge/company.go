package edge

// Company login with OpenID Connect, and the check that the people it let in still may be here.

import (
	"cmp"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"

	"github.com/faetschi/agentruntime/internal/store"
)

const (
	loginCookie      = cookiePrefix + "-login-" // then the state: a started login, held by the browser alone
	loginLifetime    = 10 * time.Minute
	loginsPerBrowser = 5
	googleIssuer     = "https://accounts.google.com"
)

type companySettings struct {
	issuer, clientID, clientSecret string // issuer "" means no company login
	personal                       bool   // a first login makes a personal instance
}

type company struct {
	client *http.Client
	seal   cipher.AEAD // refresh tokens in the database
	logins cipher.AEAD // login cookies; its key lasts as long as the process

	mu       sync.Mutex // guards the discovery result
	oauth    *oauth2.Config
	verifier *oidc.IDTokenVerifier
	failed   time.Time
	err      error
}

// pendingLogin is what edge needs when the provider's answer comes. It is in the browser's cookie, sealed.
type pendingLogin struct {
	Nonce, Verifier string
	Expires         int64 // Unix nanoseconds
}

func newAEAD(key []byte) cipher.AEAD {
	block, err := aes.NewCipher(key)
	if err != nil {
		panic(err) // the key has 32 bytes
	}
	seal, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		panic(err)
	}
	return seal
}

func newCompany(key []byte) *company {
	own := make([]byte, 32)
	rand.Read(own)
	return &company{client: &http.Client{Timeout: 10 * time.Second}, seal: newAEAD(key), logins: newAEAD(own)}
}

// The state is bound in, so a cookie does not serve for another login.
func (c *company) sealLogin(state string, l pendingLogin) string {
	b, err := json.Marshal(l)
	if err != nil {
		panic(err) // strings and a number
	}
	return base64.RawURLEncoding.EncodeToString(c.logins.Seal(nil, nil, b, []byte(state)))
}

func (c *company) openLogin(state, value string) (l pendingLogin, ok bool) {
	sealed, err := base64.RawURLEncoding.DecodeString(value)
	if err != nil {
		return l, false
	}
	b, err := c.logins.Open(nil, nil, sealed, []byte(state))
	if err != nil || json.Unmarshal(b, &l) != nil {
		return l, false
	}
	return l, time.Now().UnixNano() < l.Expires
}

// dropLogins makes room for one more: a browser keeps its newest started logins, one per tab.
func (c *company) dropLogins(w http.ResponseWriter, r *http.Request) {
	type started struct {
		name    string
		expires int64
	}
	var live []started
	for _, k := range r.Cookies() {
		state, ok := strings.CutPrefix(k.Name, loginCookie)
		if !ok {
			continue
		}
		if l, ok := c.openLogin(state, k.Value); ok {
			live = append(live, started{k.Name, l.Expires})
		} else {
			setCookie(w, k.Name, "", -1)
		}
	}
	// A browser sends the older first, which settles two started within one tick of the clock.
	slices.Reverse(live)
	slices.SortStableFunc(live, func(a, b started) int { return cmp.Compare(b.expires, a.expires) })
	for _, old := range live[min(len(live), loginsPerBrowser-1):] {
		setCookie(w, old.name, "", -1)
	}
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
	// Nothing is kept here, so whoever starts logins without end fills no memory and displaces nobody.
	e.sso.dropLogins(w, r)
	state := rand.Text()
	login := pendingLogin{rand.Text(), oauth2.GenerateVerifier(), time.Now().Add(loginLifetime).UnixNano()}
	setCookie(w, loginCookie+state, e.sso.sealLogin(state, login), int(loginLifetime.Seconds()))
	options := []oauth2.AuthCodeOption{oidc.Nonce(login.Nonce), oauth2.S256ChallengeOption(login.Verifier)}
	if e.company.issuer == googleIssuer {
		// Google's way to a refresh token: it has no offline_access, and gives one only with consent.
		options = append(options, oauth2.AccessTypeOffline, oauth2.SetAuthURLParam("prompt", "consent"))
	}
	http.Redirect(w, r, oauth.AuthCodeURL(state, options...), http.StatusSeeOther)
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

// refuse answers a failed company login of someone not yet known. Only the service log hears of it: the audit
// log can't be shortened, and anyone could fill the disk with these. reason must not contain anything secret.
func (e *edge) refuse(w http.ResponseWriter, status int, reason, message string) {
	slog.Warn("company login failed", "reason", reason)
	e.loginPage(w, status, message)
}

// companyCallback takes the provider's answer. It is used once without memory here: the answer deletes the login's
// cookie, and the provider redeems a code once, bound to the cookie's PKCE verifier and nonce.
func (e *edge) companyCallback(w http.ResponseWriter, r *http.Request) {
	const again = "Company login failed. Try again."
	refuse := func(reason string) { e.refuse(w, http.StatusUnauthorized, reason, again) }
	q := r.URL.Query()
	state := q.Get("state")
	var login pendingLogin
	var ok bool
	// The cookie makes it this browser's login: another's answer, sent as a link, finds none.
	c, err := r.Cookie(loginCookie + state)
	if err == nil {
		login, ok = e.sso.openLogin(state, c.Value)
		setCookie(w, loginCookie+state, "", -1)
	}
	if !ok {
		refuse("no started login of this browser for this state, or it took too long")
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
		e.refuse(w, http.StatusServiceUnavailable, "provider unreachable", unreachable)
		return
	}
	ctx, cancel := context.WithTimeout(oidc.ClientContext(r.Context(), e.sso.client), 15*time.Second)
	defer cancel()
	token, err := oauth.Exchange(ctx, q.Get("code"), oauth2.VerifierOption(login.Verifier))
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
	if id.Nonce != login.Nonce {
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
		if err := e.store.Audit(user.Name, "company login failed", "user disabled"); err != nil {
			fail(w, err)
			return
		}
		e.refuse(w, http.StatusForbidden, "user disabled", "Your account is disabled. Ask your administrator.")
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
	if err := e.store.Checked(s.Session); err != nil {
		slog.Error("company sessions", "user", s.Name, "error", err)
		return
	}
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
