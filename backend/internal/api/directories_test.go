package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/koreesmith/dapper/backend/internal/config"
	"github.com/koreesmith/dapper/backend/internal/ldapclient"
	"github.com/koreesmith/dapper/backend/internal/mail"
	"github.com/koreesmith/dapper/backend/internal/policy"
	"github.com/koreesmith/dapper/backend/internal/resets"
	"github.com/koreesmith/dapper/backend/internal/session"
)

const (
	aPeople = "ou=People,dc=a,dc=com"
	bPeople = "ou=People,dc=b,dc=com"
)

// twoDirectories is a server holding dc=a,dc=com (the first) and dc=b,dc=com. The directory server
// address points nowhere, so a request that reaches the directory comes back 502: a test that expects
// a refusal proves the request was stopped before it got that far.
func twoDirectories(t *testing.T) *Server {
	t.Helper()
	pol, err := policy.Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := func(id, suffix string) config.Directory {
		return config.Directory{
			ID: id, Name: strings.ToUpper(id), Suffix: suffix,
			BindDN: "cn=dapper,ou=services," + suffix, BindPassword: "pw-" + id,
			Users:  config.Users{BaseDN: "ou=People," + suffix},
			Groups: config.Groups{BaseDN: "ou=Group," + suffix},
			Admin:  config.Admin{GroupDN: "cn=admins,ou=Group," + suffix},
		}
	}
	cfg := &config.Config{}
	cfg.LDAP.URL = "ldap://127.0.0.1:1"
	cfg.Directories = []config.Directory{dir("a", "dc=a,dc=com"), dir("b", "dc=b,dc=com")}
	cfg.Dir = "a"
	cfg.Directories[0].Name = "Alpha"
	cfg.Directories[1].Name = "Beta"
	cfg.Directories[1].Unix.UIDMin = 50000
	cfg.Directories[1].Password.MinLength = 14
	cfg.Mail = config.Mail{Enabled: true, Host: "localhost", From: "dapper@example.org", PublicURL: "https://dapper.example.org"}
	// The flat fields are the first directory's view.
	cfg.LDAP.BindDN, cfg.LDAP.BindPassword = cfg.Directories[0].BindDN, cfg.Directories[0].BindPassword
	cfg.Users, cfg.Groups, cfg.Admin = cfg.Directories[0].Users, cfg.Directories[0].Groups, cfg.Directories[0].Admin
	return &Server{core: &core{
		store: config.Static(cfg), policy: pol, limit: newLimiter(), resets: resets.NewStore(),
		sessions: session.NewStore(time.Hour, time.Hour),
	}}
}

// call makes a request as a person signed in to directory dir (or not signed in, if dir is "-").
func call(t *testing.T, s *Server, dir, method, target, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	req.Header.Set("X-Requested-With", "dapper")
	if dir != "-" {
		sess := s.sessions.Create("uid=root,ou=People,"+map[string]string{"a": "dc=a,dc=com", "b": "dc=b,dc=com"}[dir], true, dir, &ldapclient.Client{})
		// Server administrators sign in to the directory their group is in (here, the first).
		srvDir, _ := s.store.ServerAdminGroup()
		sess.SetServer(dir == srvDir)
		req.AddCookie(&http.Cookie{Name: cookieName, Value: sess.ID})
	}
	w := httptest.NewRecorder()
	s.Handler(nil).ServeHTTP(w, req)
	return w
}

