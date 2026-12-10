package api

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"

	"github.com/koreesmith/dapper/backend/internal/ldapclient"
	"github.com/koreesmith/dapper/backend/internal/passkeys"
	"github.com/koreesmith/dapper/backend/internal/session"
)

// Passkeys let a person sign in with a fingerprint, face, screen lock or security key instead of a password. Dapper
// checks the passkey itself (a maintained WebAuthn library does the cryptography) and then opens the same kind of
// session a password does. Passkeys are kept in Dapper's data directory, never in the LDAP directory, and belong to a
// person by the directory's own stable id for their entry (entryUUID).
//
// The address the passkeys are tied to comes from Dapper's configured web address (the one on the Email page), never
// from the request, so a request that claims another address can't be used to register or use a passkey elsewhere.

const (
	pkCookie     = "dapper_pk"
	pkChallengeT = 5 * time.Minute
	pkMaxLive    = 2000 // challenges kept at once, so unauthenticated requests can't fill memory
	pkMaxPerIP   = 20   // challenges one address can have waiting at once
	pkBody       = 64 << 10
)

// pkPerson is what the passkey code needs to know about a person.
type pkPerson struct {
	UUID, DN, Username, Name string
	Locked                   bool // the directory's password policy has locked or suspended the account
}

var uuidRE = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

func normUUID(v string) string { return strings.ToLower(strings.TrimSpace(v)) }

// pkUser is a person as the WebAuthn library sees them.
type pkUser struct {
	p     pkPerson
	creds []webauthn.Credential
}

func (u *pkUser) WebAuthnID() []byte { return []byte(u.p.UUID) }
func (u *pkUser) WebAuthnName() string {
	if u.p.Username != "" {
		return u.p.Username
	}
	return u.p.DN
}
func (u *pkUser) WebAuthnDisplayName() string {
	if u.p.Name != "" {
		return u.p.Name
	}
	return u.WebAuthnName()
}
func (u *pkUser) WebAuthnCredentials() []webauthn.Credential { return u.creds }

// ---- challenges: single use, short lived, tied to the browser that asked ----

type pkChallenge struct {
	kind    string // "login" or "register"
	sd      webauthn.SessionData
	dir     string
	person  string // register: the person's id
	name    string // register: what they called it
	session string // register: the session that asked
	ip      string
	expires time.Time
}

type pkChallenges struct {
	mu sync.Mutex
	m  map[string]*pkChallenge
}

func (c *pkChallenges) prune(now time.Time) {
	for k, v := range c.m {
		if !now.Before(v.expires) {
			delete(c.m, k)
		}
	}
}

// put keeps a challenge and returns its token. A browser address that already has pkMaxPerIP waiting loses its oldest.
func (c *pkChallenges) put(ch *pkChallenge) (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	tok := hex.EncodeToString(b)
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	c.prune(now)
	ch.expires = now.Add(pkChallengeT)
	n, oldest, oldestAt := 0, "", now.Add(time.Hour)
	for k, v := range c.m {
		if v.ip == ch.ip {
			n++
			if v.expires.Before(oldestAt) {
				oldest, oldestAt = k, v.expires
			}
		}
	}
	if n >= pkMaxPerIP {
		delete(c.m, oldest)
	}
	if len(c.m) >= pkMaxLive {
		return "", errors.New("too many sign-ins in progress")
	}
	c.m[tok] = ch
	return tok, nil
}

// take returns the challenge for a token and forgets it, whether or not it is the right kind: a token works once.
func (c *pkChallenges) take(tok, kind string) (*pkChallenge, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	ch, ok := c.m[tok]
	if !ok {
		return nil, false
	}
	delete(c.m, tok)
	if ch.kind != kind || !time.Now().Before(ch.expires) {
		return nil, false
	}
	return ch, true
}

func (c *core) passkeys() (*passkeys.Store, *pkChallenges, error) {
	c.pkOnce.Do(func() {
		if c.pk == nil {
			st, err := passkeys.Open(c.store.Get().DataDir)
			if err != nil {
				c.pkErr = err
				log.Printf("passkeys: %v", err)
				return
			}
			c.pk = st
		}
		c.pkChal = &pkChallenges{m: map[string]*pkChallenge{}}
	})
	return c.pk, c.pkChal, c.pkErr
}

