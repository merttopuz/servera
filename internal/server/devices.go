package server

import (
	"context"
	"encoding/base32"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/servera-build/servera/internal/words"
)

// Phones paired with an installation (ADR 0075). The dashboard shows a QR code holding the
// installation's address and id and a pairing code; the app exchanges the code for a device
// token. The phone inherits the dashboard session's trust: no password, two-step code or identity
// provider on the phone.

// devicePairingTTL is how long a pairing code works: long enough to take the phone out.
const devicePairingTTL = 2 * time.Minute

// installationKey is the settings key of the installation's id: it names the installation to a
// phone that pairs with it, so a new domain does not look like a new installation.
const installationKey = "installation"

type installationSetting struct {
	ID uuid.UUID `json:"id"`
}

// InstallationID is the installation's id, made on first use.
func (s *Store) InstallationID(ctx context.Context) (uuid.UUID, error) {
	id := uuid.Must(uuid.NewV7())
	if _, err := s.db.Exec(ctx, `INSERT INTO settings (key, value) VALUES ($1, jsonb_build_object('id', $2::text))
		ON CONFLICT (key) DO NOTHING`, installationKey, id.String()); err != nil {
		return uuid.Nil, err
	}
	var v installationSetting
	if err := s.GetSetting(ctx, installationKey, &v); err != nil {
		return uuid.Nil, err
	}
	return v.ID, nil
}

// Device is an app paired with the account, on an iPhone, an iPad or a Mac.
type Device struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
	// Model is the device's product name, as "iPhone 17 Pro" or "Mac Studio (2025)".
	Model      string     `json:"model"`
	CreatedAt  time.Time  `json:"createdAt"`
	LastUsedAt *time.Time `json:"lastUsedAt"`
	ExpiresAt  *time.Time `json:"expiresAt"`
	// Notifications is whether the phone has turned notifications on for this installation.
	Notifications bool `json:"notifications"`
}

func (s *Store) createDevicePairing(ctx context.Context, userID uuid.UUID, hash []byte, tokenExpires *time.Time) error {
	_, err := s.db.Exec(ctx, `INSERT INTO device_pairings (code_hash, user_id, expires_at, token_expires) VALUES ($1,$2,$3,$4)`,
		hash, userID, time.Now().Add(devicePairingTTL), tokenExpires)
	if err == nil {
		// Expired and used codes go: nothing is kept but what may still be used.
		_, _ = s.db.Exec(ctx, `DELETE FROM device_pairings WHERE expires_at < now() - interval '1 hour'`)
	}
	return err
}

// pairDevice claims a pairing code once and makes the device's token, in one transaction: a code
// claimed twice at once gives one token. An account deactivated since the code was made gets none.
func (s *Store) pairDevice(ctx context.Context, codeHash, tokenHash []byte, prefix, name, model string) (uuid.UUID, uuid.UUID, error) {
	var userID, deviceID uuid.UUID
	err := s.tx(ctx, func(tx pgx.Tx) error {
		var expires *time.Time
		err := tx.QueryRow(ctx, `UPDATE device_pairings p SET used_at=now()
			WHERE p.code_hash=$1 AND p.used_at IS NULL AND p.expires_at > now()
			AND NOT EXISTS (SELECT 1 FROM users u WHERE u.id=p.user_id AND u.disabled_at IS NOT NULL)
			RETURNING p.user_id, p.token_expires`, codeHash).Scan(&userID, &expires)
		if err != nil {
			return mapErr(err)
		}
		deviceID = uuid.Must(uuid.NewV7())
		_, err = tx.Exec(ctx, `INSERT INTO api_tokens (id,user_id,name,token_hash,prefix,expires_at,kind,device_model)
			VALUES ($1,$2,$3,$4,$5,$6,'device',$7)`, deviceID, userID, name, tokenHash, prefix, expires, model)
		return err
	})
	return userID, deviceID, err
}

// ListDevices returns the account's paired phones, newest first.
func (s *Store) ListDevices(ctx context.Context, userID uuid.UUID) ([]Device, error) {
	rows, err := s.db.Query(ctx, `SELECT id,name,coalesce(device_model,''),created_at,last_used_at,expires_at,
		EXISTS (SELECT 1 FROM device_notifications n WHERE n.device_id=api_tokens.id) FROM api_tokens
		WHERE user_id=$1 AND kind='device' ORDER BY created_at DESC`, userID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Device, error) {
		var d Device
		err := r.Scan(&d.ID, &d.Name, &d.Model, &d.CreatedAt, &d.LastUsedAt, &d.ExpiresAt, &d.Notifications)
		d.Model = deviceModelName(d.Model)
		return d, err
	})
}

// RevokeDevice removes one of the account's paired phones, whose token stops working at once, and
// returns its name for the log.
func (s *Store) RevokeDevice(ctx context.Context, userID, id uuid.UUID) (string, error) {
	var name string
	err := s.db.QueryRow(ctx, `DELETE FROM api_tokens WHERE id=$1 AND user_id=$2 AND kind='device' RETURNING name`, id, userID).Scan(&name)
	return name, mapErr(err)
}

