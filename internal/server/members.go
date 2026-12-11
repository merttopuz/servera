package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/tayfunerbilen/servera/internal/ids"
)

// Workspace members and invitations (ADR 0043). An owner or admin invites an email address with a
// role; the invitation is a link (emailed too when SMTP is set up). Opening it makes an account for
// that address, or adds the workspace to the account that has it. A workspace always keeps an owner.

const inviteTTL = 7 * 24 * time.Hour

type Member struct {
	UserID   uuid.UUID `json:"userId"`
	Name     string    `json:"name"`
	Email    string    `json:"email"`
	Role     string    `json:"role"`
	JoinedAt time.Time `json:"joinedAt"`
}

type Invite struct {
	ID          uuid.UUID `json:"id"`
	WorkspaceID uuid.UUID `json:"workspaceId"`
	Email       string    `json:"email"`
	Role        string    `json:"role"`
	InvitedBy   string    `json:"invitedBy,omitempty"`
	CreatedAt   time.Time `json:"createdAt"`
	ExpiresAt   time.Time `json:"expiresAt"`
	state       string    // pending, accepted, revoked or expired
	workspace   string    // the workspace's name, for the invitation page
}

// ---- store ----------------------------------------------------------------------------------

func (s *Store) ListMembers(ctx context.Context, workspaceID uuid.UUID) ([]Member, error) {
	rows, err := s.db.Query(ctx, `SELECT u.id,u.name,u.email,m.role,m.created_at FROM workspace_members m
		JOIN users u ON u.id=m.user_id WHERE m.workspace_id=$1
		ORDER BY array_position(ARRAY['owner','admin','member','viewer'], m.role), lower(u.name), lower(u.email)`, workspaceID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Member, error) {
		var m Member
		return m, r.Scan(&m.UserID, &m.Name, &m.Email, &m.Role, &m.JoinedAt)
	})
}

const inviteCols = `i.id,i.workspace_id,i.email,i.role,coalesce(u.name,u.email,''),i.created_at,i.expires_at,
	CASE WHEN i.accepted_at IS NOT NULL THEN 'accepted' WHEN i.revoked_at IS NOT NULL THEN 'revoked'
	     WHEN i.expires_at <= now() THEN 'expired' ELSE 'pending' END, w.name`

func scanInvite(r pgx.Row) (Invite, error) {
	var i Invite
	err := r.Scan(&i.ID, &i.WorkspaceID, &i.Email, &i.Role, &i.InvitedBy, &i.CreatedAt, &i.ExpiresAt, &i.state, &i.workspace)
	return i, mapErr(err)
}

// ListInvites returns the workspace's pending invitations.
func (s *Store) ListInvites(ctx context.Context, workspaceID uuid.UUID) ([]Invite, error) {
	rows, err := s.db.Query(ctx, `SELECT `+inviteCols+` FROM workspace_invites i JOIN workspaces w ON w.id=i.workspace_id
		LEFT JOIN users u ON u.id=i.invited_by
		WHERE i.workspace_id=$1 AND i.accepted_at IS NULL AND i.revoked_at IS NULL AND i.expires_at > now()
		ORDER BY i.created_at DESC`, workspaceID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Invite, error) { return scanInvite(r) })
}

// CreateInvite makes an invitation; an earlier pending one for the same address is revoked.
func (s *Store) CreateInvite(ctx context.Context, workspaceID uuid.UUID, email, role string, by uuid.UUID, tokenHash []byte) (Invite, error) {
	id := ids.New()
	err := s.tx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE workspace_invites SET revoked_at=now() WHERE workspace_id=$1 AND lower(email)=lower($2)
			AND accepted_at IS NULL AND revoked_at IS NULL`, workspaceID, email); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO workspace_invites (id,workspace_id,email,role,token_hash,invited_by,expires_at)
			VALUES ($1,$2,$3,$4,$5,$6,$7)`, id, workspaceID, email, role, tokenHash, by, time.Now().Add(inviteTTL))
		return err
	})
	if err != nil {
		return Invite{}, mapErr(err)
	}
	return s.inviteWhere(ctx, `i.id=$1`, id)
}

