package server

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/go-webauthn/webauthn/webauthn"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Confirming a risky step (ADR 0130): that it is the account's owner who asks, and not whoever found a
// browser open or a phone unlocked. A passkey does it, or the password and the second step.
//
// Four things take the password only, because they change the ways into the account: the password itself
// (changePassword, which checks it itself), the email address (changeEmail), adding a passkey
// (passkeyAddOptions) and turning two-step sign-in off (disableTwoStep): an open session may turn it on again
// with an app of its own, and would shut the owner out. The last three use passwordProof and confirmPassword;
// everything else identityProof and confirmIdentity.

// passwordProof is the password, and the code of an account with a second step.
type passwordProof struct {
	Password string `json:"password"`
	Code     string `json:"code,omitempty" description:"Authenticator or recovery code, required while two-step sign-in is enabled."`
}

// identityProof is what a request that has to be confirmed carries.
type identityProof struct {
	Password string          `json:"password,omitempty" description:"The account's password. Not needed with a passkey, nor from a paired app that confirmed within ten minutes (POST /me/confirm)."`
	Code     string          `json:"code,omitempty" description:"Authenticator or recovery code, required with the password while two-step sign-in is enabled."`
	Passkey  json.RawMessage `json:"passkey,omitempty" description:"In place of the password and the code, from a dashboard session: the browser's answer to POST /me/passkey/options, as PublicKeyCredential.toJSON gives it. It confirms this one request."`
}

func (p identityProof) hasPasskey() bool { return len(p.Passkey) > 0 && string(p.Passkey) != "null" }

// confirmIdentity checks what a request carries to confirm it, and writes the refusal. A paired app may
// carry nothing while its own confirmation is open (ADR 0079).
func (s *Server) confirmIdentity(w http.ResponseWriter, r *http.Request, proof identityProof) bool {
	p := principal(r.Context())
	if proof.hasPasskey() {
		return s.confirmWithPasskey(w, r, proof.Passkey)
	}
	u, err := s.store.UserByID(r.Context(), p.UserID)
	if err != nil {
		s.fail(w, err)
		return false
	}
	if p.device() && proof.Password == "" && proof.Code == "" {
		if p.confirmed(time.Now()) {
			return true
		}
		if u.hash != "" { // without one it can confirm nothing, and is told so below
			writeJSON(w, http.StatusForbidden, askToConfirm)
			return false
		}
	}
	return s.confirmPassword(w, r, u, passwordProof{Password: proof.Password, Code: proof.Code})
}

// askToConfirm tells a paired app to confirm (POST /me/confirm), then to send its request again.
var askToConfirm = apiError{Error: "confirm that it is you to do this", Code: codeConfirmIdentity}

// confirmPassword checks the password and, when two-step sign-in is on, a current code or a recovery
// code, and writes the refusal.
func (s *Server) confirmPassword(w http.ResponseWriter, r *http.Request, u *User, proof passwordProof) bool {
	account := strings.ToLower(u.Email)
	if s.accountLimiter.full(account) {
		writeError(w, http.StatusTooManyRequests, tooManyConfirms)
		return false
	}
	if u.hash == "" {
		why := "This account signs in through an identity provider and has no password to confirm this with. An administrator who has one can do it"
		if strings.HasSuffix(r.URL.Path, "/me/confirm") { // the dashboard asks for none for what a paired app confirms
			why = "This account signs in through an identity provider and has no password to confirm this with: open the dashboard for it"
		}
		writeError(w, http.StatusConflict, why)
		return false
	}
	if !checkPassword(u.hash, proof.Password) {
		s.accountLimiter.allow(account)
		writeError(w, http.StatusUnprocessableEntity, "the password is not right")
		return false
	}
	if u.TwoStep {
		if _, ok := s.checkSecondStep(r.Context(), u.ID, proof.Code); !ok {
			s.accountLimiter.allow(account)
			writeError(w, http.StatusUnprocessableEntity, "the code is not right: use the current code from your authenticator app, or a recovery code")
			return false
		}
	}
	return true
}

const tooManyConfirms = "too many failed attempts for this account; try again in 15 minutes"

// ---- with a passkey --------------------------------------------------------------------------------------

