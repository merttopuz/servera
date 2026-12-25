package server

import (
	"context"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/servera-build/servera/internal/ids"
)

// Passkeys (ADR 0111): one more way in to an account that has a password. A passkey is both steps of
// a sign-in, and belongs to the host name the dashboard had when it was made.

const (
	passkeyTTL       = 5 * time.Minute
	passkeysWaiting  = 20_000 // ceremonies kept at once; the oldest goes first
	passkeysMax      = 20     // for one account
	passkeyNameMax   = 60
	passkeyAnswerMax = 64 << 10
	passkeyCookie    = "servera_passkey"

	// codePasskeyRemoved tells a page that the passkey was one of this installation's and is no more, so
	// the browser can drop it.
	codePasskeyRemoved = "passkey_removed"
)

// ---- where passkeys work -------------------------------------------------------------------------------

// passkeySite is the one address passkeys are made for and work at. The zero value: none can exist.
type passkeySite struct {
	Host   string // the relying party id
	Origin string // what the browser must say it is on
}

// passkeySite is the dashboard's own address, never what a request says it is. Under localhost the
// installation does not know its port, which the computer around its virtual machine gives and changes,
// and one on somebody's computer (ADR 0099) has names of its own there: then the request says which name
// and port it came to. Those go on once it is published, or who has only a passkey made there is locked out.
// Another name is not believed. Another port is, and gives nothing away: a browser sends the session
// cookie of localhost to every port of it as well.
func (s *Server) passkeySite(r *http.Request) passkeySite { return s.passkeySiteAt(r.Host) }

// passkeySiteAt is passkeySite for a request that comes to this name and port.
func (s *Server) passkeySiteAt(host string) passkeySite {
	asked := passkeySiteOf("http://" + strings.ToLower(host))
	if own := passkeySiteOf(s.publicURL()); !s.private() && (s.cfg.PublicURL != "" || !underLocalhost(own.Host)) && !(s.localToo() && underLocalhost(asked.Host)) {
		return own
	}
	if !slices.Contains(s.passkeyHosts(), asked.Host) {
		return passkeySite{}
	}
	return asked
}

// passkeySiteHere is passkeySite for a browser that stands there. After a move the old name goes on answering a
// page that was open, and there may be a bare IP: a browser gives no passkey of the dashboard's name to those.
func (s *Server) passkeySiteHere(r *http.Request) passkeySite {
	site := s.passkeySite(r)
	scheme, _, _ := strings.Cut(site.Origin, "://")
	if site.Host == "" || passkeySiteOf(scheme+"://"+r.Host) != site {
		return passkeySite{}
	}
	return site
}

// passkeyHosts are the names whose passkeys work now, for what is asked without a browser there.
func (s *Server) passkeyHosts() []string {
	if s.localToo() {
		hosts := append([]string{"localhost"}, s.localPanels()...)
		if site := passkeySiteOf(s.publicURL()); !s.private() && site.Host != "" {
			hosts = append(hosts, site.Host)
		}
		return hosts
	}
	if site := passkeySiteOf(s.publicURL()); site.Host != "" {
		return []string{site.Host}
	}
	return []string{}
}

func underLocalhost(host string) bool {
	return host == "localhost" || strings.HasSuffix(host, ".localhost")
}

// passkeySiteOf is the site at an address. Browsers make passkeys for names only, never for an IP, and
// only over HTTPS or on the computer itself.
func passkeySiteOf(address string) passkeySite {
	u, err := url.Parse(address)
	if err != nil {
		return passkeySite{}
	}
	host := strings.ToLower(u.Hostname())
	if host == "" || net.ParseIP(host) != nil || (u.Scheme != "https" && !underLocalhost(host)) || protocol.ValidateRPID(host) != nil {
		return passkeySite{}
	}
	origin := u.Scheme + "://" + host
	if p := u.Port(); p != "" && (u.Scheme != "https" || p != "443") && (u.Scheme != "http" || p != "80") {
		origin += ":" + p
	}
	return passkeySite{Host: host, Origin: origin}
}

// party is the library with this site's rules: its host, its one origin, no frame of another site.
func (p passkeySite) party() (*webauthn.WebAuthn, error) {
	return webauthn.New(&webauthn.Config{
		RPID: p.Host, RPDisplayName: "Servera", RPOrigins: []string{p.Origin},
		AttestationPreference: protocol.PreferNoAttestation,
		AuthenticatorSelection: protocol.AuthenticatorSelection{
			ResidentKey: protocol.ResidentKeyRequirementRequired, RequireResidentKey: protocol.ResidentKeyRequired(),
			UserVerification: protocol.VerificationRequired,
		},
		Timeouts: webauthn.TimeoutsConfig{
			Login:        webauthn.TimeoutConfig{Timeout: passkeyTTL, TimeoutUVD: passkeyTTL},
			Registration: webauthn.TimeoutConfig{Timeout: passkeyTTL, TimeoutUVD: passkeyTTL},
		},
		// Password managers add answers to extensions nobody asked for; the specification has them ignored.
		ExtensionsUnsolicitedOutputPolicy: protocol.UnsolicitedOutputPolicyIgnore,
	})
}

