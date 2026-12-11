package server

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg" // logos
	_ "image/png"
	"io"
	"net/http"
	"strings"

	"github.com/google/uuid"
)

// Workspaces (ADR 0042): the installation's administrator creates one and owns it; its owner or an admin renames
// it; its owner deletes it once it has no projects. A project moves between two workspaces its
// mover administers. The installation's administrator is a separate flag on the user.

func workspaceName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 60 {
		return "", validationError{errors.New("name must be 1-60 characters")}
	}
	return name, nil
}

func (s *Server) createWorkspace(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name string `json:"name"`
		// GitHub accounts the workspace may use (logins, "@token", "*"); none when left out.
		GitHub []string `json:"github"`
	}
	if err := decode(r, &in); err != nil {
		s.fail(w, err)
		return
	}
	p := principal(r.Context())
	if p.Scope.restricted() {
		writeError(w, http.StatusForbidden, "a restricted token cannot create workspaces")
		return
	}
	// A workspace runs containers on the installation's servers: the administrator makes them, and
	// gives them to people as their owners (ADR 0042, amended).
	if !s.isInstanceAdmin(r) {
		writeError(w, http.StatusForbidden, "only the installation's administrator creates workspaces")
		return
	}
	accounts, ok := normalizeGitHubAccounts(in.GitHub)
	if !ok {
		writeError(w, http.StatusUnprocessableEntity, `github accounts are GitHub logins, "@token" or "*"`)
		return
	}
	name, err := workspaceName(in.Name)
	if err != nil {
		s.fail(w, err)
		return
	}
	ws, err := s.store.CreateWorkspace(r.Context(), p.UserID, name)
	if err != nil {
		s.fail(w, err)
		return
	}
	if err := s.store.SetGitHubAccess(r.Context(), ws.ID, accounts); err != nil {
		s.fail(w, err)
		return
	}
	s.audit(r, nil, "workspace.create", "workspace", &ws.ID, map[string]string{"name": ws.Name})
	writeJSON(w, http.StatusCreated, ws)
}

// workspaceFromURL is the workspace in the URL, if the user has at least min on it.
func (s *Server) workspaceFromURL(r *http.Request, min string) (uuid.UUID, error) {
	id, err := uuidParam(r, "workspaceID")
	if err != nil {
		return uuid.Nil, err
	}
	p := principal(r.Context())
	if p.Scope.restricted() {
		return uuid.Nil, errForbidden
	}
	role, err := s.store.WorkspaceRole(r.Context(), p.UserID, id)
	if err != nil {
		return uuid.Nil, ErrNotFound // not a member: as if it did not exist
	}
	if !can(role, min) {
		return uuid.Nil, errForbidden
	}
	return id, nil
}

