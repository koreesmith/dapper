package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/koreesmith/dapper/backend/internal/ldapclient"
)

// serverRoutes are the calls that change the server itself, so only a server administrator may make them.
var serverRoutes = []string{
	"GET /api/admin/ca", "PUT /api/admin/ca",
	"GET /api/admin/migration", "POST /api/admin/migration/check", "POST /api/admin/migration/copy",
	"POST /api/admin/migration/switch", "POST /api/admin/migration/rollback", "POST /api/admin/migration/finish",
	"GET /api/admin/directories", "POST /api/admin/directories/preview", "POST /api/admin/directories",
	"GET /api/admin/directories/remove", "DELETE /api/admin/directories",
	"POST /api/admin/directories/import/check", "POST /api/admin/directories/import",
	"GET /api/admin/directories/import", "DELETE /api/admin/directories/import",
	"GET /api/admin/server-admins", "PUT /api/admin/server-admins", "PUT /api/admin/directories/sign-in", "GET /api/admin/backups/ldif",
	"GET /api/admin/mail/templates", "PUT /api/admin/mail/templates", "POST /api/admin/mail/templates/preview", "POST /api/admin/mail/templates/test",
	"GET /api/admin/backups", "POST /api/admin/backups", "GET /api/admin/backups/download",
	"GET /api/admin/mail", "PUT /api/admin/mail", "POST /api/admin/mail/test",
	"GET /api/admin/server/config", "POST /api/admin/server/preview", "POST /api/admin/server/apply",
	"GET /api/admin/overlays", "POST /api/admin/overlays/unlock", "POST /api/admin/overlays/lock",
	"POST /api/admin/overlays/preview", "POST /api/admin/overlays/apply",
	"POST /api/admin/overlays/memberof/refresh", "GET /api/admin/overlays/backup",
}

// directoryRoutes are what a directory administrator does in their own directory.
var directoryRoutes = []string{
	"GET /api/admin/users", "GET /api/admin/groups", "GET /api/admin/settings", "GET /api/admin/audit",
	"GET /api/admin/service-accounts", "GET /api/admin/connect", "GET /api/admin/children",
	"POST /api/admin/mail/reminders",
	"GET /api/admin/lifecycle", "PUT /api/admin/lifecycle", "POST /api/admin/lifecycle/run",
	"PUT /api/admin/user/end?dn=uid=x,ou=People,dc=b,dc=com", "PUT /api/admin/group/member/end?dn=cn=g,ou=Group,dc=b,dc=com&member=uid=x,ou=People,dc=b,dc=com",
	"GET /api/admin/user/passkeys?dn=uid=x,ou=People,dc=b,dc=com", "DELETE /api/admin/user/passkeys?dn=uid=x,ou=People,dc=b,dc=com",
}

// signedInRoutes need a signed-in person and nothing more.
var signedInRoutes = []string{
	"GET /api/me/passkeys", "POST /api/me/passkeys/begin", "POST /api/me/passkeys/finish", "DELETE /api/me/passkeys?id=x",
}

func TestPasskeyRoutesNeedASession(t *testing.T) {
	s := twoDirectories(t)
	for _, route := range signedInRoutes {
		m, p, _ := strings.Cut(route, " ")
		if w := callRole(t, s, "-", false, false, m, p); w.Code != http.StatusUnauthorized {
			t.Errorf("%s: signed out must be refused, got %d", route, w.Code)
		}
		if w := callRole(t, s, "b", false, false, m, p); w.Code == http.StatusUnauthorized || w.Code == http.StatusForbidden {
			t.Errorf("%s: an ordinary signed-in person must be allowed, got %d %s", route, w.Code, w.Body)
		}
	}
	// signing in with a passkey is for people who are not signed in yet
	for _, route := range []string{"GET /api/passkeys/status", "POST /api/passkeys/login/begin"} {
		m, p, _ := strings.Cut(route, " ")
		if w := callRole(t, s, "-", false, false, m, p); w.Code == http.StatusUnauthorized || w.Code == http.StatusForbidden {
			t.Errorf("%s must work signed out, got %d", route, w.Code)
		}
	}
}

func callRole(t *testing.T, s *Server, dir string, admin, server bool, method, path string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader("{}"))
	req.Header.Set("X-Requested-With", "dapper")
	if dir != "-" {
		sess := s.sessions.Create("uid=x,ou=People,dc="+dir+",dc=com", admin, dir, &ldapclient.Client{})
		sess.SetServer(server)
		req.AddCookie(&http.Cookie{Name: cookieName, Value: sess.ID})
	}
	w := httptest.NewRecorder()
	s.Handler(nil).ServeHTTP(w, req)
	return w
}

const needServer = "server administrator access required"