// ---- ceremonies ------------------------------------------------------------------------------------------

// passkeyCeremony is one challenge that waits for its answer: in memory, five minutes, once.
type passkeyCeremony struct {
	session webauthn.SessionData
	site    passkeySite
	browser []byte // the hash of what binds it: the sign-in page's cookie, the session that adds or confirms, or an app's request
	expires time.Time
}

type passkeyCeremonies struct {
	mu    sync.Mutex
	m     map[string]passkeyCeremony
	order []string // oldest first: all live equally long
}

func (c *passkeyCeremonies) begin(cer passkeyCeremony) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.m == nil {
		c.m = map[string]passkeyCeremony{}
	}
	now := time.Now()
	for len(c.order) > 0 {
		old, waits := c.m[c.order[0]]
		if waits && now.Before(old.expires) && len(c.order) < passkeysWaiting {
			break
		}
		delete(c.m, c.order[0])
		c.order = c.order[1:]
	}
	cer.expires = now.Add(passkeyTTL)
	c.m[cer.session.Challenge] = cer
	c.order = append(c.order, cer.session.Challenge)
}

// take returns the ceremony a challenge belongs to and forgets it, whatever the answer is worth. ok is
// false when it is unknown, used, too old, or was given to another browser.
func (c *passkeyCeremonies) take(challenge string, browser []byte) (passkeyCeremony, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	cer, ok := c.m[challenge]
	delete(c.m, challenge)
	if !ok || time.Now().After(cer.expires) || len(browser) == 0 || subtle.ConstantTimeCompare(cer.browser, browser) != 1 {
		return passkeyCeremony{}, false
	}
	return cer, true
}

// passkeyBrowser is what the browser's sign-ins are bound to, from its cookie; "" without one.
func passkeyBrowser(r *http.Request) string {
	c, err := r.Cookie(passkeyCookieName(r))
	if err != nil || len(c.Value) != base64.RawURLEncoding.EncodedLen(32) {
		return ""
	}
	return c.Value
}

func passkeyCookieName(r *http.Request) string { return hostCookie(r, passkeyCookie) }

// ---- store -------------------------------------------------------------------------------------------------

// Passkey is one of an account's passkeys, as its owner sees it.
type Passkey struct {
	ID           uuid.UUID  `json:"id"`
	Name         string     `json:"name"`
	Host         string     `json:"host" description:"The dashboard's host name it was made at: it works there only."`
	Usable       bool       `json:"usable" description:"It can sign in at the address the dashboard is open at; for an app, at any address the dashboard has now."`
	CreatedAt    time.Time  `json:"createdAt"`
	LastUsedAt   *time.Time `json:"lastUsedAt"`
	CredentialID string     `json:"credentialId" description:"The browser's name for it, as base64url: what a page needs to tell the browser that it was removed."`

	user       uuid.UUID
	credential webauthn.Credential
}

const passkeyColumns = `id, user_id, credential_id, public_key, host, name, flags, sign_count, transports, created_at, last_used_at`

func scanPasskey(row pgx.CollectableRow) (Passkey, error) {
	var p Passkey
	var flags int16
	var count int64
	var transports []string
	c := &p.credential
	if err := row.Scan(&p.ID, &p.user, &c.ID, &c.PublicKey, &p.Host, &p.Name, &flags, &count, &transports, &p.CreatedAt, &p.LastUsedAt); err != nil {
		return p, err
	}
	c.Flags = webauthn.NewCredentialFlags(protocol.AuthenticatorFlags(flags))
	c.Authenticator.SignCount = uint32(count)
	for _, t := range transports {
		c.Transport = append(c.Transport, protocol.AuthenticatorTransport(t))
	}
	p.CredentialID = base64.RawURLEncoding.EncodeToString(c.ID)
	return p, nil
}

func (s *Store) passkeys(ctx context.Context, uid uuid.UUID) ([]Passkey, error) {
	rows, err := s.db.Query(ctx, `SELECT `+passkeyColumns+` FROM passkeys WHERE user_id=$1 ORDER BY created_at, id`, uid)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanPasskey)
}

func (s *Store) passkey(ctx context.Context, uid, id uuid.UUID) (Passkey, error) {
	rows, err := s.db.Query(ctx, `SELECT `+passkeyColumns+` FROM passkeys WHERE user_id=$1 AND id=$2`, uid, id)
	if err != nil {
		return Passkey{}, err
	}
	p, err := pgx.CollectExactlyOneRow(rows, scanPasskey)
	return p, mapErr(err)
}