func TestDirectoryListShowsNamesOnlyAndOnlyWhenThereIsAChoice(t *testing.T) {
	s := twoDirectories(t)
	w := call(t, s, "-", "GET", "/api/directories", "")
	var out struct{ Directories []map[string]string }
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || len(out.Directories) != 2 {
		t.Fatalf("two directories should be offered: %v %s", err, w.Body)
	}
	if out.Directories[0]["name"] != "Alpha" || out.Directories[0]["id"] != "a" {
		t.Fatalf("list: %v", out.Directories)
	}
	if strings.Contains(w.Body.String(), "dc=") {
		t.Fatalf("the list is public and must not reveal suffixes: %s", w.Body)
	}

	one := newTestServer(t)
	w = call(t, one, "-", "GET", "/api/directories", "")
	if strings.TrimSpace(w.Body.String()) != `{"directories":[],"typed":false}` {
		t.Fatalf("one directory means no picker: %s", w.Body)
	}
}

func TestScopedServerUsesItsOwnDirectory(t *testing.T) {
	s := twoDirectories(t)
	a, b := s.scope("a"), s.scope("b")
	if a.c().Users.BaseDN != aPeople || b.c().Users.BaseDN != bPeople {
		t.Fatalf("bases: %q %q", a.c().Users.BaseDN, b.c().Users.BaseDN)
	}
	if a.c().LDAP.BindPassword != "pw-a" || b.c().LDAP.BindPassword != "pw-b" {
		t.Fatal("each directory signs in to the server with its own account")
	}
	if b.c().Unix.UIDMin != 50000 || a.c().Unix.UIDMin != 10000 {
		t.Fatalf("a directory's own settings, and defaults for the rest: %d %d", a.c().Unix.UIDMin, b.c().Unix.UIDMin)
	}
	if b.c().Suffix() != "dc=b,dc=com" || !b.inDirectory("uid=x,"+bPeople) || b.inDirectory("uid=x,"+aPeople) {
		t.Fatal("inDirectory must follow the directory")
	}
	// A directory that has gone never falls back to another one.
	gone := s.scope("gone")
	if c := gone.c(); c.LDAP.BindDN != "" || c.LDAP.BindPassword != "" || c.Users.BaseDN != "" {
		t.Fatalf("a missing directory must have no account and no containers: %+v", c.Settings)
	}
	if gone.inDirectory("uid=x," + aPeople) {
		t.Fatal("nothing is inside a missing directory")
	}
}

func TestRawBrowserStaysInsideTheSignedInDirectory(t *testing.T) {
	s := twoDirectories(t)
	cases := []struct{ method, target, body string }{
		{"GET", "/api/admin/children?dn=" + bPeople, ""},
		{"GET", "/api/admin/children?dn=dc=b,dc=com", ""},
		{"GET", "/api/admin/entry?dn=uid=x," + bPeople, ""},
		{"GET", "/api/admin/search?base=dc=b,dc=com&filter=(objectClass=*)", ""},
		{"POST", "/api/admin/entry", `{"dn":"uid=x,` + bPeople + `","attrs":{"objectClass":["inetOrgPerson"]}}`},
		{"PATCH", "/api/admin/entry?dn=uid=x," + bPeople, `[]`},
		{"DELETE", "/api/admin/entry?dn=uid=x," + bPeople, ""},
		// Look-alike names and the parent of the directory are outside too.
		{"GET", "/api/admin/entry?dn=uid=x,dc=xa,dc=com", ""},
		{"GET", "/api/admin/entry?dn=dc=com", ""},
		{"GET", "/api/admin/entry?dn=cn=config", ""},
		{"GET", "/api/admin/entry?dn=uid=x,dc=a,dc=com,dc=b,dc=com", ""},
	}
	for _, c := range cases {
		if w := call(t, s, "a", c.method, c.target, c.body); w.Code != http.StatusForbidden {
			t.Errorf("%s %s: want 403, got %d %s", c.method, c.target, w.Code, w.Body)
		}
	}
	// ...but its own entries are not refused (they reach the unreachable server, which is a 502).
	for _, target := range []string{
		"/api/admin/entry?dn=uid=x," + aPeople,
		"/api/admin/entry?dn=dc=a,dc=com",
		"/api/admin/entry?dn=UID=x,%20OU=people,%20DC=A,%20DC=com", // case and spacing do not matter
		"/api/admin/children?dn=dc=a,dc=com",
	} {
		if w := call(t, s, "a", "GET", target, ""); w.Code != http.StatusBadGateway {
			t.Errorf("GET %s should be allowed through (502 from the dead server), got %d %s", target, w.Code, w.Body)
		}
	}
	// With no dn the browser starts at the directory's own top.
	if w := call(t, s, "b", "GET", "/api/admin/children", ""); w.Code != http.StatusBadGateway {
		t.Errorf("default start: %d %s", w.Code, w.Body)
	}
}

