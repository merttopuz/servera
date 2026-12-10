package server

import (
	"errors"
	"net/http"
	"slices"
)

// ReferenceScope is one service's variables, by name only, as ${{Name.KEY}} reaches them: its own
// and the ones Servera provides it. Values stay on the server.
type ReferenceScope struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Slug       string   `json:"slug"`
	Kind       string   `json:"kind"`
	Template   string   `json:"template"`
	Icon       string   `json:"icon"`
	SourceType string   `json:"sourceType"`
	Own        []string `json:"own"`
	Provided   []string `json:"provided"`
}

// GET /projects/{projectID}/references?environment=: every variable a value in this environment can
// reference, for the dashboard's autocomplete: the shared variables and, per service, its own and
// provided ones. Names only.
func (s *Server) listReferences(w http.ResponseWriter, r *http.Request) {
	p, err := s.projectFromURL(r, "member")
	if err != nil {
		s.fail(w, err)
		return
	}
	envID, err := envQuery(r)
	if err != nil {
		s.fail(w, err)
		return
	}
	if env, err := s.store.GetEnvironment(r.Context(), envID); err != nil || env.ProjectID != p.ID {
		s.fail(w, ErrNotFound)
		return
	}
	resolve, err := s.envResolver(r.Context(), p.ID, envID)
	if err != nil {
		s.fail(w, err)
		return
	}
	all, err := s.store.ListVariables(r.Context(), envID, nil, true)
	if err != nil {
		s.fail(w, err)
		return
	}
	shared := map[string]bool{}
	own := map[string]map[string]bool{}
	for _, v := range all {
		if v.ServiceID == nil {
			shared[v.Key] = true
			continue
		}
		id := v.ServiceID.String()
		if own[id] == nil {
			own[id] = map[string]bool{}
		}
		own[id][v.Key] = true
	}
	svcs, err := s.store.ListServices(r.Context(), p.ID)
	if err != nil {
		s.fail(w, err)
		return
	}
	scopes := []ReferenceScope{}
	for _, sv := range svcs {
		inst, err := s.store.GetInstance(r.Context(), sv.ID, envID)
		if errors.Is(err, ErrNotFound) {
			continue // not in this environment
		} else if err != nil {
			s.fail(w, err)
			return
		}
		env, _ := resolve(sv.ID, nil)
		sc := ReferenceScope{ID: sv.ID.String(), Name: sv.Name, Slug: sv.Slug, Kind: sv.Kind, Template: sv.Template, Icon: sv.Icon,
			SourceType: string(inst.Config.Source.Type), Own: []string{}, Provided: []string{}}
		for k := range env {
			switch {
			case own[sv.ID.String()][k]:
				sc.Own = append(sc.Own, k)
			case !shared[k]: // a shared variable is not the service's: ${{shared.K}} reaches it
				sc.Provided = append(sc.Provided, k)
			}
		}
		slices.Sort(sc.Own)
		slices.Sort(sc.Provided)
		scopes = append(scopes, sc)
	}
	sharedKeys := []string{}
	for k := range shared {
		sharedKeys = append(sharedKeys, k)
	}
	slices.Sort(sharedKeys)
	writeJSON(w, http.StatusOK, map[string]any{"shared": sharedKeys, "services": scopes})
}