// passkeyAt finds a passkey by what the browser calls it, among those made at a host.
func (s *Store) passkeyAt(ctx context.Context, host string, credentialID []byte) (Passkey, error) {
	rows, err := s.db.Query(ctx, `SELECT `+passkeyColumns+` FROM passkeys WHERE credential_id=$1 AND host=$2`, credentialID, host)
	if err != nil {
		return Passkey{}, err
	}
	p, err := pgx.CollectExactlyOneRow(rows, scanPasskey)
	return p, mapErr(err)
}

var errTooManyPasskeys = fmt.Errorf("an account has at most %d passkeys: remove one first", passkeysMax)

// passkeyTransports are the ways to a device that the specification names.
var passkeyTransports = []protocol.AuthenticatorTransport{protocol.Internal, protocol.Hybrid, protocol.USB, protocol.NFC, protocol.BLE, protocol.SmartCard}

// addPasskey keeps a new passkey under a name the account has not used yet, for a session that still
// lives (ErrNotFound: it was ended meanwhile).
func (s *Store) addPasskey(ctx context.Context, uid uuid.UUID, session []byte, host, name string, c *webauthn.Credential) (Passkey, error) {
	id := ids.New()
	err := s.tx(ctx, func(tx pgx.Tx) error {
		// The account's row is the lock: two tabs that add at once get two names, and no more than the
		// most; and one that waited while the account was taken back (takeBack) finds its session gone.
		if _, err := tx.Exec(ctx, `SELECT 1 FROM users WHERE id=$1 FOR UPDATE`, uid); err != nil {
			return err
		}
		var lives bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM sessions WHERE id_hash=$1 AND user_id=$2)`, session, uid).Scan(&lives); err != nil {
			return err
		}
		if !lives {
			return ErrNotFound
		}
		rows, err := tx.Query(ctx, `SELECT name FROM passkeys WHERE user_id=$1`, uid)
		if err != nil {
			return err
		}
		names, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return err
		}
		if len(names) >= passkeysMax {
			return errTooManyPasskeys
		}
		transports := []string{}
		for _, t := range passkeyTransports {
			if slices.Contains(c.Transport, t) {
				transports = append(transports, string(t))
			}
		}
		_, err = tx.Exec(ctx, `INSERT INTO passkeys (id, user_id, credential_id, public_key, host, name, flags, sign_count, transports)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)`, id, uid, c.ID, c.PublicKey, host, untaken(name, names),
			int16(c.Flags.ProtocolValue()), int64(c.Authenticator.SignCount), transports)
		return mapErr(err)
	})
	if err != nil {
		return Passkey{}, err
	}
	return s.passkey(ctx, uid, id)
}

// untaken is name, or "name 2" and so on where it is taken.
func untaken(name string, taken []string) string {
	out := name
	for n := 2; slices.Contains(taken, out); n++ {
		out = fmt.Sprintf("%s %d", name, n)
	}
	return out
}

// errPasskeyCopied: its counter did not go up, so two devices may hold it.
var errPasskeyCopied = errors.New("the passkey's counter went backwards")

// usePasskey records the use of a passkey and does what it opens, together: a passkey
// removed meanwhile opens nothing. The count is written only where it is higher, so of two answers
// with the same count one is refused.
func (s *Store) usePasskey(ctx context.Context, p Passkey, used *webauthn.Credential, opens func(pgx.Tx) error) error {
	return s.tx(ctx, func(tx pgx.Tx) error {
		var before int64
		if err := tx.QueryRow(ctx, `SELECT sign_count FROM passkeys WHERE id=$1 FOR UPDATE`, p.ID).Scan(&before); err != nil {
			return mapErr(err)
		}
		if now := int64(used.Authenticator.SignCount); used.Authenticator.CloneWarning || (now <= before && (now != 0 || before != 0)) {
			return errPasskeyCopied
		}
		if _, err := tx.Exec(ctx, `UPDATE passkeys SET sign_count=$2, flags=$3, last_used_at=now() WHERE id=$1`,
			p.ID, int64(used.Authenticator.SignCount), int16(used.Flags.ProtocolValue())); err != nil {
			return err
		}
		return opens(tx)
	})
}

// removePasskey removes a passkey and signs out the browsers it signed in, but keep (nil: none is kept).
func (s *Store) removePasskey(ctx context.Context, uid, id uuid.UUID, keep []byte) error {
	return s.tx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE sessions SET passkey_id=NULL WHERE passkey_id=$1 AND user_id=$2 AND id_hash=$3`, id, uid, keep); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `DELETE FROM passkeys WHERE id=$1 AND user_id=$2`, id, uid)
		if err == nil && tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return err
	})
}

// passkeysHere is how many passkeys work at the dashboard's present address.
func (s *Server) passkeysHere(ctx context.Context) int {
	var n int
	_ = s.store.db.QueryRow(ctx, `SELECT count(*) FROM passkeys WHERE host = ANY($1)`, s.passkeyHosts()).Scan(&n)
	return n
}