// confirmWithPasskey checks the answer to a challenge this very session was given. It is spent with it, so
// it confirms the one request it came with.
func (s *Server) confirmWithPasskey(w http.ResponseWriter, r *http.Request, answer json.RawMessage) bool {
	p := principal(r.Context())
	if p.Kind != "session" {
		writeError(w, http.StatusUnprocessableEntity, "a passkey answers a browser only: a paired app confirms with POST /me/confirm/browser")
		return false
	}
	_, _, ok := s.checkPasskey(w, r, answer, s.confirming(p.UserID, currentSessionHash(r)))
	return ok
}

// confirming is the use of a passkey that confirms: a refusal is said as that of a wrong password, never as
// that of a session that ended.
func (s *Server) confirming(account uuid.UUID, browser []byte) passkeyUse {
	return passkeyUse{waits: &s.passkeyConfirms, browser: browser, account: account, opens: func(context.Context, pgx.Tx, Passkey) error { return nil },
		refused: http.StatusUnprocessableEntity, closed: http.StatusUnprocessableEntity,
		late: "this took too long: try again", instead: "use your password instead", many: tooManyConfirms,
		provider: "this installation signs in through its identity provider, and takes no passkeys: use your password instead"}
}

// passkeysAt is the first of these addresses at which the account has passkeys that confirm, with them.
// The zero site: there is none.
func (s *Server) passkeysAt(ctx context.Context, uid uuid.UUID, sites []passkeySite) (*User, passkeySite, []webauthn.Credential, error) {
	u, err := s.store.UserByID(ctx, uid)
	if err != nil || u.Disabled || !s.mayUsePassword(ctx, u) {
		return u, passkeySite{}, nil, err
	}
	keys, err := s.store.passkeys(ctx, uid)
	if err != nil {
		return u, passkeySite{}, nil, err
	}
	for _, site := range sites {
		var here []webauthn.Credential
		for _, k := range keys {
			if site.Host != "" && k.Host == site.Host {
				here = append(here, k.credential)
			}
		}
		if len(here) > 0 {
			return u, site, here, nil
		}
	}
	return u, passkeySite{}, nil, nil
}

// confirmSites are the addresses where the caller could be asked for a passkey: a browser where it is, a
// paired app at every address the dashboard has now that the device can open. Those under localhost are
// opened only by an app that reaches Servera there itself.
func (s *Server) confirmSites(r *http.Request) []passkeySite {
	p := principal(r.Context())
	if p.Kind == "session" {
		return []passkeySite{s.passkeySiteHere(r)}
	}
	if !p.device() {
		return nil
	}
	name, port, err := net.SplitHostPort(r.Host)
	if err != nil {
		name, port = strings.Trim(r.Host, "[]"), ""
	}
	name = strings.ToLower(name)
	ip := net.ParseIP(name)
	near := underLocalhost(name) || ip != nil && ip.IsLoopback()
	hosts := s.passkeyHosts()
	if slices.Contains(hosts, name) { // where the app is comes first
		hosts = append([]string{name}, hosts...)
	}
	var out []passkeySite
	for _, host := range hosts {
		at := host
		if underLocalhost(host) {
			if !near {
				continue
			}
			if port != "" {
				at = net.JoinHostPort(host, port)
			}
		}
		if site := s.passkeySiteAt(at); site.Host == host && !slices.Contains(out, site) {
			out = append(out, site)
		}
	}
	return out
}

// shownTo is the account as its own requests see it, with whether a passkey confirms for this caller.
func (s *Server) shownTo(r *http.Request, u *User) (*User, error) {
	_, site, _, err := s.passkeysAt(r.Context(), u.ID, s.confirmSites(r))
	if err != nil {
		return nil, err
	}
	u.ConfirmsWithPasskey = site.Host != ""
	return u, nil
}

const noPasskeyToConfirm = "this account has no passkey for this address: use your password"

// askForPasskey writes the options for one of the account's passkeys at this address, and keeps the
// challenge for what it is bound to.
func (s *Server) askForPasskey(w http.ResponseWriter, r *http.Request, account uuid.UUID, browser []byte, answer func(passkeyOptions) any) {
	u, site, keys, err := s.passkeysAt(r.Context(), account, []passkeySite{s.passkeySiteHere(r)})
	if err != nil {
		s.fail(w, err)
		return
	}
	if len(keys) == 0 {
		writeError(w, http.StatusConflict, noPasskeyToConfirm)
		return
	}
	party, err := site.party()
	if err != nil {
		s.fail(w, err)
		return
	}
	options, session, err := party.BeginLogin(passkeyUser{u, keys})
	if err != nil {
		s.fail(w, err)
		return
	}
	// Whose passkey it has to be is looked up when the answer comes: the library would refuse every one if
	// another of them was removed meanwhile.
	session.AllowedCredentialIDs = nil
	s.passkeyConfirms.begin(passkeyCeremony{session: *session, site: site, browser: browser})
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, answer(passkeyOptions{PublicKey: options.Response}))
}