func TestEachRoleAgainstEachEndpoint(t *testing.T) {
	s := twoDirectories(t)
	for _, route := range serverRoutes {
		m, p, _ := strings.Cut(route, " ")
		if w := callRole(t, s, "b", true, false, m, p); w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), needServer) {
			t.Errorf("%s: a directory administrator must be refused, got %d %s", route, w.Code, w.Body)
		}
		if w := callRole(t, s, "a", false, false, m, p); w.Code != http.StatusForbidden || strings.Contains(w.Body.String(), needServer) {
			t.Errorf("%s: a person who is no administrator must be refused as one, got %d %s", route, w.Code, w.Body)
		}
		if w := callRole(t, s, "-", false, false, m, p); w.Code != http.StatusUnauthorized {
			t.Errorf("%s: signed out should be 401, got %d", route, w.Code)
		}
		if w := callRole(t, s, "a", true, true, m, p); strings.Contains(w.Body.String(), needServer) || w.Code == http.StatusUnauthorized {
			t.Errorf("%s: a server administrator must get past the role check, got %d %s", route, w.Code, w.Body)
		}
	}
	for _, route := range directoryRoutes {
		m, p, _ := strings.Cut(route, " ")
		for _, server := range []bool{false, true} {
			w := callRole(t, s, "b", true, server, m, p)
			if w.Code == http.StatusForbidden || w.Code == http.StatusUnauthorized {
				t.Errorf("%s: a directory administrator (server=%v) must be allowed, got %d %s", route, server, w.Code, w.Body)
			}
		}
		if w := callRole(t, s, "b", false, false, m, p); w.Code != http.StatusForbidden {
			t.Errorf("%s: a person who is no administrator must be refused, got %d", route, w.Code)
		}
	}
}

func TestOnlyServerAdministratorsChangeTheSharedSettings(t *testing.T) {
	s := twoDirectories(t)
	cur := s.c()
	body := func(url string, idle int) string {
		return `{"ldap":{"url":"` + url + `","bindDN":"cn=dapper,ou=services,dc=b,dc=com","bindPassword":"pw-b"},"users":{"baseDN":"ou=People,dc=b,dc=com","loginAttributes":["uid"],"objectClasses":["inetOrgPerson"],"rdnAttribute":"uid"},` +
			`"groups":{"baseDN":"ou=Group,dc=b,dc=com","objectClass":"groupOfNames","memberAttribute":"member"},"admin":{"groupDN":"cn=admins,ou=Group,dc=b,dc=com"},"password":{"minLength":8},` +
			`"session":{"idleMinutes":` + itoa(idle) + `,"maxHours":` + itoa(int(cur.Session.MaxAge.Hours())) + `}}`
	}
	put := func(server bool, b string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("PUT", "/api/admin/settings", strings.NewReader(b))
		req.Header.Set("X-Requested-With", "dapper")
		sess := s.sessions.Create("uid=x,ou=People,dc=b,dc=com", true, "b", &ldapclient.Client{})
		sess.SetServer(server)
		req.AddCookie(&http.Cookie{Name: cookieName, Value: sess.ID})
		w := httptest.NewRecorder()
		s.Handler(nil).ServeHTTP(w, req)
		return w
	}
	idle := int(cur.Session.IdleTimeout.Minutes())
	if w := put(false, body("ldap://elsewhere:389", idle)); w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "shared") {
		t.Errorf("a new server address from a directory administrator: %d %s", w.Code, w.Body)
	}
	if w := put(false, body(cur.LDAP.URL, idle+5)); w.Code != http.StatusForbidden {
		t.Errorf("new timeouts from a directory administrator: %d %s", w.Code, w.Body)
	}
	if w := put(false, body(cur.LDAP.URL, idle)); w.Code == http.StatusForbidden {
		t.Errorf("unchanged shared settings are not the role's business: %d %s", w.Code, w.Body)
	}
	if w := put(true, body("ldap://elsewhere:389", idle)); w.Code == http.StatusForbidden {
		t.Errorf("a server administrator may change them: %d %s", w.Code, w.Body)
	}
}

func TestServerAdministratorsGroupMustKeepTheOneChangingIt(t *testing.T) {
	s := twoDirectories(t)
	put := func(dir, body string) *httptest.ResponseRecorder {
		return call(t, s, dir, "PUT", "/api/admin/server-admins", body)
	}
	if w := put("a", `{"directory":"b","groupDN":"cn=admins,ou=Group,dc=b,dc=com"}`); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "lose server administrator") {
		t.Errorf("moving it to a directory you aren't in: %d %s", w.Code, w.Body)
	}
	if w := put("a", `{"directory":"a","groupDN":""}`); w.Code != http.StatusBadRequest {
		t.Errorf("no group: %d", w.Code)
	}
	if w := put("a", `{"directory":"zzz","groupDN":"cn=x"}`); w.Code != http.StatusBadRequest {
		t.Errorf("unknown directory: %d", w.Code)
	}
	w := call(t, s, "a", "GET", "/api/admin/server-admins", "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"isDefault":true`) || !strings.Contains(w.Body.String(), `"directory":"a"`) {
		t.Errorf("by default it is the first directory's administrators: %d %s", w.Code, w.Body)
	}
}