func TestPeopleGroupsAndPhotosRefuseOtherDirectories(t *testing.T) {
	s := twoDirectories(t)
	for _, c := range []struct{ method, target string }{
		{"GET", "/api/admin/user?dn=uid=x," + bPeople},
		{"DELETE", "/api/admin/user?dn=uid=x," + bPeople},
		{"POST", "/api/admin/user/suspend?dn=uid=x," + bPeople},
		{"POST", "/api/admin/user/restore?dn=uid=x," + bPeople},
		{"PUT", "/api/admin/user/photo?dn=uid=x," + bPeople},
		{"GET", "/api/photo?dn=uid=x," + bPeople},
		{"GET", "/api/admin/group?dn=cn=g,ou=Group,dc=b,dc=com"},
		{"DELETE", "/api/admin/group?dn=cn=g,ou=Group,dc=b,dc=com"},
		{"POST", "/api/admin/group/members?dn=cn=g,ou=Group,dc=b,dc=com&member=uid=x," + bPeople},
		{"PUT", "/api/admin/user/end?dn=uid=x," + bPeople},
		{"PUT", "/api/admin/group/member/end?dn=cn=g,ou=Group,dc=b,dc=com&member=uid=x," + bPeople},
	} {
		w := call(t, s, "a", c.method, c.target, `{}`)
		if w.Code != http.StatusBadRequest && w.Code != http.StatusForbidden {
			t.Errorf("%s %s: want a refusal, got %d %s", c.method, c.target, w.Code, w.Body)
		}
	}
	// A group of the right directory with a member of the wrong one is refused too.
	w := call(t, s, "a", "POST", "/api/admin/group/members?dn=cn=g,ou=Group,dc=a,dc=com&member=uid=x,"+bPeople, `{}`)
	if w.Code != http.StatusBadRequest {
		t.Errorf("a member from another directory: %d %s", w.Code, w.Body)
	}
	// The units and containers can't be pointed elsewhere either.
	for _, c := range []struct{ method, target, body string }{
		{"POST", "/api/admin/ous", `{"name":"x","parent":"` + bPeople + `"}`},
		{"POST", "/api/admin/settings/containers", `{"dn":"` + bPeople + `"}`},
	} {
		if w := call(t, s, "a", c.method, c.target, c.body); w.Code != http.StatusBadRequest {
			t.Errorf("%s %s: %d %s", c.method, c.target, w.Code, w.Body)
		}
	}
}

func TestUnitGuardIsSpecificToTheDirectory(t *testing.T) {
	s := twoDirectories(t)
	// The guard refuses before it asks the directory anything, so no connection is needed.
	if err := s.scope("a").guardOU(nil, "ou=Staff,"+bPeople); err == nil {
		t.Fatal("a unit of another directory must be refused")
	}
	if err := s.scope("b").guardOU(nil, "ou=Staff,"+aPeople); err == nil {
		t.Fatal("a unit of another directory must be refused")
	}
}

func TestSessionEndsWhenItsDirectoryIsGone(t *testing.T) {
	s := twoDirectories(t)
	sess := s.sessions.Create("uid=x,ou=People,dc=gone,dc=com", true, "gone", &ldapclient.Client{})
	req := httptest.NewRequest("GET", "/api/me", nil)
	req.AddCookie(&http.Cookie{Name: cookieName, Value: sess.ID})
	w := httptest.NewRecorder()
	s.Handler(nil).ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized || !strings.Contains(w.Body.String(), "session_ended") {
		t.Fatalf("want the session ended: %d %s", w.Code, w.Body)
	}
	if s.sessions.Get(sess.ID) != nil {
		t.Fatal("the session should be forgotten")
	}
}