func (s *Server) passkeyConfirmOptions(w http.ResponseWriter, r *http.Request) {
	p := principal(r.Context())
	if p.Kind != "session" {
		writeError(w, http.StatusForbidden, "a passkey answers a browser only: a paired app confirms with POST /me/confirm/browser")
		return
	}
	if !s.passkeyLimiter.allow(networkOf(s.clientIP(r))) {
		writeError(w, http.StatusTooManyRequests, "too many attempts, try again in a minute")
		return
	}
	s.askForPasskey(w, r, p.UserID, currentSessionHash(r), func(o passkeyOptions) any { return o })
}

// ---- a paired app ----------------------------------------------------------------------------------------

// A native app cannot use the passkey of an address its maker did not write into it, so it confirms in
// the browser, bound as OAuth binds an app that signs in there (RFC 7636): it keeps a secret and sends its
// hash; the browser's page gets a request, asks for the passkey and hands back a code; and the code is
// worth something only together with the secret and the token that began.

const (
	browserConfirmTTL     = 5 * time.Minute
	browserConfirmCodeTTL = 2 * time.Minute
)

type browserConfirm struct {
	token, user uuid.UUID
	device      string
	challenge   []byte // SHA-256 of the app's secret
	expires     time.Time
	key         Passkey // what confirmed it, once a code was given
}

// browserConfirms are those under way, in memory like challenges: at most one for each paired app, so a new
// one takes the place of the last. Requests and codes are kept by their hashes, and work once.
type browserConfirms struct {
	mu       sync.Mutex
	requests map[string]browserConfirm
	codes    map[string]browserConfirm
}

func (c *browserConfirms) begin(b browserConfirm) (string, time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.requests == nil {
		c.requests, c.codes = map[string]browserConfirm{}, map[string]browserConfirm{}
	}
	now := time.Now()
	for _, m := range []map[string]browserConfirm{c.requests, c.codes} {
		for k, old := range m {
			if old.token == b.token || now.After(old.expires) {
				delete(m, k)
			}
		}
	}
	request, hash := newToken("")
	b.expires = now.Add(browserConfirmTTL)
	c.requests[string(hash)] = b
	return request, b.expires
}

func (c *browserConfirms) waiting(request string) (browserConfirm, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	b, ok := c.requests[string(hashToken(request))]
	return b, ok && time.Now().Before(b.expires)
}

// confirmed ends a request and gives the code for it; ok is false when it was used or replaced meanwhile.
func (c *browserConfirms) confirmed(request string, key Passkey) (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	at := string(hashToken(request))
	b, ok := c.requests[at]
	delete(c.requests, at)
	if !ok || time.Now().After(b.expires) {
		return "", false
	}
	code, hash := newToken("")
	b.key, b.expires = key, time.Now().Add(browserConfirmCodeTTL)
	c.codes[string(hash)] = b
	return code, true
}

// redeem spends a code, whatever it is worth: only to the token that began, with its secret.
func (c *browserConfirms) redeem(code, verifier string, token uuid.UUID) (browserConfirm, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	at := string(hashToken(code))
	b, ok := c.codes[at]
	delete(c.codes, at)
	sum := sha256.Sum256([]byte(verifier))
	return b, ok && time.Now().Before(b.expires) && b.token == token && subtle.ConstantTimeCompare(sum[:], b.challenge) == 1
}

type browserConfirmRequest struct {
	Challenge string `json:"challenge" description:"The SHA-256 of a random text that the app keeps, its verifier, as base64url without padding."`
}

type browserConfirmResponse struct {
	URL       string    `json:"url" description:"The dashboard's page that asks for the passkey, to open in the system's browser. It ends at servera://confirmed?code=…"`
	ExpiresAt time.Time `json:"expiresAt"`
}

