package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
)

// ---- Settings → Cloudflare ----------------------------------------------------------------------

type cloudflareStatus struct {
	Connected bool     `json:"connected"`
	Zones     []string `json:"zones"`
	Error     string   `json:"error,omitempty"`
}

func zoneNames(zs []cfZone) []string {
	out := make([]string, len(zs))
	for i, z := range zs {
		out[i] = z.Name
	}
	return out
}

// GET /settings/cloudflare
func (s *Server) getCloudflare(w http.ResponseWriter, r *http.Request) {
	if !s.isInstanceAdmin(r) {
		s.fail(w, errForbidden)
		return
	}
	st := cloudflareStatus{Zones: []string{}}
	c, err := s.cloudflare(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	if c != nil {
		st.Connected = true
		if zs, err := s.cloudflareZones(r.Context(), c); err != nil {
			st.Error = err.Error()
		} else {
			st.Zones = zoneNames(zs)
		}
	}
	writeJSON(w, http.StatusOK, st)
}

// PUT /settings/cloudflare {token}: saved only when the token works and can see at least one zone.
func (s *Server) putCloudflare(w http.ResponseWriter, r *http.Request) {
	if !s.isInstanceAdmin(r) {
		s.fail(w, errForbidden)
		return
	}
	var in cloudflareSettings
	if err := decode(r, &in); err != nil {
		s.fail(w, err)
		return
	}
	in.Token = strings.TrimSpace(in.Token)
	if in.Token == "" {
		writeError(w, http.StatusBadRequest, "paste a Cloudflare API token")
		return
	}
	c := &cfClient{base: s.cfg.CloudflareAPI, token: in.Token, http: s.outbound}
	zs, err := c.zones(r.Context())
	if err != nil {
		writeError(w, http.StatusBadRequest, "Cloudflare did not accept the token: "+strings.TrimPrefix(err.Error(), "Cloudflare: "))
		return
	}
	if len(zs) == 0 {
		writeError(w, http.StatusBadRequest, "the token works but cannot see any domain: give it Zone → Zone → Read and Zone → DNS → Edit for your domains")
		return
	}
	if err := s.saveSealed(r.Context(), settingCloudflare, in); err != nil {
		s.fail(w, err)
		return
	}
	s.cfCache.mu.Lock()
	s.cfCache.token, s.cfCache.zones, s.cfCache.fetched = in.Token, zs, time.Now()
	s.cfCache.mu.Unlock()
	s.audit(r, nil, "settings.cloudflare.save", "settings", nil, map[string]any{"zones": zoneNames(zs)})
	writeJSON(w, http.StatusOK, cloudflareStatus{Connected: true, Zones: zoneNames(zs)})
}

// DELETE /settings/cloudflare. Records already set up stay in Cloudflare; Move Back needs the token.
func (s *Server) deleteCloudflare(w http.ResponseWriter, r *http.Request) {
	if !s.isInstanceAdmin(r) {
		s.fail(w, errForbidden)
		return
	}
	if _, err := s.store.db.Exec(r.Context(), `DELETE FROM settings WHERE key=$1`, settingCloudflare); err != nil {
		s.fail(w, err)
		return
	}
	s.cfCache.mu.Lock()
	s.cfCache.token, s.cfCache.zones = "", nil
	s.cfCache.mu.Unlock()
	s.audit(r, nil, "settings.cloudflare.delete", "settings", nil, nil)
	w.WriteHeader(http.StatusNoContent)
}

// ---- a domain's setup ---------------------------------------------------------------------------

// cfDomainCtx loads a custom domain an owner may set up through Cloudflare, with the client, its
// zone and the records it needs.
type cfDomainCtx struct {
	d       Domain
	project uuid.UUID
	c       *cfClient
	zone    cfZone
	targets []cfRecord
}

var errNoCloudflare = errors.New("Cloudflare is not connected: add an API token in Settings → Cloudflare")

func badRequest(msg string) error { return validationError{errors.New(msg)} }

func (s *Server) cloudflareDomain(r *http.Request) (cfDomainCtx, error) {
	var x cfDomainCtx
	if !s.isInstanceAdmin(r) {
		return x, errForbidden
	}
	id, err := uuidParam(r, "domainID")
	if err != nil {
		return x, err
	}
	if x.d, err = s.store.GetDomain(r.Context(), id); err != nil {
		return x, err
	}
	x, err = s.cloudflareDomainFor(r.Context(), x.d)
	if err != nil {
		return x, err
	}
	// The administrator holds the Cloudflare token, and still changes DNS only for domains of
	// projects they administer (ADR 0042).
	if err := s.authorizeProject(r, x.project, "admin"); err != nil {
		return x, err
	}
	return x, nil
}

// cloudflareDomainFor loads what setting a custom domain up through Cloudflare needs; the caller
// has checked who asks.
func (s *Server) cloudflareDomainFor(ctx context.Context, d Domain) (cfDomainCtx, error) {
	x := cfDomainCtx{d: d}
	sv, err := s.store.GetService(ctx, x.d.ServiceID)
	if err != nil {
		return x, err
	}
	x.project = sv.ProjectID
	if x.d.Kind != "custom" {
		return x, badRequest("only custom domains are set up in Cloudflare")
	}
	if x.c, err = s.cloudflare(ctx); err != nil {
		return x, err
	}
	if x.c == nil {
		return x, badRequest(errNoCloudflare.Error())
	}
	zs, err := s.cloudflareZones(ctx, x.c)
	if err != nil {
		return x, err
	}
	var ok bool
	if x.zone, ok = zoneFor(zs, x.d.Hostname); !ok {
		return x, badRequest(fmt.Sprintf("the Cloudflare token cannot edit a zone that holds %s", x.d.Hostname))
	}
	all, err := s.store.ListDomains(ctx, x.d.ServiceID, x.d.EnvironmentID)
	if err != nil {
		return x, err
	}
	generated := ""
	for _, o := range all {
		if o.Kind == "generated" {
			generated = o.Hostname
			break
		}
	}
	if x.targets, err = s.cfTargets(x.d, generated, s.publicAddrs(ctx)); err != nil {
		return x, badRequest(err.Error())
	}
	return x, nil
}

func (x cfDomainCtx) plan(ctx context.Context) (CloudflarePlan, error) {
	current, err := x.c.addressRecords(ctx, x.zone.ID, x.d.Hostname)
	if err != nil {
		return CloudflarePlan{}, err
	}
	return planCloudflare(x.zone.Name, current, x.targets), nil
}

// GET /domains/{domainID}/cloudflare: what Set Up with Cloudflare would change.
func (s *Server) getDomainCloudflare(w http.ResponseWriter, r *http.Request) {
	x, err := s.cloudflareDomain(r)
	if err != nil {
		s.fail(w, err)
		return
	}
	p, err := x.plan(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

// respondDomain checks the domain again and answers with it, as the domain list shows it.
func (s *Server) respondDomain(w http.ResponseWriter, r *http.Request, d Domain) {
	d, _ = s.checkDomain(r.Context(), d)
	all, _ := s.store.ListDomains(r.Context(), d.ServiceID, d.EnvironmentID)
	all = s.withRecords(r.Context(), all)
	s.withCloudflareZones(r.Context(), all)
	for _, x := range all {
		if x.ID == d.ID {
			x.DNS = d.DNS
			d = x
		}
	}
	writeJSON(w, http.StatusOK, d)
}

// POST /domains/{domainID}/cloudflare {hash}: apply the plan the owner confirmed.
func (s *Server) applyDomainCloudflare(w http.ResponseWriter, r *http.Request) {
	x, err := s.cloudflareDomain(r)
	if err != nil {
		s.fail(w, err)
		return
	}
	var in struct {
		Hash string `json:"hash"`
	}
	if err := decode(r, &in); err != nil {
		s.fail(w, err)
		return
	}
	p, err := x.plan(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	if in.Hash != p.Hash {
		writeError(w, http.StatusConflict, "the records in Cloudflare changed since you reviewed them; review the change again")
		return
	}
	if !p.Done {
		if err := s.applyDomainPlan(r.Context(), &x, p); err != nil {
			s.fail(w, err)
			return
		}
		s.audit(r, &x.project, "domain.cloudflare.apply", "domain", &x.d.ID, map[string]any{"hostname": x.d.Hostname, "changes": p.Changes})
	}
	s.respondDomain(w, r, x.d)
}

// applyDomainPlan carries out a reviewed plan and records the setup with the domain.
func (s *Server) applyDomainPlan(ctx context.Context, x *cfDomainCtx, p CloudflarePlan) error {
	created, previous, err := applyCloudflare(ctx, x.c, x.zone.ID, p)
	if err != nil {
		return fmt.Errorf("nothing was changed: %w", err)
	}
	st := &DomainCloudflare{Zone: x.zone.Name, ZoneID: x.zone.ID, AppliedAt: time.Now().UTC(), Created: created, Previous: previous}
	if x.d.Cloudflare != nil && len(x.d.Cloudflare.Previous) > 0 {
		st.Previous = x.d.Cloudflare.Previous // Move Back goes to how it was before Servera, not in between
	}
	if err := s.store.SaveDomainCloudflare(ctx, x.d.ID, st); err != nil {
		return err
	}
	x.d.Cloudflare = st
	return nil
}

// revertDomain is Move Back for one domain: the records Servera replaced come back.
func (s *Server) revertDomain(ctx context.Context, x *cfDomainCtx) error {
	if x.d.Cloudflare == nil {
		return nil
	}
	if err := revertCloudflare(ctx, x.c, *x.d.Cloudflare); err != nil {
		return err
	}
	if err := s.store.SaveDomainCloudflare(ctx, x.d.ID, nil); err != nil {
		return err
	}
	x.d.Cloudflare = nil
	return nil
}

// POST /domains/{domainID}/cloudflare/revert: Move Back.
func (s *Server) revertDomainCloudflare(w http.ResponseWriter, r *http.Request) {
	x, err := s.cloudflareDomain(r)
	if err != nil {
		s.fail(w, err)
		return
	}
	if x.d.Cloudflare == nil {
		writeError(w, http.StatusConflict, "this domain was not set up through Cloudflare by Servera")
		return
	}
	restored := x.d.Cloudflare.Previous
	if err := s.revertDomain(r.Context(), &x); err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	s.audit(r, &x.project, "domain.cloudflare.revert", "domain", &x.d.ID, map[string]any{"hostname": x.d.Hostname, "restored": restored})
	s.respondDomain(w, r, x.d)
}

// POST /domains/{domainID}/cloudflare/proxy {proxied}: the orange cloud for the records Servera
// created. Turning it on needs a working certificate first, or Cloudflare cannot reach the origin.
func (s *Server) proxyDomainCloudflare(w http.ResponseWriter, r *http.Request) {
	x, err := s.cloudflareDomain(r)
	if err != nil {
		s.fail(w, err)
		return
	}
	var in struct {
		Proxied bool `json:"proxied"`
	}
	if err := decode(r, &in); err != nil {
		s.fail(w, err)
		return
	}
	if x.d.Cloudflare == nil {
		writeError(w, http.StatusConflict, "set the domain up through Cloudflare first")
		return
	}
	if in.Proxied && x.d.DNS.State != DNSLive {
		writeError(w, http.StatusConflict, "turn the proxy on once the domain is Live, so the certificate is in place")
		return
	}
	if err := s.setDomainProxy(r.Context(), &x, in.Proxied); err != nil {
		s.fail(w, err)
		return
	}
	s.audit(r, &x.project, "domain.cloudflare.proxy", "domain", &x.d.ID, map[string]any{"hostname": x.d.Hostname, "proxied": in.Proxied})
	s.respondDomain(w, r, x.d)
}

// setDomainProxy turns Cloudflare's proxy on or off for the records Servera created.
func (s *Server) setDomainProxy(ctx context.Context, x *cfDomainCtx, on bool) error {
	st := *x.d.Cloudflare
	st.Created = append([]cfRecord(nil), st.Created...)
	for i, cr := range st.Created {
		now, err := x.c.record(ctx, st.ZoneID, cr.ID)
		if err != nil {
			return err
		}
		now.Proxied = on
		out, err := x.c.update(ctx, st.ZoneID, now)
		if err != nil {
			return err
		}
		st.Created[i] = out
	}
	if err := s.store.SaveDomainCloudflare(ctx, x.d.ID, &st); err != nil {
		return err
	}
	x.d.Cloudflare = &st
	return nil
}