func TestLoginToAnUnknownDirectoryLooksLikeAWrongPassword(t *testing.T) {
	s := twoDirectories(t)
	s.store.Get().LDAP.BindDN = "cn=dapper" // already set; configured
	w := call(t, s, "-", "POST", "/api/login", `{"username":"ann","password":"x","directory":"nope"}`)
	if w.Code != http.StatusUnauthorized || !strings.Contains(w.Body.String(), loginFailed) {
		t.Fatalf("unknown directory: %d %s", w.Code, w.Body)
	}
	// Directory ids aren't case-folded or trimmed into something else.
	w = call(t, s, "-", "POST", "/api/login", `{"username":"ann","password":"x","directory":"../b"}`)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("odd directory: %d %s", w.Code, w.Body)
	}
}

func postTo(s *Server, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("POST", path, strings.NewReader(body))
	req.Header.Set("X-Requested-With", "dapper")
	req.RemoteAddr = "203.0.113.9:5555"
	w := httptest.NewRecorder()
	s.Handler(nil).ServeHTTP(w, req)
	return w
}

func TestResetLinkFindsTheDirectoryOfItsAccount(t *testing.T) {
	s := twoDirectories(t)
	for dn, want := range map[string]int{
		"uid=ann," + aPeople: 8,  // the default
		"uid=bob," + bPeople: 14, // directory b's own rule
	} {
		tok, err := s.resets.Issue(dn)
		if err != nil {
			t.Fatal(err)
		}
		w := postTo(s, "/api/password/reset/check", `{"token":"`+tok+`"}`)
		var out struct {
			Valid     bool
			MinLength int
		}
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || !out.Valid || out.MinLength != want {
			t.Errorf("%s: want valid with minimum %d, got %d %s", dn, want, w.Code, w.Body)
		}
	}
	// A link for a name that no directory holds is simply expired.
	tok, _ := s.resets.Issue("uid=eve,ou=People,dc=nowhere,dc=com")
	if w := postTo(s, "/api/password/reset/check", `{"token":"`+tok+`"}`); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), linkExpired) {
		t.Errorf("a link for no directory: %d %s", w.Code, w.Body)
	}
}

func TestResetUsesTheAccountsOwnPasswordRulesAndKeepsTheLinkOnATypo(t *testing.T) {
	s := twoDirectories(t)
	tok, _ := s.resets.Issue("uid=bob," + bPeople)
	// 10 characters is fine in directory a but too short in b.
	w := postTo(s, "/api/password/reset", `{"token":"`+tok+`","password":"0123456789"}`)
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "at least 14") {
		t.Fatalf("b's rule should apply: %d %s", w.Code, w.Body)
	}
	if _, ok := s.resets.Lookup(tok); !ok {
		t.Fatal("a refused password must not use up the link")
	}
}

func TestForgotInAnUnknownDirectoryLooksLikeAnyOther(t *testing.T) {
	s := twoDirectories(t)
	var sent int
	s.sender = func(mail.Message) error { sent++; return nil }
	real := postTo(s, "/api/password/forgot", `{"username":"ann","directory":"a"}`)
	none := postTo(s, "/api/password/forgot", `{"username":"ann","directory":"nope"}`)
	if real.Code != http.StatusOK || real.Body.String() != none.Body.String() {
		t.Fatalf("answers must not differ: %d %q vs %d %q", real.Code, real.Body, none.Code, none.Body)
	}
	time.Sleep(50 * time.Millisecond) // the lookup runs after the answer; the directory is unreachable
	if sent != 0 {
		t.Fatal("nothing should be sent")
	}
}