// beginBrowserConfirm gives a paired app the page that confirms with a passkey.
func (s *Server) beginBrowserConfirm(w http.ResponseWriter, r *http.Request) {
	p := principal(r.Context())
	if !p.device() {
		writeError(w, http.StatusForbidden, "only a paired app confirms this way: the dashboard needs no confirmation")
		return
	}
	var in browserConfirmRequest
	if err := decode(r, &in); err != nil {
		s.fail(w, err)
		return
	}
	challenge, err := base64.RawURLEncoding.DecodeString(in.Challenge)
	if err != nil || len(challenge) != sha256.Size {
		writeError(w, http.StatusUnprocessableEntity, "the challenge must be the SHA-256 of the verifier, as base64url without padding")
		return
	}
	_, site, _, err := s.passkeysAt(r.Context(), p.UserID, s.confirmSites(r))
	if err != nil {
		s.fail(w, err)
		return
	}
	if site.Host == "" {
		writeError(w, http.StatusConflict, "this account has no passkey that works here: use your password")
		return
	}
	request, expires := s.browserConfirms.begin(browserConfirm{token: p.Scope.TokenID, user: p.UserID, device: p.Scope.Name, challenge: challenge})
	w.Header().Set("Cache-Control", "no-store")
	// After the #, so that no log on the way has it.
	writeJSON(w, http.StatusOK, browserConfirmResponse{URL: site.Origin + "/confirm#" + request, ExpiresAt: expires})
}

type confirmPageRequest struct {
	Request string `json:"request" description:"What stands after the # of the page's address."`
}

type confirmPageOptions struct {
	Device    string `json:"device" description:"The paired app that asks."`
	PublicKey any    `json:"publicKey" description:"The options for the browser, as PublicKeyCredential.parseRequestOptionsFromJSON reads them."`
}

const browserConfirmOver = "this request is too old or was used: start again in the app"

// confirmPageOptions tells the page which app asks, and gives it a challenge for one of the account's passkeys.
func (s *Server) confirmPageOptions(w http.ResponseWriter, r *http.Request) {
	if !s.sameOrigin(r) {
		writeError(w, http.StatusForbidden, "cross-origin request rejected")
		return
	}
	var in confirmPageRequest
	if err := decode(r, &in); err != nil {
		s.fail(w, err)
		return
	}
	if !s.passkeyLimiter.allow(networkOf(s.clientIP(r))) {
		writeError(w, http.StatusTooManyRequests, "too many attempts, try again in a minute")
		return
	}
	b, ok := s.browserConfirms.waiting(in.Request)
	if !ok {
		writeError(w, http.StatusNotFound, browserConfirmOver)
		return
	}
	s.askForPasskey(w, r, b.user, hashToken(in.Request), func(o passkeyOptions) any {
		return confirmPageOptions{Device: b.device, PublicKey: o.PublicKey}
	})
}

type confirmPageAnswer struct {
	Request    string          `json:"request" description:"What stands after the # of the page's address."`
	Credential json.RawMessage `json:"credential" description:"The browser's answer, as PublicKeyCredential.toJSON gives it."`
}

type confirmPageResponse struct {
	Redirect string `json:"redirect" description:"Where the page goes now: back to the app, with a code that works once, for two minutes, and only for that app."`
}

// confirmPage takes the passkey's answer and hands the browser what leads back to the app.
func (s *Server) confirmPage(w http.ResponseWriter, r *http.Request) {
	if !s.sameOrigin(r) {
		writeError(w, http.StatusForbidden, "cross-origin request rejected")
		return
	}
	var in confirmPageAnswer
	if err := decode(r, &in); err != nil {
		s.fail(w, err)
		return
	}
	if !s.loginLimiter.allow(networkOf(s.clientIP(r))) {
		writeError(w, http.StatusTooManyRequests, "too many attempts, try again in a minute")
		return
	}
	b, ok := s.browserConfirms.waiting(in.Request)
	if !ok {
		writeError(w, http.StatusNotFound, browserConfirmOver)
		return
	}
	_, key, ok := s.checkPasskey(w, r, in.Credential, s.confirming(b.user, hashToken(in.Request)))
	if !ok {
		return
	}
	code, ok := s.browserConfirms.confirmed(in.Request, key)
	if !ok {
		writeError(w, http.StatusNotFound, browserConfirmOver)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, confirmPageResponse{Redirect: "servera://confirmed?" + url.Values{"code": {code}}.Encode()})
}

type confirmRequest struct {
	Password    string `json:"password,omitempty"`
	Code        string `json:"code,omitempty" description:"Authenticator or recovery code, required with the password while two-step sign-in is enabled."`
	BrowserCode string `json:"browserCode,omitempty" description:"In place of both: the code the browser's page came back with (POST /me/confirm/browser)."`
	Verifier    string `json:"verifier,omitempty" description:"With browserCode: the text whose SHA-256 was its challenge."`
}