// ---- the library's view of an account ---------------------------------------------------------------------

type passkeyUser struct {
	*User
	credentials []webauthn.Credential
}

func (u passkeyUser) WebAuthnID() []byte { return u.ID[:] }

func (u passkeyUser) WebAuthnName() string { return u.Email }

func (u passkeyUser) WebAuthnDisplayName() string {
	if u.Name == "" {
		return u.Email
	}
	return u.Name
}

func (u passkeyUser) WebAuthnCredentials() []webauthn.Credential { return u.credentials }

// passkeyMakers names what keeps a passkey, by the AAGUID it gives (the public list of
// passkeydeveloper/passkey-authenticator-aaguids, read 2026-12-22). It is a name to show and nothing
// more: without attestation anybody can claim any of them.
var passkeyMakers = map[string]string{
	"fbfc3007-154e-4ecc-8c0b-6e020557d7bd": "iCloud Keychain",
	"dd4ec289-e01d-41c9-bb89-70fa845d4bf2": "iCloud Keychain",
	"ea9b8d66-4d01-1d21-3ce4-b6b48cb575d4": "Google Password Manager",
	"adce0002-35bc-c60a-648b-0b25f1f05503": "Chrome on Mac",
	"771b48fd-d3d4-4f74-9232-fc157ab0507a": "Edge on Mac",
	"08987058-cadc-4b81-b6e1-30de50dcbe96": "Windows Hello",
	"9ddd1817-af5a-4672-a2b9-3e3dd95000a9": "Windows Hello",
	"6028b017-b1d4-4c02-b4b3-afcdafc96bb2": "Windows Hello",
	"d3452668-01fd-4c12-926c-83a4204853aa": "Microsoft Password Manager",
	"bada5566-a7aa-401f-bd96-45619a55120d": "1Password",
	"d548826e-79b4-db40-a3d8-11116f7e8349": "Bitwarden",
	"531126d6-e717-415c-9320-3d9aa6981239": "Dashlane",
	"b84e4048-15dc-4dd0-8640-f4f60813c8af": "NordPass",
	"0ea242b4-43c4-4a1b-8b17-dd6d0b6baec6": "Keeper",
	"f3809540-7f14-49c1-a8b3-8f813b225541": "Enpass",
	"b78a0a55-6ef8-d246-a042-ba0f6d55050c": "LastPass",
	"50726f74-6f6e-5061-7373-50726f746f6e": "Proton Pass",
	"53414d53-554e-4700-0000-000000000000": "Samsung Pass",
	"fdb141b2-5d84-443e-8a35-4698c205a502": "KeePassXC",
	"eaecdef2-1c31-5634-8639-f1cbd9c00a08": "KeePassDX",
}

// passkeyName is what a new passkey is called: what keeps it when that is known, else the browser and
// system it was made with, which the page says.
func passkeyName(c *webauthn.Credential, browser string) string {
	if id, err := uuid.FromBytes(c.Authenticator.AAGUID); err == nil && passkeyMakers[id.String()] != "" {
		return passkeyMakers[id.String()]
	}
	portable := func(t protocol.AuthenticatorTransport) bool { return t == protocol.USB || t == protocol.NFC }
	if len(c.Transport) > 0 && !slices.ContainsFunc(c.Transport, func(t protocol.AuthenticatorTransport) bool { return !portable(t) }) {
		return "Security Key"
	}
	if name, err := givenName(browser, passkeyNameMax); err == nil {
		return name
	}
	return "Passkey"
}

// ---- signing in ----------------------------------------------------------------------------------------------

type passkeyOptions struct {
	PublicKey any `json:"publicKey" description:"The options for the browser, as PublicKeyCredential.parseCreationOptionsFromJSON or parseRequestOptionsFromJSON reads them."`
}

type passkeyLoginRequest struct {
	Credential json.RawMessage `json:"credential" description:"The browser's answer, as PublicKeyCredential.toJSON gives it."`
}

// passkeyLogged is what the Activity Log keeps of a passkey: the id tells two apart that had one name.
func (s *Server) passkeyLogged(r *http.Request, k Passkey) map[string]string {
	return map[string]string{"ip": s.clientIP(r), "passkey": k.Name, "passkeyId": k.ID.String()}
}

const noPasskeysHere = "passkeys do not work at this address: open the dashboard at its own name"