func TestReminderStatusIsPerDirectory(t *testing.T) {
	s := twoDirectories(t)
	run := s.remind.run("a")
	run.mu.Lock()
	run.lastRun, run.sent = time.Now(), 3
	run.mu.Unlock()
	if _, ok := s.scope("a").reminderStatus()["lastRun"]; !ok {
		t.Fatal("directory a ran a check")
	}
	if _, ok := s.scope("b").reminderStatus()["lastRun"]; ok {
		t.Fatal("directory b has not, and must not show a's result")
	}
	if s.remind.run("a") != run || s.remind.run("b") == run {
		t.Fatal("each directory has its own record of its last check")
	}
}

func TestHidingTheDirectoryListAsksForTheNameInstead(t *testing.T) {
	s := twoDirectories(t)
	// A server administrator turns the list off.
	if w := callRole(t, s, "a", true, true, "PUT", "/api/admin/directories/sign-in"); w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	// callRole sends {} (the list stays shown); send the real body.
	req := httptest.NewRequest("PUT", "/api/admin/directories/sign-in", strings.NewReader(`{"hideList":true}`))
	req.Header.Set("X-Requested-With", "dapper")
	sess := s.sessions.Create("uid=x,"+aPeople, true, "a", &ldapclient.Client{})
	sess.SetServer(true)
	req.AddCookie(&http.Cookie{Name: cookieName, Value: sess.ID})
	rec := httptest.NewRecorder()
	s.Handler(nil).ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !s.store.Get().HideDirectoryList {
		t.Fatalf("not turned off: %d %s", rec.Code, rec.Body)
	}

	w := call(t, s, "-", "GET", "/api/directories", "")
	if strings.TrimSpace(w.Body.String()) != `{"directories":[],"typed":true}` {
		t.Fatalf("no names, just that one has to be typed: %s", w.Body)
	}
	if strings.Contains(w.Body.String(), "Alpha") || strings.Contains(w.Body.String(), `"a"`) {
		t.Fatalf("names leaked: %s", w.Body)
	}
	// What is typed, right or wrong, gets the same answer as a wrong password when the directory can't confirm it.
	for _, typed := range []string{"nope", "alpha-but-not", "../a", "dc=zzz,dc=com"} {
		w := call(t, s, "-", "POST", "/api/login", `{"username":"ann","password":"x","directory":"`+typed+`"}`)
		if w.Code != http.StatusUnauthorized || !strings.Contains(w.Body.String(), loginFailed) {
			t.Errorf("%q: %d %s", typed, w.Code, w.Body)
		}
	}
	real := postTo(s, "/api/password/forgot", `{"username":"ann","directory":"alpha"}`)
	none := postTo(s, "/api/password/forgot", `{"username":"ann","directory":"nope"}`)
	if real.Code != http.StatusOK || real.Body.String() != none.Body.String() {
		t.Fatalf("forgot answers must not differ: %d %q vs %d %q", real.Code, real.Body, none.Code, none.Body)
	}

	// Turned back on, the list returns.
	if err := s.store.SetHideDirectoryList(false); err != nil {
		t.Fatal(err)
	}
	w = call(t, s, "-", "GET", "/api/directories", "")
	if !strings.Contains(w.Body.String(), "Alpha") || !strings.Contains(w.Body.String(), `"typed":false`) {
		t.Fatalf("back on: %s", w.Body)
	}
}

func TestOneDirectoryNeverAsksForAName(t *testing.T) {
	s := newTestServer(t)
	if err := s.store.SetHideDirectoryList(true); err != nil {
		t.Fatal(err)
	}
	w := call(t, s, "-", "GET", "/api/directories", "")
	if strings.TrimSpace(w.Body.String()) != `{"directories":[],"typed":false}` {
		t.Fatalf("with one directory there is nothing to hide or type: %s", w.Body)
	}
}