type confirmResponse struct {
	Until time.Time `json:"until" description:"When the confirmation lapses: the app asks again after it."`
}

// confirmDevice records that a paired app confirmed its account, with the password and second step or with
// a passkey in the browser: for confirmWindow its token may do what the dashboard does (ADR 0079). An open
// confirmation does not confirm the next one.
func (s *Server) confirmDevice(w http.ResponseWriter, r *http.Request) {
	p := principal(r.Context())
	if !p.device() {
		writeError(w, http.StatusForbidden, "only a paired app confirms its password: the dashboard needs no confirmation")
		return
	}
	var in confirmRequest
	if err := decode(r, &in); err != nil {
		s.fail(w, err)
		return
	}
	data := map[string]string{"ip": s.clientIP(r)}
	if in.BrowserCode != "" {
		b, ok := s.browserConfirms.redeem(in.BrowserCode, in.Verifier, p.Scope.TokenID)
		if ok { // a passkey removed meanwhile opens nothing
			_, err := s.store.passkey(r.Context(), p.UserID, b.key.ID)
			if ok = err == nil; !ok && !errors.Is(err, ErrNotFound) {
				s.fail(w, err)
				return
			}
		}
		if !ok {
			writeError(w, http.StatusUnprocessableEntity, "this confirmation is too old or was used: confirm again")
			return
		}
		data = s.passkeyLogged(r, b.key)
	} else {
		u, err := s.store.UserByID(r.Context(), p.UserID)
		if err != nil {
			s.fail(w, err)
			return
		}
		if !s.confirmPassword(w, r, u, passwordProof{Password: in.Password, Code: in.Code}) {
			return
		}
	}
	var at time.Time
	if err := s.store.db.QueryRow(r.Context(), `UPDATE api_tokens SET confirmed_at=now() WHERE id=$1 RETURNING confirmed_at`,
		p.Scope.TokenID).Scan(&at); err != nil {
		s.fail(w, err)
		return
	}
	s.store.Audit(r.Context(), nil, &p.UserID, p.actorKind(), "auth.device.confirm", "api_token", &p.Scope.TokenID, data)
	writeJSON(w, http.StatusOK, confirmResponse{Until: at.Add(confirmWindow)})
}

var confirmRoutes = []route{
	{Method: http.MethodPost, Path: "/me/passkey/options", Access: accessSignedIn, NoAsk: personOnly,
		Description: "Requires a dashboard session. A challenge for confirming one request with a passkey of the account: its answer goes into that request as passkey. It works once, for five minutes. 409 when the account has no passkey for this address.",
		Response:    passkeyOptions{}, Handler: (*Server).passkeyConfirmOptions},
	{Method: http.MethodPost, Path: "/me/confirm", Access: accessSignedIn, NoAsk: personOnly,
		Description: "A paired app confirms that it is the account's owner, with the password and second step or with the code of POST /me/confirm/browser: for ten minutes its token may use the settings that otherwise need the dashboard (ADR 0079), and send what asks for the password without it. Device tokens only.",
		Request:     confirmRequest{}, Response: confirmResponse{}, Handler: (*Server).confirmDevice},
	{Method: http.MethodPost, Path: "/me/confirm/browser", Access: accessSignedIn, NoAsk: personOnly,
		Description: "Begins a paired app's confirmation with a passkey, on a page in the system's browser (ADR 0130). It works once, for five minutes, and a new one ends the last. 409 when the account has no passkey for an address the app can open. Device tokens only.",
		Request:     browserConfirmRequest{}, Response: browserConfirmResponse{}, Handler: (*Server).beginBrowserConfirm},
	{Method: http.MethodPost, Path: "/auth/confirm/options", Access: accessPublic,
		Description: "For the page of POST /me/confirm/browser: which app asks, and a challenge for a passkey of its account. 404 when the request is too old or was used.",
		Request:     confirmPageRequest{}, Response: confirmPageOptions{}, Handler: (*Server).confirmPageOptions},
	{Method: http.MethodPost, Path: "/auth/confirm", Access: accessPublic,
		Description: "For the page of POST /me/confirm/browser: takes the passkey's answer and says where the page goes, back to the app with a code.",
		Request:     confirmPageAnswer{}, Response: confirmPageResponse{}, Handler: (*Server).confirmPage},
}