func (s *Store) inviteWhere(ctx context.Context, where string, arg any) (Invite, error) {
	return scanInvite(s.db.QueryRow(ctx, `SELECT `+inviteCols+` FROM workspace_invites i JOIN workspaces w ON w.id=i.workspace_id
		LEFT JOIN users u ON u.id=i.invited_by WHERE w.deleted_at IS NULL AND `+where, arg))
}

func (s *Store) InviteByToken(ctx context.Context, tokenHash []byte) (Invite, error) {
	return s.inviteWhere(ctx, `i.token_hash=$1`, tokenHash)
}

func (s *Store) RevokeInvite(ctx context.Context, workspaceID, id uuid.UUID) error {
	tag, err := s.db.Exec(ctx, `UPDATE workspace_invites SET revoked_at=now() WHERE id=$1 AND workspace_id=$2
		AND accepted_at IS NULL AND revoked_at IS NULL`, id, workspaceID)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

// claimInvite marks a pending invitation accepted by userID and adds the membership, in tx. An
// existing member keeps the higher of their role and the invitation's.
func claimInvite(ctx context.Context, tx pgx.Tx, inviteID, userID uuid.UUID) error {
	var wsID uuid.UUID
	var role string
	err := tx.QueryRow(ctx, `UPDATE workspace_invites SET accepted_at=now(), accepted_by=$2
		WHERE id=$1 AND accepted_at IS NULL AND revoked_at IS NULL AND expires_at > now()
		RETURNING workspace_id, role`, inviteID, userID).Scan(&wsID, &role)
	if errors.Is(err, pgx.ErrNoRows) {
		return conflictError{errors.New("this invitation has been used, revoked or has expired; ask for a new one")}
	}
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO workspace_members (workspace_id,user_id,role) VALUES ($1,$2,$3)
		ON CONFLICT (workspace_id,user_id) DO UPDATE SET role = CASE
			WHEN array_position(ARRAY['viewer','member','admin','owner'], EXCLUDED.role) >
			     array_position(ARRAY['viewer','member','admin','owner'], workspace_members.role)
			THEN EXCLUDED.role ELSE workspace_members.role END`, wsID, userID, role)
	return err
}

func (s *Store) AcceptInvite(ctx context.Context, inviteID, userID uuid.UUID) error {
	return mapErr(s.tx(ctx, func(tx pgx.Tx) error { return claimInvite(ctx, tx, inviteID, userID) }))
}

// CreateInvitedUser makes the account an invitation is for and accepts it, in one transaction.
func (s *Store) CreateInvitedUser(ctx context.Context, inv Invite, name, hash string) (*User, error) {
	u := &User{ID: ids.New(), Email: inv.Email, Name: name, CreatedAt: time.Now()}
	err := s.tx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO users (id,email,name,password_hash,admin) VALUES ($1,$2,$3,$4,false)`,
			u.ID, inv.Email, name, hash); err != nil {
			return err
		}
		return claimInvite(ctx, tx, inv.ID, u.ID)
	})
	if err != nil {
		return nil, mapErr(err)
	}
	return u, nil
}

var errLastOwner = conflictError{errors.New("a workspace keeps at least one owner: make someone else an owner first")}

// SetMemberRole changes a member's role; the workspace's last owner keeps the role.
func (s *Store) SetMemberRole(ctx context.Context, workspaceID, userID uuid.UUID, role string) error {
	return mapErr(s.tx(ctx, func(tx pgx.Tx) error {
		if err := keepAnOwner(ctx, tx, workspaceID, userID, role == "owner"); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `UPDATE workspace_members SET role=$3 WHERE workspace_id=$1 AND user_id=$2`, workspaceID, userID, role)
		if err == nil && tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return err
	}))
}