// relyingParty is the WebAuthn library set up for Dapper's configured web address. The reason is plain words for why
// passkeys can't be used, or "".
func (s *Server) relyingParty() (*webauthn.WebAuthn, string) {
	raw := strings.TrimSpace(s.c().Mail.PublicURL)
	if raw == "" {
		return nil, "An administrator needs to set Dapper's web address (on the Email page) before passkeys can be used."
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" {
		return nil, "Dapper's web address isn't a usable address, so passkeys can't be used."
	}
	if net.ParseIP(u.Hostname()) != nil {
		return nil, "Passkeys need Dapper to be reached by a name such as dapper.example.org, not by a number."
	}
	wa, err := webauthn.New(&webauthn.Config{
		RPDisplayName: siteName(s.c().Mail), RPID: u.Hostname(), RPOrigins: []string{u.Scheme + "://" + u.Host},
	})
	if err != nil {
		log.Printf("passkeys: %v", err)
		return nil, "Dapper's web address can't be used for passkeys."
	}
	return wa, ""
}

// decodeJSON reads a small JSON request body.
func decodeJSON(w http.ResponseWriter, r *http.Request, v any) error {
	return json.NewDecoder(http.MaxBytesReader(w, r.Body, pkBody)).Decode(v)
}

// passwordMatches checks a password with a fresh bind as the person. An empty password never matches: a bind with
// no password is an anonymous bind, which many servers accept.
func (s *Server) passwordMatches(dn, password string) (bool, error) {
	if password == "" {
		return false, nil
	}
	if s.pwCheck != nil {
		return s.pwCheck(dn, password)
	}
	probe, err := ldapclient.Dial(s.server())
	if err != nil {
		return false, err
	}
	defer probe.Close()
	if err := probe.Bind(dn, password); err != nil {
		if errors.Is(err, ldapclient.ErrInvalidCredentials) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

// ---- finding people ----

func (s *Server) pkPersonByDN(dn string) (pkPerson, error) {
	if s.pkByDN != nil {
		return s.pkByDN(s, dn)
	}
	svc, err := s.svc()
	if err != nil {
		return pkPerson{}, err
	}
	defer svc.Close()
	e, err := svc.GetAttrs(dn, []string{"uid", "cn", "displayName", "entryUUID", "pwdAccountLockedTime"})
	if err != nil {
		return pkPerson{}, err
	}
	return personOf(e), nil
}

func (s *Server) pkPersonByUUID(uuid string) (pkPerson, error) {
	if s.pkByUUID != nil {
		return s.pkByUUID(s, uuid)
	}
	if !uuidRE.MatchString(uuid) {
		return pkPerson{}, errors.New("not an id")
	}
	svc, err := s.svc()
	if err != nil {
		return pkPerson{}, err
	}
	defer svc.Close()
	es, err := svc.SearchAttrs(s.c().Users.BaseDN, "(entryUUID="+ldapEscape(uuid)+")",
		[]string{"uid", "cn", "displayName", "entryUUID", "pwdAccountLockedTime"}, 2)
	if err != nil || len(es) != 1 {
		return pkPerson{}, errors.New("no such person")
	}
	return personOf(&es[0]), nil
}

func personOf(e *ldapclient.Entry) pkPerson {
	p := pkPerson{DN: e.DN, UUID: normUUID(first(e.Values("entryUUID"))), Username: first(e.Values("uid")),
		Name: first(e.Values("displayName")), Locked: len(e.Values("pwdAccountLockedTime")) > 0}
	if p.Name == "" {
		p.Name = first(e.Values("cn"))
	}
	return p
}

// accessOfPerson is accessOf with its own service connection.
func (s *Server) accessOfPerson(sc *Server, dirID, dn string) (isAdmin, isServer bool, err error) {
	if s.pkAccess != nil {
		return s.pkAccess(sc, dn)
	}
	svc, err := sc.svc()
	if err != nil {
		return false, false, err
	}
	defer svc.Close()
	return s.accessOf(svc, sc, dirID, dn)
}

// ---- public: is it available, sign in ----

func (s *Server) passkeyStatus(w http.ResponseWriter, _ *http.Request) {
	_, reason := s.relyingParty()
	if _, _, err := s.passkeys(); err != nil && reason == "" {
		reason = "Dapper couldn't read its saved passkeys, so passkeys can't be used right now."
	}
	writeJSON(w, map[string]any{"available": reason == "", "reason": reason, "origin": originOf(s.c().Mail.PublicURL)})
}

func originOf(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return ""
	}
	return u.Scheme + "://" + u.Host
}

func (s *Server) setPkCookie(w http.ResponseWriter, r *http.Request, tok string, maxAge int) {
	http.SetCookie(w, &http.Cookie{Name: pkCookie, Value: tok, Path: "/api/", HttpOnly: true, SameSite: http.SameSiteStrictMode,
		Secure: s.secureCookie(r), MaxAge: maxAge})
}

const passkeyRefused = "That passkey couldn't be used to sign in. Try again, or use your password."

func (s *Server) passkeyLoginBegin(w http.ResponseWriter, r *http.Request) {
	var in struct{ Directory string }
	if err := decodeJSON(w, r, &in); err != nil {
		fail(w, http.StatusBadRequest, "Invalid request.")
		return
	}
	if !s.store.Configured() {
		fail(w, http.StatusServiceUnavailable, "Dapper hasn't been set up yet.")
		return
	}
	wa, reason := s.relyingParty()
	_, chal, perr := s.passkeys()
	if reason == "" && perr != nil {
		reason = "Dapper couldn't read its saved passkeys."
	}
	if reason != "" {
		fail(w, http.StatusConflict, reason)
		return
	}
	dirID, found := s.store.ResolveDirectory(in.Directory)
	if !found {
		fail(w, http.StatusUnauthorized, passkeyRefused)
		return
	}
	options, sd, err := wa.BeginDiscoverableLogin(webauthn.WithUserVerification(protocol.VerificationRequired))
	if err != nil {
		log.Printf("passkeys: begin sign-in: %v", err)
		fail(w, http.StatusInternalServerError, "Couldn't start the sign-in.")
		return
	}
	tok, err := chal.put(&pkChallenge{kind: "login", sd: *sd, dir: dirID, ip: clientIP(r)})
	if err != nil {
		fail(w, http.StatusTooManyRequests, "Too many sign-ins are in progress. Try again in a moment.")
		return
	}
	s.setPkCookie(w, r, tok, int(pkChallengeT.Seconds()))
	writeJSON(w, options)
}

func (s *Server) passkeyLoginFinish(w http.ResponseWriter, r *http.Request) {
	store, chal, perr := s.passkeys()
	ck, cerr := r.Cookie(pkCookie)
	s.setPkCookie(w, r, "", -1) // a challenge is answered once, whatever happens
	if perr != nil || cerr != nil {
		fail(w, http.StatusBadRequest, "That sign-in took too long or was already used. Try again.")
		return
	}
	ch, ok := chal.take(ck.Value, "login")
	if !ok {
		fail(w, http.StatusBadRequest, "That sign-in took too long or was already used. Try again.")
		return
	}
	dirID := ch.dir
	ip := clientIP(r)
	ipKey := "ip:" + ip
	if s.limit.blocked(ipKey) {
		auditIn(dirID, nil, "login.blocked", "passkey", "ip", ip)
		w.Header().Set("Retry-After", "600")
		fail(w, http.StatusTooManyRequests, "Too many failed sign-in attempts. Wait a few minutes and try again.")
		return
	}
	sc := s.scope(dirID)
	refuse := func(why string, who string) {
		s.limit.fail(ipKey)
		auditIn(dirID, nil, "login.failed", who, "ip", ip, "via", "passkey", "why", why)
		fail(w, http.StatusUnauthorized, passkeyRefused)
	}
	wa, reason := sc.relyingParty()
	if reason != "" {
		fail(w, http.StatusConflict, reason)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, pkBody)
	var person pkPerson
	handler := func(rawID, userHandle []byte) (webauthn.User, error) {
		owner, _, found := store.Find(dirID, rawID)
		uuid := normUUID(string(userHandle))
		if !found || owner != uuid {
			return nil, errors.New("unknown passkey")
		}
		p, err := sc.pkPersonByUUID(uuid)
		if err != nil || p.UUID != uuid {
			return nil, errors.New("no such person")
		}
		person = p
		return &pkUser{p: p, creds: store.Credentials(dirID, uuid)}, nil
	}
	_, cred, err := wa.FinishPasskeyLogin(handler, ch.sd, r)
	if err != nil {
		why := err.Error()
		if len(why) > 120 {
			why = why[:120]
		}
		refuse("not accepted: "+why, "passkey")
		return
	}
	if cred.Authenticator.CloneWarning {
		// The authenticator's counter went backwards or stood still: a copy of the passkey may exist.
		s.limit.fail(ipKey)
		auditIn(dirID, nil, "login.passkey.clone", person.DN, "ip", ip)
		fail(w, http.StatusUnauthorized, "That passkey was refused because it may have been copied. Use your password, and ask an administrator to remove the passkey.")
		return
	}
	if person.Locked || sc.isSuspendedDN(person.DN) {
		refuse("account suspended or locked", person.DN)
		return
	}
	isAdmin, isServer, err := s.accessOfPerson(sc, dirID, person.DN)
	if err != nil {
		log.Printf("passkeys: sign-in: access check: %v", err)
		fail(w, http.StatusBadGateway, "Could not determine your access level. Contact your administrator.")
		return
	}
	if err := store.Used(dirID, person.UUID, *cred, time.Now()); err != nil {
		log.Printf("passkeys: couldn't save the passkey's counter: %v", err)
	}
	s.limit.reset(ipKey)
	s.openSession(w, r, sc, dirID, person.DN, isAdmin, isServer, nil, "passkey")
}

// ---- signed in: add, list, remove ----

type passkeyView struct {
	ID       string     `json:"id"`
	Name     string     `json:"name"`
	Created  time.Time  `json:"created"`
	LastUsed *time.Time `json:"lastUsed,omitempty"`
}

func viewOf(list []passkeys.Passkey) []passkeyView {
	out := []passkeyView{}
	for _, p := range list {
		v := passkeyView{ID: p.ID, Name: p.Name, Created: p.Created}
		if !p.LastUsed.IsZero() {
			t := p.LastUsed
			v.LastUsed = &t
		}
		out = append(out, v)
	}
	return out
}

// ownPerson is the signed-in person as the passkey code sees them, refusing a directory that gives no stable id.
func (s *Server) ownPerson(w http.ResponseWriter, sess *session.Session) (pkPerson, bool) {
	p, err := s.pkPersonByDN(sess.DN)
	if err != nil {
		failLDAP(w, err)
		return p, false
	}
	if !uuidRE.MatchString(p.UUID) {
		fail(w, http.StatusConflict, "This directory doesn't give people an id that stays the same, so passkeys can't be used with it.")
		return p, false
	}
	return p, true
}

func (s *Server) passkeysList(w http.ResponseWriter, _ *http.Request, sess *session.Session) {
	store, _, perr := s.passkeys()
	_, reason := s.relyingParty()
	if reason == "" && perr != nil {
		reason = "Dapper couldn't read its saved passkeys."
	}
	out := map[string]any{"available": reason == "", "reason": reason, "max": passkeys.MaxPerPerson, "origin": originOf(s.c().Mail.PublicURL), "passkeys": []passkeyView{}}
	if perr == nil {
		if p, err := s.pkPersonByDN(sess.DN); err == nil && uuidRE.MatchString(p.UUID) {
			out["passkeys"] = viewOf(store.List(s.c().Dir, p.UUID))
		} else if err == nil && reason == "" {
			out["available"], out["reason"] = false, "This directory doesn't give people an id that stays the same, so passkeys can't be used with it."
		}
	}
	writeJSON(w, out)
}

// validPasskeyName cleans what a person called a passkey.
func validPasskeyName(n string) (string, bool) {
	n = strings.TrimSpace(n)
	if n == "" {
		return "My passkey", true
	}
	if len([]rune(n)) > 60 {
		return "", false
	}
	for _, r := range n {
		if unicode.IsControl(r) {
			return "", false
		}
	}
	return n, true
}

func (s *Server) passkeyAddBegin(w http.ResponseWriter, r *http.Request, sess *session.Session) {
	var in struct{ Password, Name string }
	if err := decodeJSON(w, r, &in); err != nil {
		fail(w, http.StatusBadRequest, "Invalid request.")
		return
	}
	store, chal, perr := s.passkeys()
	wa, reason := s.relyingParty()
	if reason == "" && perr != nil {
		reason = "Dapper couldn't read its saved passkeys."
	}
	if reason != "" {
		fail(w, http.StatusConflict, reason)
		return
	}
	name, ok := validPasskeyName(in.Name)
	if !ok {
		fail(w, http.StatusBadRequest, "Give the passkey a short name, such as “Work laptop” (up to 60 characters).")
		return
	}
	person, ok := s.ownPerson(w, sess)
	if !ok {
		return
	}
	if store.Count(s.c().Dir, person.UUID) >= passkeys.MaxPerPerson {
		fail(w, http.StatusConflict, fmt.Sprintf("You already have %d passkeys, the most there can be. Remove one first.", passkeys.MaxPerPerson))
		return
	}
	// Adding a way to sign in asks for the password again, so a session left open on a shared screen can't be used
	// to add one. Wrong guesses count against the same limit as changing the password.
	key := "pw:" + strings.ToLower(sess.DN)
	if s.limit.blocked(key) {
		fail(w, http.StatusTooManyRequests, "Too many incorrect attempts. Wait a few minutes and try again.")
		return
	}
	right, err := s.passwordMatches(sess.DN, in.Password)
	if err != nil {
		fail(w, http.StatusBadGateway, "The directory server is unavailable. Try again shortly.")
		return
	}
	if !right {
		s.limit.fail(key)
		fail(w, http.StatusBadRequest, "That password isn't right.")
		return
	}
	s.limit.reset(key)
	user := &pkUser{p: person, creds: store.Credentials(s.c().Dir, person.UUID)}
	var exclude []protocol.CredentialDescriptor
	for _, c := range user.creds {
		exclude = append(exclude, c.Descriptor())
	}
	yes := true
	options, sd, err := wa.BeginRegistration(user,
		webauthn.WithAuthenticatorSelection(protocol.AuthenticatorSelection{
			RequireResidentKey: &yes, ResidentKey: protocol.ResidentKeyRequirementRequired, UserVerification: protocol.VerificationRequired,
		}),
		webauthn.WithExclusions(exclude),
		webauthn.WithConveyancePreference(protocol.PreferNoAttestation))
	if err != nil {
		log.Printf("passkeys: begin registration: %v", err)
		fail(w, http.StatusInternalServerError, "Couldn't start adding the passkey.")
		return
	}
	tok, err := chal.put(&pkChallenge{kind: "register", sd: *sd, dir: s.c().Dir, person: person.UUID, name: name, session: sess.ID, ip: clientIP(r)})
	if err != nil {
		fail(w, http.StatusTooManyRequests, "Too many are in progress. Try again in a moment.")
		return
	}
	s.setPkCookie(w, r, tok, int(pkChallengeT.Seconds()))
	writeJSON(w, options)
}

func (s *Server) passkeyAddFinish(w http.ResponseWriter, r *http.Request, sess *session.Session) {
	store, chal, perr := s.passkeys()
	ck, cerr := r.Cookie(pkCookie)
	s.setPkCookie(w, r, "", -1)
	if perr != nil || cerr != nil {
		fail(w, http.StatusBadRequest, "That took too long or was already used. Start again.")
		return
	}
	ch, ok := chal.take(ck.Value, "register")
	if !ok || ch.session != sess.ID || ch.dir != s.c().Dir {
		fail(w, http.StatusBadRequest, "That took too long or was already used. Start again.")
		return
	}
	wa, reason := s.relyingParty()
	if reason != "" {
		fail(w, http.StatusConflict, reason)
		return
	}
	person, ok := s.ownPerson(w, sess)
	if !ok {
		return
	}
	if person.UUID != ch.person { // the account behind the session is not the one that asked
		fail(w, http.StatusBadRequest, "That took too long or was already used. Start again.")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, pkBody)
	cred, err := wa.FinishRegistration(&pkUser{p: person, creds: store.Credentials(ch.dir, person.UUID)}, ch.sd, r)
	if err != nil {
		log.Printf("passkeys: registration refused: %v", err)
		fail(w, http.StatusBadRequest, "The passkey couldn't be added. Check that you are using the same address you normally use for Dapper, and try again.")
		return
	}
	if err := store.Add(ch.dir, person.UUID, ch.name, *cred, time.Now()); err != nil {
		if errors.Is(err, passkeys.ErrTooMany) {
			fail(w, http.StatusConflict, "You already have the most passkeys there can be. Remove one first.")
			return
		}
		log.Printf("passkeys: couldn't save: %v", err)
		fail(w, http.StatusInternalServerError, "The passkey couldn't be saved.")
		return
	}
	auditIn(ch.dir, sess, "passkey.added", sess.DN, "name", ch.name)
	writeJSON(w, map[string]any{"passkeys": viewOf(store.List(ch.dir, person.UUID))})
}

func (s *Server) passkeyRemove(w http.ResponseWriter, r *http.Request, sess *session.Session) {
	store, _, perr := s.passkeys()
	if perr != nil {
		fail(w, http.StatusConflict, "Dapper couldn't read its saved passkeys.")
		return
	}
	person, ok := s.ownPerson(w, sess)
	if !ok {
		return
	}
	id := r.URL.Query().Get("id")
	removed, err := store.Remove(s.c().Dir, person.UUID, id)
	if err != nil {
		log.Printf("passkeys: couldn't save: %v", err)
		fail(w, http.StatusInternalServerError, "The passkey couldn't be removed.")
		return
	}
	if !removed {
		fail(w, http.StatusNotFound, "That passkey is already gone.")
		return
	}
	auditIn(s.c().Dir, sess, "passkey.removed", sess.DN)
	writeJSON(w, map[string]any{"passkeys": viewOf(store.List(s.c().Dir, person.UUID))})
}

// ---- administrators ----

func (s *Server) passkeysAdminGet(w http.ResponseWriter, r *http.Request, _ *session.Session) {
	dn := r.URL.Query().Get("dn")
	if !s.inDirectory(dn) {
		outsideDirectory(w)
		return
	}
	store, _, perr := s.passkeys()
	if perr != nil {
		writeJSON(w, map[string]any{"count": 0})
		return
	}
	n := 0
	if p, err := s.pkPersonByDN(dn); err == nil && uuidRE.MatchString(p.UUID) {
		n = store.Count(s.c().Dir, p.UUID)
	}
	writeJSON(w, map[string]any{"count": n})
}

func (s *Server) passkeysAdminRemoveAll(w http.ResponseWriter, r *http.Request, sess *session.Session) {
	dn := r.URL.Query().Get("dn")
	if !s.inDirectory(dn) {
		outsideDirectory(w)
		return
	}
	store, _, perr := s.passkeys()
	if perr != nil {
		fail(w, http.StatusConflict, "Dapper couldn't read its saved passkeys.")
		return
	}
	p, err := s.pkPersonByDN(dn)
	if err != nil {
		failLDAP(w, err)
		return
	}
	n := 0
	if uuidRE.MatchString(p.UUID) {
		if n, err = store.RemoveAll(s.c().Dir, p.UUID); err != nil {
			log.Printf("passkeys: couldn't save: %v", err)
			fail(w, http.StatusInternalServerError, "The passkeys couldn't be removed.")
			return
		}
	}
	auditIn(s.c().Dir, sess, "passkey.removed-all", dn, "count", fmt.Sprint(n))
	writeJSON(w, map[string]any{"removed": n})
}
