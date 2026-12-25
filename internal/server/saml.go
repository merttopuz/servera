package server

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/crewjam/saml"
	"github.com/crewjam/saml/samlsp"

	"github.com/servera-build/servera/internal/netguard"
)

// SAML 2.0 sign-in (ADR 0073): Servera is the service provider; the identity provider is described
// by its metadata. Only responses to Servera's own requests, from the browser that made them, are
// accepted; assertions must be signed.

// samlStateCookie binds a trip to the browser that started it. The identity provider posts the
// response back from its own site, which a SameSite=Lax cookie would not follow: over HTTPS it is
// SameSite=None.
const samlStateCookie = "servera_saml"

// samlPaths are Servera's entity id (its metadata's address) and assertion consumer URL: one pair
// for the installation, known before a provider is saved. Which provider answers is the trip's.
func (s *Server) samlPaths() (metadata, acs string) {
	base := s.publicURL() + "/api/v1/auth/saml"
	return base + "/metadata", base + "/acs"
}

// samlSP is Servera as the service provider for one identity provider.
func (s *Server) samlSP(p SignInProvider) (*saml.ServiceProvider, error) {
	sp := &saml.ServiceProvider{AuthnNameIDFormat: saml.UnspecifiedNameIDFormat}
	meta, acs := s.samlPaths()
	mu, err := url.Parse(meta)
	if err != nil {
		return nil, err
	}
	au, err := url.Parse(acs)
	if err != nil {
		return nil, err
	}
	sp.EntityID, sp.MetadataURL, sp.AcsURL = meta, *mu, *au
	if p.samlMetadata != "" {
		idp, err := samlsp.ParseMetadata([]byte(p.samlMetadata))
		if err != nil {
			return nil, err
		}
		sp.IDPMetadata = idp
	}
	return sp, nil
}

// samlStart sends the browser to the identity provider with a request of Servera's.
func (s *Server) samlStart(w http.ResponseWriter, r *http.Request, p SignInProvider) {
	sp, err := s.samlSP(p)
	if err != nil || sp.IDPMetadata == nil {
		s.ssoFail(w, r, p.Name+" is not set up: its metadata cannot be read.")
		return
	}
	dest := sp.GetSSOBindingLocation(saml.HTTPRedirectBinding)
	if dest == "" {
		s.ssoFail(w, r, p.Name+" offers no way for a browser to sign in (HTTP-Redirect).")
		return
	}
	req, err := sp.MakeAuthenticationRequest(dest, saml.HTTPRedirectBinding, saml.HTTPPostBinding)
	if err != nil {
		s.ssoFail(w, r, "Signing in failed. Try again.")
		return
	}
	state := signIns.start(ssoFlow{provider: p.ID, redirect: localRedirect(r.URL.Query().Get("redirect")), at: time.Now(), samlRequest: req.ID})
	to, err := req.Redirect(state, sp)
	if err != nil {
		s.ssoFail(w, r, "Signing in failed. Try again.")
		return
	}
	c := &http.Cookie{Name: hostCookie(r, samlStateCookie), Value: ssoBinding(state), Path: "/", HttpOnly: true, MaxAge: 600,
		Secure: isHTTPS(r), SameSite: http.SameSiteLaxMode}
	if isHTTPS(r) {
		c.SameSite = http.SameSiteNoneMode
	}
	http.SetCookie(w, c)
	http.Redirect(w, r, to.String(), http.StatusFound)
}

type samlACSRequest struct {
	SAMLResponse string `formData:"SAMLResponse" json:"-"`
	RelayState   string `formData:"RelayState" json:"-"`
}

// samlACS takes the identity provider's response.
func (s *Server) samlACS(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	if err := r.ParseForm(); err != nil {
		s.ssoFail(w, r, "The response could not be read. Start again here.")
		return
	}
	// Artifacts would be resolved by a call to the provider; only posted responses are taken.
	if r.Form.Get("SAMLart") != "" || r.PostForm.Get("SAMLResponse") == "" {
		s.ssoFail(w, r, "The provider did not send a response Servera takes. Start again here.")
		return
	}
	state := r.PostForm.Get("RelayState")
	fl, ok := signIns.take(state)
	c, cerr := r.Cookie(hostCookie(r, samlStateCookie))
	http.SetCookie(w, &http.Cookie{Name: hostCookie(r, samlStateCookie), Path: "/", MaxAge: -1, HttpOnly: true, Secure: isHTTPS(r)})
	if !ok || cerr != nil || subtle.ConstantTimeCompare([]byte(c.Value), []byte(ssoBinding(state))) != 1 || fl.samlRequest == "" {
		// IdP-initiated sign-ins land here too: they cannot be bound to a browser (ADR 0073).
		s.ssoFail(w, r, "The sign-in link expired or was opened in another browser. Start again here.")
		return
	}
	if !s.loginLimiter.allow(networkOf(s.clientIP(r))) {
		s.ssoFail(w, r, "Too many attempts. Try again in a minute.")
		return
	}
	p, err := s.store.SignInProvider(r.Context(), fl.provider)
	if err != nil || p.Kind != "saml" {
		s.ssoFail(w, r, "This way of signing in is no longer offered.")
		return
	}
	sp, err := s.samlSP(p)
	if err != nil || sp.IDPMetadata == nil {
		s.ssoFail(w, r, p.Name+" is not set up: its metadata cannot be read.")
		return
	}
	assertion, err := sp.ParseResponse(r, []string{fl.samlRequest})
	if err != nil {
		var ire *saml.InvalidResponseError
		if errors.As(err, &ire) {
			err = ire.PrivateErr
		}
		s.log.Warn("saml sign-in", "provider", p.Name, "err", err)
		s.ssoFail(w, r, p.Name+" did not confirm who you are. Try again.")
		return
	}
	who, err := samlIdentity(p, assertion)
	if err != nil {
		s.ssoFail(w, r, err.Error())
		return
	}
	s.finishSSO(w, r, p, fl, who)
}