// passkeyLoginOptions gives a sign-in page its challenge. It asks for no email and names no passkey, so
// it says nothing about who has one.
func (s *Server) passkeyLoginOptions(w http.ResponseWriter, r *http.Request) {
	if !s.passkeyLimiter.allow(networkOf(s.clientIP(r))) {
		writeError(w, http.StatusTooManyRequests, "too many attempts, try again in a minute")
		return
	}
	site := s.passkeySite(r)
	if site.Host == "" {
		writeError(w, http.StatusConflict, noPasskeysHere)
		return
	}
	party, err := site.party()
	if err != nil {
		s.fail(w, err)
		return
	}
	options, session, err := party.BeginDiscoverableLogin()
	if err != nil {
		s.fail(w, err)
		return
	}
	// Several tabs may wait at once: they share the browser's cookie and have their own challenges.
	browser := passkeyBrowser(r)
	if browser == "" {
		browser = base64.RawURLEncoding.EncodeToString(randomBytes(32))
		http.SetCookie(w, &http.Cookie{Name: passkeyCookieName(r), Value: browser, Path: "/", HttpOnly: true, Secure: isHTTPS(r), SameSite: http.SameSiteStrictMode})
	}
	s.passkeyWaits.begin(passkeyCeremony{session: *session, site: site, browser: hashToken(browser)})
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, passkeyOptions{PublicKey: options.Response})
}

// passkeyLogin signs in with a passkey. It is both steps: the device had to verify its user.
func (s *Server) passkeyLogin(w http.ResponseWriter, r *http.Request) {
	if !s.sameOrigin(r) {
		writeError(w, http.StatusForbidden, "cross-origin request rejected")
		return
	}
	var in passkeyLoginRequest
	if err := decode(r, &in); err != nil {
		s.fail(w, err)
		return
	}
	ip := s.clientIP(r)
	if !s.loginLimiter.allow(networkOf(ip)) {
		writeError(w, http.StatusTooManyRequests, "too many attempts, try again in a minute")
		return
	}
	use := passkeyUse{waits: &s.passkeyWaits, refused: http.StatusUnauthorized, closed: http.StatusForbidden,
		late: "the sign-in expired: try again", instead: "sign in with your password", many: "too many failed sign-ins for this account; try again in 15 minutes",
		provider: "this installation signs in through its identity provider: use the button above"}
	if browser := passkeyBrowser(r); browser != "" {
		use.browser = hashToken(browser)
	}
	tok, hash := newToken("")
	use.opens = func(ctx context.Context, tx pgx.Tx, key Passkey) error {
		_, err := tx.Exec(ctx, `INSERT INTO sessions (id_hash,user_id,expires_at,user_agent,ip,passkey_id) VALUES ($1,$2,$3,$4,$5,$6)`,
			hash, key.user, time.Now().Add(sessionTTL), r.UserAgent(), ip, key.ID)
		return err
	}
	u, key, ok := s.checkPasskey(w, r, in.Credential, use)
	if !ok {
		return
	}
	s.store.Audit(r.Context(), nil, &u.ID, "user", "auth.login", "user", &u.ID, s.passkeyLogged(r, key))
	s.setSessionCookie(w, r, tok)
	writeJSON(w, http.StatusOK, u)
}

// passkeyUse is what an answer is for: signing in, or confirming a step (confirm.go). Both are checked the
// same (checkPasskey), and each says a refusal in its own words.
type passkeyUse struct {
	waits   *passkeyCeremonies                           // its own challenges: one given for something else proves nothing here
	browser []byte                                       // what the challenge has to be bound to; nil is refused
	account uuid.UUID                                    // whose passkey it has to be; Nil for signing in, where the passkey says who it is
	opens   func(context.Context, pgx.Tx, Passkey) error // done together with its use

	refused, closed     int    // the statuses: of an answer that proves nothing, and of an account that may not use it
	late, instead, many string // too old, what else to do, too many failures
	provider            string // the installation signs in through its identity provider only
}