// pairingCode is 160 random bits in lowercase base32: short enough for a QR code a phone reads at
// a glance, and not guessable within its two minutes.
func pairingCode() string {
	return strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(randomBytes(20)))
}

type devicePairingResponse struct {
	Link      string    `json:"link" description:"The servera://pair link the QR code holds."`
	QR        string    `json:"qr" description:"The link as an SVG QR code."`
	ExpiresAt time.Time `json:"expiresAt"`
}

// createDevicePairing shows a QR code a phone pairs with. Only from the dashboard: the phone gets
// a full token, which only a signed-in person may hand out (as for the CLI's login).
func (s *Server) createDevicePairing(w http.ResponseWriter, r *http.Request) {
	if !s.requireSession(w, r) {
		return
	}
	p := principal(r.Context())
	install, err := s.store.InstallationID(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	code := pairingCode()
	expires, err := s.capToken(r, nil) // an app that pairs another: no longer than its own (ADR 0079)
	if err != nil {
		s.fail(w, err)
		return
	}
	if err := s.store.createDevicePairing(r.Context(), p.UserID, hashToken(code), expires); err != nil {
		s.fail(w, err)
		return
	}
	q := url.Values{"url": {s.publicURL()}, "id": {install.String()}, "code": {code}}
	link := "servera://pair?" + q.Encode()
	svg, err := qrSVG(link)
	if err != nil {
		s.fail(w, err)
		return
	}
	s.audit(r, nil, "device.pairing", "user", &p.UserID, nil)
	writeJSON(w, http.StatusCreated, devicePairingResponse{Link: link, QR: svg, ExpiresAt: time.Now().Add(devicePairingTTL)})
}

type pairDeviceRequest struct {
	Code  string `json:"code"`
	Name  string `json:"name" description:"The phone's name, e.g. Tayfun's iPhone."`
	Model string `json:"model,omitempty" description:"The device: its hardware identifier (iPhone18,1), listed by its product name (iPhone 17 Pro), or the product name itself (Mac Studio (2025))."`
}

type pairDeviceResponse struct {
	Token          string    `json:"token" description:"The device token, shown only once."`
	DeviceID       uuid.UUID `json:"deviceId"`
	InstallationID uuid.UUID `json:"installationId"`
	Version        string    `json:"version"`
}

// pairDevice exchanges a pairing code for a device token. Public: the phone has no session, the
// code stands for the dashboard's.
func (s *Server) pairDevice(w http.ResponseWriter, r *http.Request) {
	var in pairDeviceRequest
	if err := decode(r, &in); err != nil {
		s.fail(w, err)
		return
	}
	if !s.loginLimiter.allow(networkOf(s.clientIP(r))) {
		writeError(w, http.StatusTooManyRequests, "too many attempts, try again in a minute")
		return
	}
	name := strings.TrimSpace(words.Cut(in.Name, 80))
	if name == "" {
		name = "Phone"
	}
	tok, hash := newToken(tokenPrefix)
	userID, deviceID, err := s.store.pairDevice(r.Context(), hashToken(strings.ToLower(strings.TrimSpace(in.Code))), hash, tok[:8],
		name, strings.TrimSpace(words.Cut(in.Model, 80)))
	if errors.Is(err, ErrNotFound) {
		writeError(w, http.StatusNotFound, "this pairing code is unknown, expired or already used; show a new one in the dashboard")
		return
	}
	if err != nil {
		s.fail(w, err)
		return
	}
	install, err := s.store.InstallationID(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	s.store.Audit(r.Context(), nil, &userID, "device", "device.pair", "device", &deviceID, map[string]string{"name": name})
	writeJSON(w, http.StatusCreated, pairDeviceResponse{Token: tok, DeviceID: deviceID, InstallationID: install, Version: s.cfg.Version})
}

func (s *Server) listDevices(w http.ResponseWriter, r *http.Request) {
	if s.denyRestricted(w, r) {
		return
	}
	list, err := s.store.ListDevices(r.Context(), principal(r.Context()).UserID)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

type deviceParams struct {
	DeviceID uuid.UUID `path:"deviceID" json:"-"`
}

func (s *Server) revokeDevice(w http.ResponseWriter, r *http.Request) {
	if s.denyRestricted(w, r) {
		return
	}
	id, err := uuid.Parse(chiParam(r, "deviceID"))
	if err != nil {
		writeError(w, http.StatusNotFound, "device not found")
		return
	}
	p := principal(r.Context())
	name, err := s.store.RevokeDevice(r.Context(), p.UserID, id)
	if err != nil {
		s.fail(w, err)
		return
	}
	s.audit(r, nil, "device.revoke", "device", &id, map[string]string{"name": name})
	go s.forgetPhones(context.Background()) // drop its grant at the relay now, not at the next sweep
	w.WriteHeader(http.StatusNoContent)
}