// The attribute names providers use for an address, a name and groups.
var (
	samlEmailAttrs = []string{"email", "mail", "emailaddress", "http://schemas.xmlsoap.org/ws/2005/05/identity/claims/emailaddress",
		"urn:oid:0.9.2342.19200300.100.1.3"}
	samlNameAttrs  = []string{"displayname", "name", "http://schemas.xmlsoap.org/ws/2005/05/identity/claims/name", "urn:oid:2.16.840.1.113730.3.1.241"}
	samlGroupAttrs = []string{"http://schemas.microsoft.com/ws/2008/06/identity/claims/groups", "memberof", "urn:oid:1.3.6.1.4.1.5923.1.5.1.1"}
)

// samlIdentity is who a checked assertion says signed in. The identity provider is the one the
// administrator chose and its assertion is signed, so its address is taken as checked.
func samlIdentity(p SignInProvider, a *saml.Assertion) (ssoIdentity, error) {
	if a.Subject == nil || a.Subject.NameID == nil || strings.TrimSpace(a.Subject.NameID.Value) == "" {
		return ssoIdentity{}, errors.New(p.Name + " did not say who signed in.")
	}
	nameID := strings.TrimSpace(a.Subject.NameID.Value)
	values := func(names []string) []string {
		var out []string
		for _, st := range a.AttributeStatements {
			for _, at := range st.Attributes {
				if slices.ContainsFunc(names, func(n string) bool {
					return strings.EqualFold(at.Name, n) || strings.EqualFold(at.FriendlyName, n)
				}) {
					for _, v := range at.Values {
						if v := strings.TrimSpace(v.Value); v != "" {
							out = append(out, v)
						}
					}
				}
			}
		}
		return out
	}
	id := ssoIdentity{subject: nameID, verified: true}
	if v := values(samlEmailAttrs); len(v) > 0 {
		id.email = v[0]
	} else if strings.Contains(nameID, "@") {
		id.email = nameID
	}
	if v := values(samlNameAttrs); len(v) > 0 {
		id.name = v[0]
	}
	id.groups = values(append([]string{p.groupsClaim()}, samlGroupAttrs...))
	return id, nil
}

// samlMetadataHandler is Servera's own metadata, for identity providers.
func (s *Server) samlMetadataHandler(w http.ResponseWriter, r *http.Request) {
	sp, err := s.samlSP(SignInProvider{}) // its own side needs nothing of a provider's
	if err != nil {
		s.fail(w, err)
		return
	}
	b, err := xml.MarshalIndent(sp.Metadata(), "", "  ")
	if err != nil {
		s.fail(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/samlmetadata+xml")
	_, _ = w.Write(b)
}

// saveSAMLMetadata takes the identity provider's metadata from a URL or as XML, checks that it
// describes an identity provider Servera can use, and keeps it on p.
func (s *Server) saveSAMLMetadata(w http.ResponseWriter, r *http.Request, p *SignInProvider, in saveSignInProviderRequest) bool {
	raw := strings.TrimSpace(in.SAMLMetadata)
	if u := strings.TrimSpace(in.SAMLMetadataURL); u != "" && raw == "" {
		b, err := fetchSAMLMetadata(r.Context(), u)
		if err != nil {
			s.fail(w, validationError{fmt.Errorf("the metadata could not be fetched from %s: %v", u, err)})
			return false
		}
		raw, p.SAMLMetadataURL = string(b), u
	} else if raw != "" {
		p.SAMLMetadataURL = ""
	}
	if raw == "" {
		raw = p.samlMetadata
	}
	if raw == "" {
		s.fail(w, validationError{errors.New("give the identity provider's metadata: its URL, or the XML")})
		return false
	}
	idp, err := samlsp.ParseMetadata([]byte(raw))
	if err != nil {
		s.fail(w, validationError{fmt.Errorf("the metadata is not an identity provider's: %v", err)})
		return false
	}
	sp := &saml.ServiceProvider{IDPMetadata: idp}
	if sp.GetSSOBindingLocation(saml.HTTPRedirectBinding) == "" {
		s.fail(w, validationError{errors.New("the identity provider offers no HTTP-Redirect sign-in, which browsers use")})
		return false
	}
	if !idpHasSigningCert(idp) {
		s.fail(w, validationError{errors.New("the metadata has no signing certificate: Servera takes signed assertions only")})
		return false
	}
	p.samlMetadata = raw
	return true
}

func idpHasSigningCert(idp *saml.EntityDescriptor) bool {
	for _, d := range idp.IDPSSODescriptors {
		for _, k := range d.KeyDescriptors {
			if (k.Use == "" || k.Use == "signing") && len(k.KeyInfo.X509Data.X509Certificates) > 0 {
				return true
			}
		}
	}
	return false
}

// fetchSAMLMetadata reads metadata an administrator pointed at: identity providers often run on the
// organization's own network, so private addresses are allowed here, for an administrator only.
func fetchSAMLMetadata(ctx context.Context, u string) ([]byte, error) {
	pu, err := url.Parse(u)
	if err != nil || (pu.Scheme != "https" && pu.Scheme != "http") || pu.Host == "" {
		return nil, errors.New("not an http(s) address")
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	resp, err := netguard.Client(15*time.Second, true, true).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("it answered %s", resp.Status)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return nil, err
	}
	return bytes.TrimSpace(b), nil
}