// checkPasskey checks a browser's answer and records its use. It writes the refusal itself.
func (s *Server) checkPasskey(w http.ResponseWriter, r *http.Request, raw json.RawMessage, use passkeyUse) (*User, Passkey, bool) {
	refuse := func(status int, msg string) (*User, Passkey, bool) {
		writeError(w, status, msg)
		return nil, Passkey{}, false
	}
	removed := func() (*User, Passkey, bool) {
		writeJSON(w, use.refused, apiError{Error: "this passkey was removed: " + use.instead, Code: codePasskeyRemoved})
		return nil, Passkey{}, false
	}
	fail := func(err error) (*User, Passkey, bool) {
		s.fail(w, err)
		return nil, Passkey{}, false
	}
	answer, err := parsePasskeyAnswer(raw, protocol.ParseCredentialRequestResponseBytes)
	if err != nil {
		return fail(err)
	}
	cer, ok := use.waits.take(answer.Response.CollectedClientData.Challenge, use.browser)
	// The address may have moved since the challenge was given.
	if !ok || cer.site != s.passkeySite(r) {
		return refuse(use.refused, use.late)
	}
	ctx := r.Context()
	key, err := s.store.passkeyAt(ctx, cer.site.Host, answer.RawID)
	if errors.Is(err, ErrNotFound) {
		// A browser offers what it has for this host, and at localhost, or behind another port, that is also
		// what other programs made. Ours are made for an account's id.
		if id, err := uuid.FromBytes(answer.Response.UserHandle); err == nil {
			if _, err := s.store.UserByID(ctx, id); err == nil {
				return removed()
			}
		}
		return refuse(use.refused, "this passkey is not one of this installation's")
	}
	if err != nil {
		return fail(err)
	}
	// Whoever confirms is known, and it is that account's failures that count.
	uid := key.user
	if use.account != uuid.Nil {
		uid = use.account
	}
	u, err := s.store.UserByID(ctx, uid)
	if err != nil {
		return fail(err)
	}
	account := strings.ToLower(u.Email)
	if s.accountLimiter.full(account) {
		return refuse(http.StatusTooManyRequests, use.many)
	}
	if key.user != u.ID {
		s.accountLimiter.allow(account)
		return refuse(use.refused, "this passkey is another account's: "+use.instead)
	}
	party, err := cer.site.party()
	if err != nil {
		return fail(err)
	}
	var used *webauthn.Credential
	owner := passkeyUser{u, []webauthn.Credential{key.credential}}
	if len(cer.session.UserID) > 0 { // the challenge was given to a known account
		used, err = party.ValidateLogin(owner, cer.session, answer)
	} else {
		_, used, err = party.ValidatePasskeyLogin(func(_, _ []byte) (webauthn.User, error) { return owner, nil }, cer.session, answer)
	}
	if err != nil {
		s.accountLimiter.allow(account)
		if !answer.Response.AuthenticatorData.Flags.UserVerified() {
			return refuse(use.refused, unverifiedPasskey)
		}
		return refuse(use.refused, "the passkey was not accepted: "+use.instead)
	}
	// It is proven: from here on what is said is said to its owner, as after a right password.
	if u.Disabled {
		return refuse(use.closed, "this account is disabled; ask the installation's administrator")
	}
	if !s.mayUsePassword(ctx, u) {
		return refuse(use.closed, use.provider)
	}
	err = s.store.usePasskey(ctx, key, used, func(tx pgx.Tx) error { return use.opens(ctx, tx, key) })
	switch {
	case errors.Is(err, errPasskeyCopied):
		s.accountLimiter.allow(account)
		s.store.Audit(ctx, nil, &u.ID, "user", "auth.passkey.refused", "user", &u.ID, s.passkeyLogged(r, key))
		return refuse(use.refused, "this passkey may have been copied: "+use.instead+", then remove it in Settings")
	case errors.Is(err, ErrNotFound):
		return removed()
	case err != nil:
		return fail(err)
	}
	return u, key, true
}

const unverifiedPasskey = "this device did not check that it is you: use one with a PIN, a fingerprint or a face"

// mayUsePassword: whether the account may sign in with what is its own, and not a provider's. With
// providers only, that is for the installation's administrators (ADR 0065).
func (s *Server) mayUsePassword(ctx context.Context, u *User) bool {
	return u.hash != "" && (u.Admin || !s.signInPolicy(ctx).ProvidersOnly)
}

// parsePasskeyAnswer reads what the browser answered.
func parsePasskeyAnswer[T any](raw json.RawMessage, parse func([]byte) (*T, error)) (*T, error) {
	if len(raw) == 0 || len(raw) > passkeyAnswerMax {
		return nil, validationError{errors.New("this is not a passkey's answer")}
	}
	out, err := parse(raw)
	if err != nil {
		return nil, validationError{errors.New("this is not a passkey's answer")}
	}
	return out, nil
}

// ---- the account's passkeys ------------------------------------------------------------------------------------

type accountPasskeys struct {
	Origin   string    `json:"origin,omitempty" description:"Where a browser can add one: the dashboard's own address. Absent when none can be made: the dashboard has no name, or the account signs in through an identity provider."`
	Passkeys []Passkey `json:"passkeys" nullable:"false"`
}