// RemoveMember takes the user out of the workspace; its last owner stays.
func (s *Store) RemoveMember(ctx context.Context, workspaceID, userID uuid.UUID) error {
	return mapErr(s.tx(ctx, func(tx pgx.Tx) error {
		if err := keepAnOwner(ctx, tx, workspaceID, userID, false); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `DELETE FROM workspace_members WHERE workspace_id=$1 AND user_id=$2`, workspaceID, userID)
		if err == nil && tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return err
	}))
}

// keepAnOwner refuses a change that would leave the workspace without an owner: the user is an
// owner and, unless stillOwner, the only one. The owners are locked so two changes cannot race.
func keepAnOwner(ctx context.Context, tx pgx.Tx, workspaceID, userID uuid.UUID, stillOwner bool) error {
	if stillOwner {
		return nil
	}
	rows, err := tx.Query(ctx, `SELECT user_id FROM workspace_members WHERE workspace_id=$1 AND role='owner' FOR UPDATE`, workspaceID)
	if err != nil {
		return err
	}
	owners, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return err
	}
	if len(owners) == 1 && owners[0] == userID {
		return errLastOwner
	}
	return nil
}

// ---- API ------------------------------------------------------------------------------------

func validRole(role string) bool { _, ok := roleRank[role]; return ok }

// actorRole is the signed-in user's role in the workspace in the URL, at least min.
func (s *Server) actorRole(r *http.Request, min string) (uuid.UUID, string, error) {
	id, err := s.workspaceFromURL(r, min)
	if err != nil {
		return uuid.Nil, "", err
	}
	role, err := s.store.WorkspaceRole(r.Context(), principal(r.Context()).UserID, id)
	return id, role, err
}

