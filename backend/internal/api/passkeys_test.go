package api

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/fxamacker/cbor/v2"
	"github.com/go-webauthn/webauthn/webauthn"

	"github.com/koreesmith/dapper/backend/internal/passkeys"
	"github.com/koreesmith/dapper/backend/internal/session"
)

// A software authenticator: it makes the same registration and sign-in messages a real one does, so the whole
// ceremony (challenge, origin, signature, counter) is checked by the real library, with nothing mocked but the
// directory.
type softKey struct {
	priv   *ecdsa.PrivateKey
	credID []byte
	count  uint32
}

func newSoftKey(t *testing.T) *softKey {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	id := make([]byte, 32)
	_, _ = rand.Read(id)
	return &softKey{priv: k, credID: id}
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

func rpHash(rpID string) []byte { h := sha256.Sum256([]byte(rpID)); return h[:] }

func clientData(typ, challenge, origin string) []byte {
	b, _ := json.Marshal(map[string]any{"type": typ, "challenge": challenge, "origin": origin, "crossOrigin": false})
	return b
}

// challengeAndRP pulls the challenge and relying party id out of the options a begin call returned.
func challengeAndRP(t *testing.T, body []byte) (challenge, rpID string) {
	t.Helper()
	var o struct {
		PublicKey struct {
			Challenge string `json:"challenge"`
			RP        struct{ ID string }
			RPID      string `json:"rpId"`
		} `json:"publicKey"`
	}
	if err := json.Unmarshal(body, &o); err != nil || o.PublicKey.Challenge == "" {
		t.Fatalf("no options in %s (%v)", body, err)
	}
	rp := o.PublicKey.RPID
	if rp == "" {
		rp = o.PublicKey.RP.ID
	}
	return o.PublicKey.Challenge, rp
}

func (k *softKey) register(t *testing.T, options []byte, origin string) []byte {
	t.Helper()
	ch, rp := challengeAndRP(t, options)
	x, y := k.priv.PublicKey.X.FillBytes(make([]byte, 32)), k.priv.PublicKey.Y.FillBytes(make([]byte, 32))
	cose, _ := cbor.Marshal(map[int]any{1: 2, 3: -7, -1: 1, -2: x, -3: y})
	auth := append(rpHash(rp), 0x45) // user present, user verified, credential data included
	auth = binary.BigEndian.AppendUint32(auth, k.count)
	auth = append(auth, make([]byte, 16)...)
	auth = binary.BigEndian.AppendUint16(auth, uint16(len(k.credID)))
	auth = append(append(auth, k.credID...), cose...)
	att, _ := cbor.Marshal(map[string]any{"fmt": "none", "attStmt": map[string]any{}, "authData": auth})
	body, _ := json.Marshal(map[string]any{"id": b64(k.credID), "rawId": b64(k.credID), "type": "public-key",
		"response": map[string]string{"clientDataJSON": b64(clientData("webauthn.create", ch, origin)), "attestationObject": b64(att)}})
	return body
}

func (k *softKey) assert(t *testing.T, options []byte, origin, userHandle string) []byte {
	t.Helper()
	ch, rp := challengeAndRP(t, options)
	k.count++
	return k.assertWithCount(ch, rp, origin, userHandle, k.count)
}

func (k *softKey) assertWithCount(ch, rp, origin, userHandle string, count uint32) []byte {
	cd := clientData("webauthn.get", ch, origin)
	auth := append(rpHash(rp), 0x05) // user present and verified
	auth = binary.BigEndian.AppendUint32(auth, count)
	cdh := sha256.Sum256(cd)
	sum := sha256.Sum256(append(append([]byte{}, auth...), cdh[:]...))
	sig, _ := ecdsa.SignASN1(rand.Reader, k.priv, sum[:])
	body, _ := json.Marshal(map[string]any{"id": b64(k.credID), "rawId": b64(k.credID), "type": "public-key",
		"response": map[string]string{"clientDataJSON": b64(cd), "authenticatorData": b64(auth), "signature": b64(sig), "userHandle": b64([]byte(userHandle))}})
	return body
}

// ---- the test server: two directories, a few people, no LDAP ----

const (
	uuidAnn = "11111111-1111-4111-8111-111111111111"
	uuidBob = "22222222-2222-4222-8222-222222222222"
	dnAnn   = "uid=ann,ou=People,dc=a,dc=com"
)

type pkWorld struct {
	s      *Server
	locked map[string]bool // person id -> locked or suspended
}

func newPkWorld(t *testing.T) *pkWorld {
	t.Helper()
	s := twoDirectories(t)
	s.pk = passkeys.Memory()
	w := &pkWorld{s: s, locked: map[string]bool{}}
	people := map[string]pkPerson{
		dnAnn:                           {UUID: uuidAnn, DN: dnAnn, Username: "ann", Name: "Ann A"},
		"uid=bob,ou=People,dc=b,dc=com": {UUID: uuidBob, DN: "uid=bob,ou=People,dc=b,dc=com", Username: "bob", Name: "Bob B"},
	}
	s.pkByDN = func(_ *Server, dn string) (pkPerson, error) {
		p, ok := people[dn]
		if !ok {
			return pkPerson{}, http.ErrMissingFile
		}
		p.Locked = w.locked[p.UUID]
		return p, nil
	}
	s.pkByUUID = func(sc *Server, uuid string) (pkPerson, error) {
		for _, p := range people {
			// a person belongs to the directory whose suffix their name is under
			if p.UUID == uuid && strings.HasSuffix(p.DN, sc.c().Suffix()) {
				p.Locked = w.locked[p.UUID]
				return p, nil
			}
		}
		return pkPerson{}, http.ErrMissingFile
	}
	s.pwCheck = func(dn, pw string) (bool, error) { return pw == "right", nil }
	s.pkAccess = func(_ *Server, dn string) (bool, bool, error) { return false, false, nil }
	return w
}

func (w *pkWorld) do(h http.HandlerFunc, method, path string, body []byte, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, bytes.NewReader(body))
	r.RemoteAddr = "203.0.113.7:4000"
	for _, c := range cookies {
		r.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	h(rec, r)
	return rec
}

func (w *pkWorld) user(dir, dn string) *session.Session {
	return w.s.sessions.Create(dn, false, dir, nil)
}

func cookieNamed(rec *httptest.ResponseRecorder, name string) *http.Cookie {
	for _, c := range rec.Result().Cookies() {
		if c.Name == name && c.MaxAge >= 0 && c.Value != "" {
			return c
		}
	}
	return nil
}

const origin = "https://dapper.example.org"

// register adds a passkey for ann in directory a through the real handlers.
func (w *pkWorld) register(t *testing.T, k *softKey, sess *session.Session, name string) *httptest.ResponseRecorder {
	t.Helper()
	sa := w.s.scope("a")
	begin := w.do(func(rw http.ResponseWriter, r *http.Request) { sa.passkeyAddBegin(rw, r, sess) }, "POST", "/api/me/passkeys/begin",
		[]byte(`{"password":"right","name":"`+name+`"}`))
	if begin.Code != 200 {
		t.Fatalf("begin: %d %s", begin.Code, begin.Body)
	}
	ck := cookieNamed(begin, pkCookie)
	if ck == nil {
		t.Fatal("no challenge cookie")
	}
	return w.do(func(rw http.ResponseWriter, r *http.Request) { sa.passkeyAddFinish(rw, r, sess) }, "POST", "/api/me/passkeys/finish",
		k.register(t, begin.Body.Bytes(), origin), ck)
}

// signIn runs a sign-in ceremony in a directory with the given way of answering the challenge.
func (w *pkWorld) signIn(t *testing.T, dir string, answer func(options []byte) []byte) *httptest.ResponseRecorder {
	t.Helper()
	begin := w.do(w.s.passkeyLoginBegin, "POST", "/api/passkeys/login/begin", []byte(`{"directory":"`+dir+`"}`))
	if begin.Code != 200 {
		t.Fatalf("begin: %d %s", begin.Code, begin.Body)
	}
	return w.do(w.s.passkeyLoginFinish, "POST", "/api/passkeys/login/finish", answer(begin.Body.Bytes()), cookieNamed(begin, pkCookie))
}

func TestPasskeyRegisterThenSignIn(t *testing.T) {
	w := newPkWorld(t)
	k := newSoftKey(t)
	if rec := w.register(t, k, w.user("a", dnAnn), "Work laptop"); rec.Code != 200 {
		t.Fatalf("register: %d %s", rec.Code, rec.Body)
	}
	list := w.s.pk.List("a", uuidAnn)
	if len(list) != 1 || list[0].Name != "Work laptop" {
		t.Fatalf("stored: %+v", list)
	}
	rec := w.signIn(t, "a", func(o []byte) []byte { return k.assert(t, o, origin, uuidAnn) })
	if rec.Code != 200 {
		t.Fatalf("sign in: %d %s", rec.Code, rec.Body)
	}
	c := cookieNamed(rec, cookieName)
	if c == nil {
		t.Fatal("no session cookie")
	}
	sess := w.s.sessions.Get(c.Value)
	if sess == nil || sess.DN != dnAnn || sess.Dir != "a" || sess.Conn != nil || sess.IsAdmin {
		t.Fatalf("session: %+v", sess)
	}
	if !strings.Contains(rec.Body.String(), dnAnn) {
		t.Errorf("the answer should say who signed in: %s", rec.Body)
	}
	if l := w.s.pk.List("a", uuidAnn); l[0].LastUsed.IsZero() || l[0].Cred.Authenticator.SignCount != 1 {
		t.Errorf("last used and counter should be recorded: %+v", l[0])
	}
}

func TestPasskeySignInGivesTheSameAccessAPasswordWould(t *testing.T) {
	w := newPkWorld(t)
	w.s.pkAccess = func(_ *Server, dn string) (bool, bool, error) { return true, true, nil }
	k := newSoftKey(t)
	w.register(t, k, w.user("a", dnAnn), "x")
	rec := w.signIn(t, "a", func(o []byte) []byte { return k.assert(t, o, origin, uuidAnn) })
	sess := w.s.sessions.Get(cookieNamed(rec, cookieName).Value)
	if !sess.IsAdmin || !sess.IsServer() {
		t.Errorf("an administrator's passkey should open an administrator session: %+v", sess)
	}
}

func TestPasskeyChallengeWorksOnce(t *testing.T) {
	w := newPkWorld(t)
	k := newSoftKey(t)
	w.register(t, k, w.user("a", dnAnn), "x")
	begin := w.do(w.s.passkeyLoginBegin, "POST", "/api/passkeys/login/begin", []byte(`{"directory":"a"}`))
	ck := cookieNamed(begin, pkCookie)
	answer := k.assert(t, begin.Body.Bytes(), origin, uuidAnn)
	if rec := w.do(w.s.passkeyLoginFinish, "POST", "/api/passkeys/login/finish", answer, ck); rec.Code != 200 {
		t.Fatalf("first use: %d %s", rec.Code, rec.Body)
	}
	if rec := w.do(w.s.passkeyLoginFinish, "POST", "/api/passkeys/login/finish", answer, ck); rec.Code == 200 || cookieNamed(rec, cookieName) != nil {
		t.Errorf("a replayed answer must not sign in: %d", rec.Code)
	}
	// An answer with no challenge cookie, or somebody else's, is refused too.
	begin2 := w.do(w.s.passkeyLoginBegin, "POST", "/api/passkeys/login/begin", []byte(`{"directory":"a"}`))
	answer2 := k.assert(t, begin2.Body.Bytes(), origin, uuidAnn)
	if rec := w.do(w.s.passkeyLoginFinish, "POST", "/api/passkeys/login/finish", answer2); rec.Code == 200 {
		t.Error("no cookie: must be refused")
	}
	if rec := w.do(w.s.passkeyLoginFinish, "POST", "/api/passkeys/login/finish", answer2, &http.Cookie{Name: pkCookie, Value: "guess"}); rec.Code == 200 {
		t.Error("another browser's token: must be refused")
	}
}

func TestPasskeyChallengeExpires(t *testing.T) {
	w := newPkWorld(t)
	k := newSoftKey(t)
	w.register(t, k, w.user("a", dnAnn), "x")
	begin := w.do(w.s.passkeyLoginBegin, "POST", "/api/passkeys/login/begin", []byte(`{"directory":"a"}`))
	ck := cookieNamed(begin, pkCookie)
	_, chal, _ := w.s.passkeys()
	chal.mu.Lock()
	chal.m[ck.Value].expires = time.Now().Add(-time.Second)
	chal.mu.Unlock()
	rec := w.do(w.s.passkeyLoginFinish, "POST", "/api/passkeys/login/finish", k.assert(t, begin.Body.Bytes(), origin, uuidAnn), ck)
	if rec.Code == 200 {
		t.Error("an expired challenge must be refused")
	}
}

func TestPasskeyWrongOriginIsRefused(t *testing.T) {
	w := newPkWorld(t)
	k := newSoftKey(t)
	w.register(t, k, w.user("a", dnAnn), "x")
	rec := w.signIn(t, "a", func(o []byte) []byte { return k.assert(t, o, "https://evil.example", uuidAnn) })
	if rec.Code != 401 || cookieNamed(rec, cookieName) != nil {
		t.Errorf("a sign-in from another address: %d %s", rec.Code, rec.Body)
	}
	// ... and registering from another address is refused too
	sess := w.user("a", dnAnn)
	sa := w.s.scope("a")
	begin := w.do(func(rw http.ResponseWriter, r *http.Request) { sa.passkeyAddBegin(rw, r, sess) }, "POST", "/x", []byte(`{"password":"right","name":"n"}`))
	rec = w.do(func(rw http.ResponseWriter, r *http.Request) { sa.passkeyAddFinish(rw, r, sess) }, "POST", "/x",
		newSoftKey(t).register(t, begin.Body.Bytes(), "https://evil.example"), cookieNamed(begin, pkCookie))
	if rec.Code != 400 {
		t.Errorf("registering from another address: %d", rec.Code)
	}
}

func TestPasskeyAddressComesFromTheSettingsNotTheRequest(t *testing.T) {
	w := newPkWorld(t)
	r := httptest.NewRequest("POST", "http://evil.example/api/passkeys/login/begin", strings.NewReader(`{"directory":"a"}`))
	r.Host = "evil.example"
	r.Header.Set("Origin", "https://evil.example")
	r.Header.Set("X-Forwarded-Host", "evil.example")
	rec := httptest.NewRecorder()
	w.s.passkeyLoginBegin(rec, r)
	if _, rp := challengeAndRP(t, rec.Body.Bytes()); rp != "dapper.example.org" {
		t.Errorf("the relying party must come from the configured web address, got %q", rp)
	}
}

func TestPasskeyCloneIsRefusedAndLogged(t *testing.T) {
	w := newPkWorld(t)
	k := newSoftKey(t)
	w.register(t, k, w.user("a", dnAnn), "x")
	if rec := w.signIn(t, "a", func(o []byte) []byte { return k.assert(t, o, origin, uuidAnn) }); rec.Code != 200 {
		t.Fatalf("first: %d", rec.Code)
	}
	if rec := w.signIn(t, "a", func(o []byte) []byte { return k.assert(t, o, origin, uuidAnn) }); rec.Code != 200 {
		t.Fatalf("second: %d", rec.Code)
	}
	// a copy of the passkey that is still at the first counter value
	rec := w.signIn(t, "a", func(o []byte) []byte {
		ch, rp := challengeAndRP(t, o)
		return k.assertWithCount(ch, rp, origin, uuidAnn, 1)
	})
	if rec.Code != 401 || cookieNamed(rec, cookieName) != nil || !strings.Contains(rec.Body.String(), "copied") {
		t.Errorf("a counter going backwards must be refused: %d %s", rec.Code, rec.Body)
	}
	if got := w.s.pk.List("a", uuidAnn)[0].Cred.Authenticator.SignCount; got != 2 {
		t.Errorf("the stored counter must not go backwards: %d", got)
	}
}

func TestPasskeyRefusedForALockedOrSuspendedPerson(t *testing.T) {
	w := newPkWorld(t)
	k := newSoftKey(t)
	w.register(t, k, w.user("a", dnAnn), "x")
	w.locked[uuidAnn] = true
	rec := w.signIn(t, "a", func(o []byte) []byte { return k.assert(t, o, origin, uuidAnn) })
	if rec.Code != 401 || cookieNamed(rec, cookieName) != nil {
		t.Errorf("locked: %d", rec.Code)
	}
	w.locked[uuidAnn] = false
	if rec := w.signIn(t, "a", func(o []byte) []byte { return k.assert(t, o, origin, uuidAnn) }); rec.Code != 200 {
		t.Errorf("unlocked again: %d %s", rec.Code, rec.Body)
	}
}

func TestPasskeyRefusedAfterItIsRemoved(t *testing.T) {
	w := newPkWorld(t)
	k := newSoftKey(t)
	sess := w.user("a", dnAnn)
	w.register(t, k, sess, "x")
	id := w.s.pk.List("a", uuidAnn)[0].ID
	sa := w.s.scope("a")
	rec := w.do(func(rw http.ResponseWriter, r *http.Request) { sa.passkeyRemove(rw, r, sess) }, "DELETE", "/api/me/passkeys?id="+id, nil)
	if rec.Code != 200 || w.s.pk.Count("a", uuidAnn) != 0 {
		t.Fatalf("remove: %d %s", rec.Code, rec.Body)
	}
	if rec := w.signIn(t, "a", func(o []byte) []byte { return k.assert(t, o, origin, uuidAnn) }); rec.Code != 401 {
		t.Errorf("a removed passkey must not sign in: %d", rec.Code)
	}
}

func TestPasskeysBelongToTheirDirectory(t *testing.T) {
	w := newPkWorld(t)
	k := newSoftKey(t)
	w.register(t, k, w.user("a", dnAnn), "x")
	if rec := w.signIn(t, "b", func(o []byte) []byte { return k.assert(t, o, origin, uuidAnn) }); rec.Code != 401 {
		t.Errorf("a passkey from directory a must not sign in to b: %d", rec.Code)
	}
	if w.s.pk.Count("b", uuidAnn) != 0 {
		t.Error("nothing is stored for b")
	}
	// the sign-in page's names for a directory work, an unknown one is refused
	if rec := w.do(w.s.passkeyLoginBegin, "POST", "/x", []byte(`{"directory":"no such"}`)); rec.Code != 401 {
		t.Errorf("unknown directory: %d", rec.Code)
	}
}

func TestPasskeyOnePersonCannotUseAnothersPasskey(t *testing.T) {
	w := newPkWorld(t)
	k := newSoftKey(t)
	w.register(t, k, w.user("a", dnAnn), "x")
	// the authenticator claims to belong to somebody else
	rec := w.signIn(t, "a", func(o []byte) []byte { return k.assert(t, o, origin, uuidBob) })
	if rec.Code != 401 || cookieNamed(rec, cookieName) != nil {
		t.Errorf("a passkey answering for another person: %d", rec.Code)
	}
}

func TestAddingAPasskeyAsksForThePasswordAndCountsWrongGuesses(t *testing.T) {
	w := newPkWorld(t)
	sess, sa := w.user("a", dnAnn), w.s.scope("a")
	try := func(pw string) int {
		return w.do(func(rw http.ResponseWriter, r *http.Request) { sa.passkeyAddBegin(rw, r, sess) }, "POST", "/x",
			[]byte(`{"password":"`+pw+`","name":"n"}`)).Code
	}
	if try("") != 400 || try("wrong") != 400 {
		t.Error("no password and a wrong one must be refused")
	}
	for i := 0; i < 6; i++ {
		try("wrong")
	}
	if got := try("right"); got != 429 {
		t.Errorf("after repeated wrong guesses even the right password waits: %d", got)
	}
}

func TestRegistrationCannotBeFinishedByAnotherSession(t *testing.T) {
	w := newPkWorld(t)
	asker, other := w.user("a", dnAnn), w.user("a", dnAnn)
	sa := w.s.scope("a")
	begin := w.do(func(rw http.ResponseWriter, r *http.Request) { sa.passkeyAddBegin(rw, r, asker) }, "POST", "/x", []byte(`{"password":"right","name":"n"}`))
	rec := w.do(func(rw http.ResponseWriter, r *http.Request) { sa.passkeyAddFinish(rw, r, other) }, "POST", "/x",
		newSoftKey(t).register(t, begin.Body.Bytes(), origin), cookieNamed(begin, pkCookie))
	if rec.Code != 400 || w.s.pk.Count("a", uuidAnn) != 0 {
		t.Errorf("another session finishing it: %d", rec.Code)
	}
}

func TestPasskeyNamesAndLimit(t *testing.T) {
	for _, bad := range []string{strings.Repeat("a", 61), "tab\there", "new\nline"} {
		if _, ok := validPasskeyName(bad); ok {
			t.Errorf("%q should be refused", bad)
		}
	}
	if n, ok := validPasskeyName("  "); !ok || n == "" {
		t.Error("a blank name gets a default")
	}
	w := newPkWorld(t)
	sess, sa := w.user("a", dnAnn), w.s.scope("a")
	for i := 0; i < passkeys.MaxPerPerson; i++ {
		if err := w.s.pk.Add("a", uuidAnn, "k", newSoftCred(t), time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	rec := w.do(func(rw http.ResponseWriter, r *http.Request) { sa.passkeyAddBegin(rw, r, sess) }, "POST", "/x", []byte(`{"password":"right","name":"n"}`))
	if rec.Code != 409 {
		t.Errorf("too many passkeys: %d", rec.Code)
	}
}

func TestPasskeysNeedAWebAddressThatIsAName(t *testing.T) {
	for _, tc := range []struct{ url, want string }{{"", "web address"}, {"https://192.0.2.5", "name such as"}, {"ftp://x.example", "usable"}} {
		w := newPkWorld(t)
		w.s.c().Mail.PublicURL = tc.url
		rec := w.do(w.s.passkeyStatus, "GET", "/api/passkeys/status", nil)
		if !strings.Contains(rec.Body.String(), `"available":false`) || !strings.Contains(rec.Body.String(), tc.want) {
			t.Errorf("%q: %s", tc.url, rec.Body)
		}
		if begin := w.do(w.s.passkeyLoginBegin, "POST", "/x", []byte(`{"directory":"a"}`)); begin.Code != 409 {
			t.Errorf("%q: begin should say why not: %d", tc.url, begin.Code)
		}
	}
	w := newPkWorld(t)
	if rec := w.do(w.s.passkeyStatus, "GET", "/x", nil); !strings.Contains(rec.Body.String(), `"available":true`) {
		t.Errorf("a good address: %s", rec.Body)
	}
}

func TestAdministratorsSeeAndRemoveAPersonsPasskeys(t *testing.T) {
	w := newPkWorld(t)
	w.register(t, newSoftKey(t), w.user("a", dnAnn), "one")
	admin, sa := w.user("a", "uid=root,ou=People,dc=a,dc=com"), w.s.scope("a")
	get := w.do(func(rw http.ResponseWriter, r *http.Request) { sa.passkeysAdminGet(rw, r, admin) }, "GET", "/x?dn="+dnAnn, nil)
	if !strings.Contains(get.Body.String(), `"count":1`) {
		t.Errorf("count: %s", get.Body)
	}
	rec := w.do(func(rw http.ResponseWriter, r *http.Request) { sa.passkeysAdminRemoveAll(rw, r, admin) }, "DELETE", "/x?dn="+dnAnn, nil)
	if rec.Code != 200 || w.s.pk.Count("a", uuidAnn) != 0 {
		t.Errorf("remove all: %d %s", rec.Code, rec.Body)
	}
	// an entry in another directory is out of reach
	if rec := w.do(func(rw http.ResponseWriter, r *http.Request) { sa.passkeysAdminRemoveAll(rw, r, admin) }, "DELETE",
		"/x?dn=uid=bob,ou=People,dc=b,dc=com", nil); rec.Code != 403 {
		t.Errorf("another directory's person: %d", rec.Code)
	}
}

func TestPasswordSignInStillNeedsNoPasskeyAndOwnEntryNeedsNoConnection(t *testing.T) {
	// a session without its own connection (a passkey sign-in) must be able to answer /api/me
	w := newPkWorld(t)
	sess := w.user("a", dnAnn)
	rec := httptest.NewRecorder()
	w.s.scope("a").me(rec, httptest.NewRequest("GET", "/api/me", nil), sess)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), dnAnn) {
		t.Errorf("me without a connection: %d %s", rec.Code, rec.Body)
	}
}

func newSoftCred(t *testing.T) webauthn.Credential {
	t.Helper()
	id := make([]byte, 16)
	_, _ = rand.Read(id)
	return webauthn.Credential{ID: id}
}

// Many platform passkeys never count (their counter stays at zero), so the counter can't be what stops a replay:
// only a challenge that works once does.
func TestReplayIsStoppedByTheChallengeAloneForAuthenticatorsThatDontCount(t *testing.T) {
	w := newPkWorld(t)
	k := newSoftKey(t)
	w.register(t, k, w.user("a", dnAnn), "x")
	begin := w.do(w.s.passkeyLoginBegin, "POST", "/api/passkeys/login/begin", []byte(`{"directory":"a"}`))
	ck := cookieNamed(begin, pkCookie)
	ch, rp := challengeAndRP(t, begin.Body.Bytes())
	answer := k.assertWithCount(ch, rp, origin, uuidAnn, 0)
	if rec := w.do(w.s.passkeyLoginFinish, "POST", "/api/passkeys/login/finish", answer, ck); rec.Code != 200 {
		t.Fatalf("first use: %d %s", rec.Code, rec.Body)
	}
	if rec := w.do(w.s.passkeyLoginFinish, "POST", "/api/passkeys/login/finish", answer, ck); rec.Code == 200 {
		t.Error("the same answer must not sign in twice")
	}
	// a second sign-in with a fresh challenge and a zero counter is fine, so zero is not treated as a clone
	if rec := w.signIn(t, "a", func(o []byte) []byte {
		c2, rp2 := challengeAndRP(t, o)
		return k.assertWithCount(c2, rp2, origin, uuidAnn, 0)
	}); rec.Code != 200 {
		t.Errorf("a passkey that never counts must still work: %d %s", rec.Code, rec.Body)
	}
}