func (s *Server) listPasskeys(w http.ResponseWriter, r *http.Request) {
	p, ok := s.ownerPrincipal(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	u, err := s.store.UserByID(ctx, p.UserID)
	if err != nil {
		s.fail(w, err)
		return
	}
	keys, err := s.store.passkeys(ctx, u.ID)
	if err != nil {
		s.fail(w, err)
		return
	}
	out := accountPasskeys{Passkeys: []Passkey{}}
	for _, k := range keys {
		out.Passkeys = append(out.Passkeys, s.shown(r, k))
	}
	if s.mayUsePassword(ctx, u) {
		out.Origin = s.passkeySite(r).Origin
	}
	writeJSON(w, http.StatusOK, out)
}

// shown says of a passkey whether it works: to a browser at the address it is at, to an app at any.
func (s *Server) shown(r *http.Request, k Passkey) Passkey {
	if principal(r.Context()).Kind == "session" {
		k.Usable = k.Host == s.passkeySite(r).Host
	} else {
		k.Usable = slices.Contains(s.passkeyHosts(), k.Host)
	}
	return k
}

// passkeyAdder is who adds a passkey, and where: a browser with a session, at the dashboard's address.
func (s *Server) passkeyAdder(w http.ResponseWriter, r *http.Request) (*User, passkeySite, bool) {
	p := principal(r.Context())
	if p.Kind != "session" {
		writeError(w, http.StatusForbidden, "a passkey is added in the browser: open the dashboard, Settings → You")
		return nil, passkeySite{}, false
	}
	u, err := s.store.UserByID(r.Context(), p.UserID)
	if err != nil {
		s.fail(w, err)
		return nil, passkeySite{}, false
	}
	if !s.mayUsePassword(r.Context(), u) {
		writeError(w, http.StatusConflict, "this account signs in through an identity provider, which has passkeys of its own")
		return nil, passkeySite{}, false
	}
	site := s.passkeySite(r)
	if site.Host == "" {
		writeError(w, http.StatusConflict, noPasskeysHere)
		return nil, passkeySite{}, false
	}
	return u, site, true
}

// addPasskeyOptionsRequest takes no passkey: one that could add another would be hard to take back (ADR 0130).
type addPasskeyOptionsRequest struct {
	passwordProof
}

func (s *Server) passkeyAddOptions(w http.ResponseWriter, r *http.Request) {
	u, site, ok := s.passkeyAdder(w, r)
	if !ok {
		return
	}
	var in addPasskeyOptionsRequest
	if err := decode(r, &in); err != nil {
		s.fail(w, err)
		return
	}
	keys, err := s.store.passkeys(r.Context(), u.ID)
	if err != nil {
		s.fail(w, err)
		return
	}
	if len(keys) >= passkeysMax {
		writeError(w, http.StatusConflict, errTooManyPasskeys.Error())
		return
	}
	if !s.confirmPassword(w, r, u, in.passwordProof) {
		return
	}
	party, err := site.party()
	if err != nil {
		s.fail(w, err)
		return
	}
	// A device that has one for this account says so instead of making a second.
	var have []protocol.CredentialDescriptor
	for _, k := range keys {
		if k.Host == site.Host {
			have = append(have, k.credential.Descriptor())
		}
	}
	options, session, err := party.BeginRegistration(passkeyUser{User: u}, webauthn.WithExclusions(have))
	if err != nil {
		s.fail(w, err)
		return
	}
	s.passkeyAdds.begin(passkeyCeremony{session: *session, site: site, browser: currentSessionHash(r)})
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, passkeyOptions{PublicKey: options.Response})
}

type addPasskeyRequest struct {
	Browser    string          `json:"browser,omitempty" description:"The browser and system it is made with: its name, where what keeps it is not known."`
	Credential json.RawMessage `json:"credential" description:"The browser's answer, as PublicKeyCredential.toJSON gives it."`
}

func (s *Server) addPasskey(w http.ResponseWriter, r *http.Request) {
	u, site, ok := s.passkeyAdder(w, r)
	if !ok {
		return
	}
	var in addPasskeyRequest
	if err := decode(r, &in); err != nil {
		s.fail(w, err)
		return
	}
	answer, err := parsePasskeyAnswer(in.Credential, protocol.ParseCredentialCreationResponseBytes)
	if err != nil {
		s.fail(w, err)
		return
	}
	cer, ok := s.passkeyAdds.take(answer.Response.CollectedClientData.Challenge, currentSessionHash(r))
	if !ok || cer.site != site {
		writeError(w, http.StatusConflict, "the passkey was not added: start again")
		return
	}
	party, err := site.party()
	if err != nil {
		s.fail(w, err)
		return
	}
	made, err := party.CreateCredential(passkeyUser{User: u}, cer.session, answer)
	if err != nil {
		msg := "the passkey was not accepted: try again, or use another device"
		if !answer.Response.AttestationObject.AuthData.Flags.UserVerified() {
			msg = unverifiedPasskey
		}
		writeError(w, http.StatusUnprocessableEntity, msg)
		return
	}
	ctx := r.Context()
	key, err := s.store.addPasskey(ctx, u.ID, currentSessionHash(r), site.Host, passkeyName(made, in.Browser), made)
	switch {
	case errors.Is(err, errTooManyPasskeys):
		writeError(w, http.StatusConflict, err.Error())
		return
	case errors.Is(err, ErrConflict):
		writeError(w, http.StatusConflict, "this passkey is already in use")
		return
	case errors.Is(err, ErrNotFound):
		writeError(w, http.StatusUnauthorized, "this browser was signed out")
		return
	case err != nil:
		s.fail(w, err)
		return
	}
	s.store.Audit(ctx, nil, &u.ID, "user", "auth.passkey.add", "user", &u.ID, s.passkeyLogged(r, key))
	writeJSON(w, http.StatusCreated, s.shown(r, key))
}

type passkeyParams struct {
	PasskeyID uuid.UUID `path:"passkeyID" json:"-"`
}