func (s *Server) listMembers(w http.ResponseWriter, r *http.Request) {
	id, role, err := s.actorRole(r, "viewer")
	if err != nil {
		s.fail(w, err)
		return
	}
	members, err := s.store.ListMembers(r.Context(), id)
	if err != nil {
		s.fail(w, err)
		return
	}
	invites := []Invite{}
	if can(role, "admin") { // who is invited is the admins' business
		if invites, err = s.store.ListInvites(r.Context(), id); err != nil {
			s.fail(w, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"members": members, "invites": invites})
}

func (s *Server) createInvite(w http.ResponseWriter, r *http.Request) {
	id, role, err := s.actorRole(r, "admin")
	if err != nil {
		s.fail(w, err)
		return
	}
	var in struct {
		Email string `json:"email"`
		Role  string `json:"role"`
	}
	if err := decode(r, &in); err != nil {
		s.fail(w, err)
		return
	}
	in.Email = strings.TrimSpace(in.Email)
	if !emailRe.MatchString(in.Email) || len(in.Email) > 254 {
		writeError(w, http.StatusUnprocessableEntity, "enter a valid email address")
		return
	}
	if !validRole(in.Role) {
		writeError(w, http.StatusUnprocessableEntity, "role must be owner, admin, member or viewer")
		return
	}
	if in.Role == "owner" && role != "owner" {
		s.fail(w, errForbidden) // only an owner makes an owner
		return
	}
	if !s.inviteLimiter.allow(principal(r.Context()).UserID.String()) {
		writeError(w, http.StatusTooManyRequests, "too many invitations this hour; try again later")
		return
	}
	members, err := s.store.ListMembers(r.Context(), id)
	if err != nil {
		s.fail(w, err)
		return
	}
	for _, m := range members {
		if strings.EqualFold(m.Email, in.Email) {
			writeError(w, http.StatusConflict, in.Email+" is already a member of this workspace")
			return
		}
	}
	tok, hash := newToken("")
	inv, err := s.store.CreateInvite(r.Context(), id, in.Email, in.Role, principal(r.Context()).UserID, hash)
	if err != nil {
		s.fail(w, err)
		return
	}
	s.audit(r, nil, "workspace.invite", "workspace", &id, map[string]string{"email": inv.Email, "role": inv.Role})
	emailed, mailErr := s.emailInvite(r.Context(), inv, tok)
	out := map[string]any{"invite": inv, "token": tok, "emailed": emailed}
	if mailErr != nil {
		out["emailError"] = mailErr.Error()
	}
	writeJSON(w, http.StatusCreated, out)
}

// emailInvite sends the invitation when SMTP is set up; without it there is nothing to do.
func (s *Server) emailInvite(ctx context.Context, inv Invite, tok string) (bool, error) {
	var st smtpSettings
	ok, err := s.loadSealed(ctx, settingSMTP, &st)
	if err != nil || !ok {
		return false, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	who := inv.InvitedBy
	if who == "" {
		who = "Someone"
	}
	link := s.publicURL() + "/invite/" + tok
	body := fmt.Sprintf("%s invited you to the %s workspace on Servera, as %s.\n\nOpen this link to join (it works for 7 days and only for %s):\n%s\n",
		who, inv.workspace, article(inv.Role), inv.Email, link)
	if err := sendMail(ctx, st, inv.Email, "[Servera] Join "+inv.workspace, body); err != nil {
		return false, err
	}
	return true, nil
}

func article(role string) string {
	if role == "owner" || role == "admin" {
		return "an " + role
	}
	return "a " + role
}

func (s *Server) revokeInvite(w http.ResponseWriter, r *http.Request) {
	id, _, err := s.actorRole(r, "admin")
	if err != nil {
		s.fail(w, err)
		return
	}
	inviteID, err := uuidParam(r, "inviteID")
	if err != nil {
		s.fail(w, err)
		return
	}
	if err := s.store.RevokeInvite(r.Context(), id, inviteID); err != nil {
		s.fail(w, err)
		return
	}
	s.audit(r, nil, "workspace.invite.revoke", "workspace", &id, map[string]string{"invite": inviteID.String()})
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) setMemberRole(w http.ResponseWriter, r *http.Request) {
	id, role, err := s.actorRole(r, "admin")
	if err != nil {
		s.fail(w, err)
		return
	}
	target, err := uuidParam(r, "userID")
	if err != nil {
		s.fail(w, err)
		return
	}
	var in struct {
		Role string `json:"role"`
	}
	if err := decode(r, &in); err != nil {
		s.fail(w, err)
		return
	}
	if !validRole(in.Role) {
		writeError(w, http.StatusUnprocessableEntity, "role must be owner, admin, member or viewer")
		return
	}
	cur, err := s.store.WorkspaceRole(r.Context(), target, id)
	if err != nil {
		s.fail(w, ErrNotFound)
		return
	}
	// Owners make and unmake owners; an admin manages everyone else.
	if (cur == "owner" || in.Role == "owner") && role != "owner" {
		s.fail(w, errForbidden)
		return
	}
	if err := s.store.SetMemberRole(r.Context(), id, target, in.Role); err != nil {
		s.fail(w, err)
		return
	}
	s.audit(r, nil, "workspace.member.role", "workspace", &id, map[string]string{"user": target.String(), "role": in.Role})
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) removeMember(w http.ResponseWriter, r *http.Request) {
	target, err := uuidParam(r, "userID")
	if err != nil {
		s.fail(w, err)
		return
	}
	self := target == principal(r.Context()).UserID
	min := "admin"
	if self {
		min = "viewer" // anyone may leave
	}
	id, role, err := s.actorRole(r, min)
	if err != nil {
		s.fail(w, err)
		return
	}
	if !self {
		cur, err := s.store.WorkspaceRole(r.Context(), target, id)
		if err != nil {
			s.fail(w, ErrNotFound)
			return
		}
		if cur == "owner" && role != "owner" {
			s.fail(w, errForbidden)
			return
		}
	}
	if err := s.store.RemoveMember(r.Context(), id, target); err != nil {
		s.fail(w, err)
		return
	}
	s.audit(r, nil, "workspace.member.remove", "workspace", &id, map[string]string{"user": target.String()})
	w.WriteHeader(http.StatusNoContent)
}

// ---- the invitation page (public: the link is the credential) -----------------------------------

func (s *Server) inviteFromURL(r *http.Request) (Invite, error) {
	tok := chi.URLParam(r, "token")
	if tok == "" || len(tok) > 100 {
		return Invite{}, ErrNotFound
	}
	return s.store.InviteByToken(r.Context(), hashToken(tok))
}

func (s *Server) getInvite(w http.ResponseWriter, r *http.Request) {
	// No rate limit: the link's secret is 32 random bytes, which no one guesses; accepting, which
	// can make an account, is limited.
	inv, err := s.inviteFromURL(r)
	if err != nil {
		s.fail(w, ErrNotFound)
		return
	}
	_, uerr := s.store.UserByEmail(r.Context(), inv.Email)
	writeJSON(w, http.StatusOK, map[string]any{
		"workspace": inv.workspace, "email": inv.Email, "role": inv.Role, "invitedBy": inv.InvitedBy,
		"state": inv.state, "expiresAt": inv.ExpiresAt, "account": uerr == nil,
	})
}

func (s *Server) acceptInvite(w http.ResponseWriter, r *http.Request) {
	if !s.sameOrigin(r) {
		writeError(w, http.StatusForbidden, "cross-origin request rejected")
		return
	}
	if !s.loginLimiter.allow(s.clientIP(r)) {
		writeError(w, http.StatusTooManyRequests, "too many attempts, try again in a minute")
		return
	}
	inv, err := s.inviteFromURL(r)
	if err != nil {
		s.fail(w, ErrNotFound)
		return
	}
	if inv.state != "pending" {
		writeError(w, http.StatusConflict, "this invitation has been used, revoked or has expired; ask for a new one")
		return
	}
	// Signed in: the account must be the invited address's.
	if p, err := s.authenticate(r); err == nil && p.Kind == "session" {
		u, err := s.store.UserByID(r.Context(), p.UserID)
		if err != nil {
			s.fail(w, err)
			return
		}
		if !strings.EqualFold(u.Email, inv.Email) {
			writeError(w, http.StatusForbidden, "this invitation is for "+inv.Email+"; sign out and open the link again to use that account")
			return
		}
		if err := s.store.AcceptInvite(r.Context(), inv.ID, u.ID); err != nil {
			s.fail(w, err)
			return
		}
		s.store.Audit(r.Context(), &inv.WorkspaceID, &u.ID, "user", "workspace.invite.accept", "workspace", &inv.WorkspaceID, nil)
		writeJSON(w, http.StatusOK, map[string]any{"workspaceId": inv.WorkspaceID})
		return
	}
	if _, err := s.store.UserByEmail(r.Context(), inv.Email); err == nil {
		writeError(w, http.StatusConflict, "an account for "+inv.Email+" exists: sign in to accept")
		return
	}
	var in struct {
		Name     string `json:"name"`
		Password string `json:"password"`
	}
	if err := decode(r, &in); err != nil {
		s.fail(w, err)
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.Name) > 80 {
		writeError(w, http.StatusUnprocessableEntity, "enter your name")
		return
	}
	if len(in.Password) < minPassword {
		writeError(w, http.StatusUnprocessableEntity, fmt.Sprintf("the password needs at least %d characters", minPassword))
		return
	}
	u, err := s.store.CreateInvitedUser(r.Context(), inv, in.Name, hashPassword(in.Password))
	if errors.Is(err, ErrConflict) {
		writeError(w, http.StatusConflict, "an account for "+inv.Email+" exists: sign in to accept")
		return
	}
	if err != nil {
		s.fail(w, err)
		return
	}
	s.store.Audit(r.Context(), &inv.WorkspaceID, &u.ID, "user", "workspace.invite.accept", "workspace", &inv.WorkspaceID, map[string]string{"new": "account"})
	s.startSession(w, r, u.ID)
	writeJSON(w, http.StatusCreated, map[string]any{"workspaceId": inv.WorkspaceID, "user": u})
}