func (s *Server) renameWorkspace(w http.ResponseWriter, r *http.Request) {
	id, err := s.workspaceFromURL(r, "admin")
	if err != nil {
		s.fail(w, err)
		return
	}
	var in struct {
		Name string `json:"name"`
	}
	if err := decode(r, &in); err != nil {
		s.fail(w, err)
		return
	}
	name, err := workspaceName(in.Name)
	if err != nil {
		s.fail(w, err)
		return
	}
	if err := s.store.RenameWorkspace(r.Context(), id, name); err != nil {
		s.fail(w, err)
		return
	}
	s.audit(r, nil, "workspace.rename", "workspace", &id, map[string]string{"name": name})
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) deleteWorkspace(w http.ResponseWriter, r *http.Request) {
	id, err := s.workspaceFromURL(r, "owner")
	if err != nil {
		s.fail(w, err)
		return
	}
	wss, err := s.store.UserWorkspaces(r.Context(), principal(r.Context()).UserID)
	if err != nil {
		s.fail(w, err)
		return
	}
	if len(wss) <= 1 {
		s.fail(w, conflictError{errors.New("this is your only workspace: create another before deleting it")})
		return
	}
	if err := s.store.DeleteWorkspace(r.Context(), id); err != nil {
		s.fail(w, err)
		return
	}
	s.audit(r, nil, "workspace.delete", "workspace", &id, nil)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) moveProject(w http.ResponseWriter, r *http.Request) {
	p, err := s.projectFromURL(r, "admin")
	if err != nil {
		s.fail(w, err)
		return
	}
	var in struct {
		WorkspaceID uuid.UUID `json:"workspaceId"`
	}
	if err := decode(r, &in); err != nil {
		s.fail(w, err)
		return
	}
	pr := principal(r.Context())
	if pr.Scope.restricted() {
		s.fail(w, errForbidden)
		return
	}
	if in.WorkspaceID == p.WorkspaceID {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	role, err := s.store.WorkspaceRole(r.Context(), pr.UserID, in.WorkspaceID)
	if err != nil {
		s.fail(w, ErrNotFound)
		return
	}
	if !can(role, "admin") {
		s.fail(w, errForbidden)
		return
	}
	if err := s.store.MoveProject(r.Context(), p.ID, in.WorkspaceID); err != nil {
		s.fail(w, err)
		return
	}
	from := p.WorkspaceID
	s.audit(r, &p.ID, "project.move", "project", &p.ID, map[string]string{"from": from.String(), "to": in.WorkspaceID.String()})
	w.WriteHeader(http.StatusNoContent)
}

// maxLogoBytes bounds a workspace logo: the dashboard uploads a 256×256 PNG, far below it.
const maxLogoBytes = 256 << 10

// checkLogo accepts a square PNG or JPEG image and returns its content type. Never SVG, which can
// carry script; the type comes from the bytes, not from what the client says. The dashboard crops
// any image to a 256×256 PNG before uploading it.
func checkLogo(data []byte) (string, error) {
	ct := http.DetectContentType(data)
	switch ct {
	case "image/png", "image/jpeg":
		cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
		if err != nil {
			return "", validationError{errors.New("the image could not be read")}
		}
		if cfg.Width != cfg.Height || cfg.Width < 16 || cfg.Width > 1024 {
			return "", validationError{fmt.Errorf("the logo must be square, 16 to 1024 pixels a side (this one is %d×%d)", cfg.Width, cfg.Height)}
		}
		// The whole image, once its size is known to be small: a broken file is refused here.
		if _, _, err := image.Decode(bytes.NewReader(data)); err != nil {
			return "", validationError{errors.New("the image could not be read")}
		}
	default:
		return "", validationError{errors.New("the logo must be a PNG or JPEG image")}
	}
	return ct, nil
}

func (s *Server) workspaceLogo(w http.ResponseWriter, r *http.Request) {
	id, err := s.workspaceFromURL(r, "viewer")
	if err != nil {
		s.fail(w, err)
		return
	}
	data, ct, err := s.store.WorkspaceLogo(r.Context(), id)
	if err != nil {
		s.fail(w, err)
		return
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'")
	// Its address changes with every upload (?v=), so a copy never goes stale.
	w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	_, _ = w.Write(data)
}

func (s *Server) setWorkspaceLogo(w http.ResponseWriter, r *http.Request) {
	id, err := s.workspaceFromURL(r, "admin")
	if err != nil {
		s.fail(w, err)
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxLogoBytes+1))
	if err != nil || len(data) > maxLogoBytes {
		writeError(w, http.StatusRequestEntityTooLarge, "the logo must be at most 256 KiB")
		return
	}
	ct, err := checkLogo(data)
	if err != nil {
		s.fail(w, err)
		return
	}
	if err := s.store.SetWorkspaceLogo(r.Context(), id, data, ct); err != nil {
		s.fail(w, err)
		return
	}
	s.audit(r, nil, "workspace.logo", "workspace", &id, nil)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) deleteWorkspaceLogo(w http.ResponseWriter, r *http.Request) {
	id, err := s.workspaceFromURL(r, "admin")
	if err != nil {
		s.fail(w, err)
		return
	}
	if err := s.store.SetWorkspaceLogo(r.Context(), id, nil, ""); err != nil {
		s.fail(w, err)
		return
	}
	s.audit(r, nil, "workspace.logo.delete", "workspace", &id, nil)
	w.WriteHeader(http.StatusNoContent)
}