type renamePasskeyRequest struct {
	passkeyParams
	Name string `json:"name" minLength:"1" maxLength:"60"`
}

func (s *Server) renamePasskey(w http.ResponseWriter, r *http.Request) {
	p, ok := s.ownerPrincipal(w, r)
	if !ok {
		return
	}
	id, err := uuidParam(r, "passkeyID")
	if err != nil {
		s.fail(w, err)
		return
	}
	var in renamePasskeyRequest
	if err := decode(r, &in); err != nil {
		s.fail(w, err)
		return
	}
	name, err := givenName(in.Name, passkeyNameMax)
	if err != nil {
		s.fail(w, err)
		return
	}
	ctx := r.Context()
	key, err := s.store.passkey(ctx, p.UserID, id)
	if err != nil {
		s.fail(w, err)
		return
	}
	if was := key.Name; was != name {
		if _, err := s.store.db.Exec(ctx, `UPDATE passkeys SET name=$2 WHERE id=$1`, id, name); err != nil {
			s.fail(w, err)
			return
		}
		key.Name = name
		data := s.passkeyLogged(r, key)
		data["was"] = was
		s.store.Audit(ctx, nil, &p.UserID, p.actorKind(), "auth.passkey.rename", "user", &p.UserID, data)
	}
	writeJSON(w, http.StatusOK, s.shown(r, key))
}

type removePasskeyRequest struct {
	passkeyParams
	identityProof
}

// ForceRequestBody tells the API document's reflector that this DELETE has a body (ADR 0046).
func (removePasskeyRequest) ForceRequestBody() {}

func (s *Server) removePasskey(w http.ResponseWriter, r *http.Request) {
	p, ok := s.ownerPrincipal(w, r)
	if !ok {
		return
	}
	id, err := uuidParam(r, "passkeyID")
	if err != nil {
		s.fail(w, err)
		return
	}
	var in removePasskeyRequest
	if err := decode(r, &in); err != nil {
		s.fail(w, err)
		return
	}
	ctx := r.Context()
	key, err := s.store.passkey(ctx, p.UserID, id)
	if err != nil {
		s.fail(w, err)
		return
	}
	if !s.confirmIdentity(w, r, in.identityProof) {
		return
	}
	if err := s.store.removePasskey(ctx, p.UserID, id, currentSessionHash(r)); err != nil {
		s.fail(w, err)
		return
	}
	s.store.Audit(ctx, nil, &p.UserID, p.actorKind(), "auth.passkey.remove", "user", &p.UserID, s.passkeyLogged(r, key))
	w.WriteHeader(http.StatusNoContent)
}

var passkeyRoutes = []route{
	{Method: http.MethodPost, Path: "/auth/passkey/options", Access: accessPublic,
		Description: "A challenge for signing in with a passkey, for the browser that asks: it works once, for five minutes. Says nothing about accounts.",
		Response:    passkeyOptions{}, Handler: (*Server).passkeyLoginOptions},
	{Method: http.MethodPost, Path: "/auth/passkey/login", Access: accessPublic,
		Description: "Starts a session with a passkey. No second step follows: the device verified its user.",
		Request:     passkeyLoginRequest{}, Response: User{}, Handler: (*Server).passkeyLogin},

	{Method: http.MethodGet, Path: "/account/passkeys", Access: accessSignedIn,
		Description: "Requires a dashboard session or a paired app's token. The account's passkeys, with those made at an address the dashboard no longer has.",
		Response:    accountPasskeys{}, Handler: (*Server).listPasskeys},
	{Method: http.MethodPost, Path: "/account/passkeys/options", Access: accessSignedIn, NoAsk: personOnly,
		Description: "Requires a dashboard session. Checks the password, and the second step, and gives the browser what it needs to make a passkey: it works once, for five minutes.",
		Request:     addPasskeyOptionsRequest{}, Response: passkeyOptions{}, Handler: (*Server).passkeyAddOptions},
	{Method: http.MethodPost, Path: "/account/passkeys", Access: accessSignedIn, NoAsk: personOnly,
		Description: "Requires a dashboard session. Keeps the passkey the browser made.",
		Request:     addPasskeyRequest{}, Response: Passkey{}, Status: http.StatusCreated, Handler: (*Server).addPasskey},
	{Method: http.MethodPatch, Path: "/account/passkeys/{passkeyID}", Access: accessSignedIn, NoAsk: personOnly,
		Description: "Requires a dashboard session or a paired app's token.",
		Request:     renamePasskeyRequest{}, Response: Passkey{}, Handler: (*Server).renamePasskey},
	{Method: http.MethodDelete, Path: "/account/passkeys/{passkeyID}", Access: accessSignedIn, NoAsk: personOnly,
		Description: "Requires a dashboard session or a paired app's token, and that it is confirmed. Signs out the other browsers that signed in with it.",
		Request:     removePasskeyRequest{}, Status: http.StatusNoContent, Handler: (*Server).removePasskey},
}
