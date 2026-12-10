package api

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/koreesmith/dapper/backend/internal/config"
)

func TestDirectoryIDFor(t *testing.T) {
	for _, c := range []struct {
		domain string
		taken  []string
		want   string
	}{
		{"example.org", nil, "example-org"},
		{" Example.ORG ", nil, "example-org"},
		{"example.org", []string{"default", "example-org"}, "example-org-2"},
		{"example.org", []string{"example-org", "example-org-2", "EXAMPLE-ORG-3"}, "example-org-4"},
		{"a.b", nil, "a-b"},
	} {
		if got := directoryIDFor(c.domain, c.taken); got != c.want {
			t.Errorf("directoryIDFor(%q, %v) = %q, want %q", c.domain, c.taken, got, c.want)
		}
	}
	long := strings.Repeat("abcdefghi.", 8) + "org"
	id := directoryIDFor(long, nil)
	if !directoryIDRE.MatchString(id) || strings.HasSuffix(id, "-") {
		t.Errorf("a long domain must still give a usable name, got %q", id)
	}
	// What the name is used for: a folder name the server image accepts.
	if id := directoryIDFor("my-site.example.org", nil); !directoryIDRE.MatchString(id) {
		t.Errorf("%q is not usable as a folder name", id)
	}
}

func TestCheckNewSuffix(t *testing.T) {
	existing := []config.DirectoryInfo{
		{ID: "default", Name: "Acme", Suffix: "dc=acme,dc=com"},
		{ID: "ext", Name: "Old", Suffix: ""}, // a server whose suffix isn't known doesn't count
	}
	if err := checkNewSuffix("dc=other,dc=org", existing); err != nil {
		t.Errorf("a different domain is fine: %v", err)
	}
	for suffix, want := range map[string]string{
		"dc=acme,dc=com":       "already manages",
		"DC=ACME, DC=com":      "already manages",
		"dc=hr,dc=acme,dc=com": "overlaps",
		"dc=com":               "overlaps",
	} {
		err := checkNewSuffix(suffix, existing)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: want an error containing %q, got %v", suffix, want, err)
		}
	}
	if err := checkNewSuffix("dc=xacme,dc=com", existing); err != nil {
		t.Errorf("a look-alike is a different directory: %v", err)
	}
}

func TestCheckRemovableAndConfirmation(t *testing.T) {
	two := []config.DirectoryInfo{{ID: "a", Name: "Alpha", Suffix: "dc=a,dc=com"}, {ID: "b", Name: "Beta Inc", Suffix: "dc=b,dc=com"}}
	if err := checkRemovable("b", "a", two); err != nil {
		t.Errorf("removing another directory is allowed: %v", err)
	}
	if err := checkRemovable("a", "a", two); err == nil || !strings.Contains(err.Error(), "signed in") {
		t.Errorf("can't remove the one you are in: %v", err)
	}
	if err := checkRemovable("nope", "a", two); err == nil {
		t.Error("unknown directory")
	}
	if err := checkRemovable("a", "b", two[:1]); err == nil || !strings.Contains(err.Error(), "only directory") {
		t.Errorf("the last directory can't go: %v", err)
	}
	for typed, want := range map[string]bool{
		"Beta Inc": true, " beta inc ": true, "DC=B,DC=COM": true, "dc=b,dc=com": true,
		"": false, "Beta": false, "Alpha": false, "dc=a,dc=com": false,
	} {
		if got := confirmsName(typed, two[1]); got != want {
			t.Errorf("confirmsName(%q) = %v, want %v", typed, got, want)
		}
	}
}

// fakeServer plays the directory server image: it answers requests left in the handoff folder.
func fakeServer(t *testing.T, dir string, answer func(req string) (done string, failed string)) (stop func()) {
	t.Helper()
	quit := make(chan struct{})
	go func() {
		for {
			select {
			case <-quit:
				return
			default:
			}
			es, _ := os.ReadDir(dir)
			for _, e := range es {
				n := e.Name()
				if !strings.HasPrefix(n, "db-") || strings.HasSuffix(n, ".done") || strings.HasSuffix(n, ".failed") {
					continue
				}
				done, failed := answer(n)
				if failed != "" {
					_ = os.WriteFile(filepath.Join(dir, n+".failed"), []byte(failed), 0o660)
				} else {
					_ = os.WriteFile(filepath.Join(dir, n+".done"), []byte(done), 0o660)
				}
				_ = os.Remove(filepath.Join(dir, n))
			}
			time.Sleep(20 * time.Millisecond)
		}
	}()
	return func() { close(quit) }
}

func TestAskForFolder(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("DAPPER_HANDOFF_DIR", dir)

	stop := fakeServer(t, dir, func(req string) (string, string) {
		if req == "db-create-bad" {
			return "", "disk full"
		}
		return "/var/lib/ldap/" + strings.TrimPrefix(strings.TrimPrefix(req, "db-create-"), "db-remove-"), ""
	})
	defer stop()

	got, err := askForFolder("beta", 3*time.Second)
	if err != nil || got != "/var/lib/ldap/beta" {
		t.Fatalf("create: %q %v", got, err)
	}
	if _, err := askForFolder("bad", 3*time.Second); err == nil || !strings.Contains(err.Error(), "disk full") {
		t.Fatalf("the server's reason should come through: %v", err)
	}
	// Nothing is left behind in the shared folder.
	if es, _ := os.ReadDir(dir); len(es) != 0 {
		t.Fatalf("leftover files: %v", es)
	}
	// A name the image would refuse is never sent.
	for _, bad := range []string{"", "../x", "A", "a b", "a/b", "-a", strings.Repeat("a", 41)} {
		if _, err := askForFolder(bad, time.Second); err == nil {
			t.Errorf("%q should be refused before asking", bad)
		}
	}
	if es, _ := os.ReadDir(dir); len(es) != 0 {
		t.Fatalf("a refused name must not leave a request: %v", es)
	}
}

func TestAskForFolderWhenTheServerDoesNotAnswer(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("DAPPER_HANDOFF_DIR", dir)
	// A stale answer from an earlier attempt must not be taken for this one.
	_ = os.WriteFile(filepath.Join(dir, "db-create-beta.done"), []byte("/stale"), 0o660)
	_, err := askForFolder("beta", 300*time.Millisecond)
	if err == nil || !strings.Contains(err.Error(), "image updated") {
		t.Fatalf("an unanswered request should explain what to do: %v", err)
	}
	if es, _ := os.ReadDir(dir); len(es) != 0 {
		t.Fatalf("an unanswered request must be withdrawn: %v", es)
	}
}

func TestAskForFolderWhenTheFolderCannotBeWritten(t *testing.T) {
	t.Setenv("DAPPER_HANDOFF_DIR", filepath.Join(t.TempDir(), "missing"))
	if _, err := askForFolder("beta", time.Second); err == nil || !strings.Contains(err.Error(), "handoff volume") {
		t.Fatalf("%v", err)
	}
}

// ---- the handlers' refusals (nothing here reaches a directory server) ----

func newDirBody(domain string) string {
	return `{"organization":"Gamma Ltd","domain":"` + domain + `","admin":{"username":"gina","givenName":"Gina","sn":"Lee","password":"correct horse battery"},"features":{"memberOf":true,"refint":true},"confirmed":true}`
}

func TestAddingADirectoryIsRefusedUntilItCanWork(t *testing.T) {
	s := twoDirectories(t)

	// Not a Dapper-run server: no public host and not the bundled address.
	if w := call(t, s, "a", "POST", "/api/admin/directories", newDirBody("gamma.com")); w.Code != http.StatusConflict {
		t.Errorf("an external server can't add directories: %d %s", w.Code, w.Body)
	}
	s.store.Get().LDAP.PublicHost = "ldap.example.org" // now it is
	// Needs the unlocked server settings.
	if w := call(t, s, "a", "POST", "/api/admin/directories", newDirBody("gamma.com")); w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "Unlock") {
		t.Errorf("locked settings: %d %s", w.Code, w.Body)
	}
	// Must be approved first, and have a first administrator.
	if w := call(t, s, "a", "POST", "/api/admin/directories", strings.Replace(newDirBody("gamma.com"), `"confirmed":true`, `"confirmed":false`, 1)); w.Code != http.StatusBadRequest {
		t.Errorf("unapproved: %d %s", w.Code, w.Body)
	}
	if w := call(t, s, "a", "POST", "/api/admin/directories", strings.Replace(newDirBody("gamma.com"), `"username":"gina"`, `"username":""`, 1)); w.Code != http.StatusBadRequest {
		t.Errorf("no administrator: %d %s", w.Code, w.Body)
	}
	if len(s.store.Directories()) != 2 {
		t.Fatal("a refused request must change nothing")
	}
}

func TestDirectoryPreviewNamesTheDirectoryAndRefusesClashes(t *testing.T) {
	s := twoDirectories(t)
	w := call(t, s, "a", "POST", "/api/admin/directories/preview", newDirBody("gamma.com"))
	var out struct {
		ID, Suffix string
		Plan       []string
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if out.ID != "gamma-com" || out.Suffix != "dc=gamma,dc=com" || len(out.Plan) < 5 || !strings.Contains(out.Plan[0], "/var/lib/ldap/gamma-com") {
		t.Fatalf("preview: %+v", out)
	}
	for _, domain := range []string{"a.com", "hr.a.com", "b.com"} {
		w := call(t, s, "a", "POST", "/api/admin/directories/preview", newDirBody(domain))
		if w.Code != http.StatusBadRequest {
			t.Errorf("%s clashes with an existing directory: %d %s", domain, w.Code, w.Body)
		}
	}
	if w := call(t, s, "a", "POST", "/api/admin/directories/preview", newDirBody("nodots")); w.Code != http.StatusBadRequest {
		t.Errorf("a bad domain: %d %s", w.Code, w.Body)
	}
}

func TestRemovingADirectoryIsGuarded(t *testing.T) {
	s := twoDirectories(t)
	del := func(dir, body string) (int, string) {
		w := call(t, s, dir, "DELETE", "/api/admin/directories", body)
		return w.Code, w.Body.String()
	}
	if c, b := del("a", `{"id":"a","confirm":"Alpha"}`); c != http.StatusBadRequest || !strings.Contains(b, "signed in") {
		t.Errorf("the directory you are in: %d %s", c, b)
	}
	if c, b := del("a", `{"id":"nope","confirm":"x"}`); c != http.StatusBadRequest {
		t.Errorf("unknown: %d %s", c, b)
	}
	if c, b := del("a", `{"id":"b","confirm":"Beta, probably"}`); c != http.StatusBadRequest || !strings.Contains(b, "exactly") {
		t.Errorf("wrong confirmation: %d %s", c, b)
	}
	if c, b := del("a", `{"id":"b","confirm":""}`); c != http.StatusBadRequest {
		t.Errorf("empty confirmation: %d %s", c, b)
	}
	// Right words, but the server settings are locked.
	if c, b := del("a", `{"id":"b","confirm":"beta"}`); c != http.StatusForbidden || !strings.Contains(b, "Unlock") {
		t.Errorf("locked settings: %d %s", c, b)
	}
	if len(s.store.Directories()) != 2 {
		t.Fatal("every refusal must leave both directories in place")
	}
	// Preview applies the same first checks.
	if w := call(t, s, "a", "GET", "/api/admin/directories/remove?id=a", ""); w.Code != http.StatusBadRequest {
		t.Errorf("preview of own directory: %d", w.Code)
	}
}

func TestListingDirectories(t *testing.T) {
	s := twoDirectories(t)
	if err := s.store.SetServerAdmins("b", "cn=admins,ou=Group,dc=b,dc=com"); err != nil { // so that someone in b may ask
		t.Fatal(err)
	}
	w := call(t, s, "b", "GET", "/api/admin/directories", "")
	var out struct {
		Enabled     bool
		Unlocked    bool
		Directories []struct {
			ID, Name, Suffix string
			Current          bool
		}
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || len(out.Directories) != 2 {
		t.Fatalf("%v %s", err, w.Body)
	}
	if out.Enabled || out.Unlocked {
		t.Errorf("not a Dapper-run server and locked: %+v", out)
	}
	if out.Directories[0].Current || !out.Directories[1].Current || out.Directories[1].Suffix != "dc=b,dc=com" {
		t.Errorf("the signed-in directory is marked: %+v", out.Directories)
	}
	// Only administrators may ask.
	if w := call(t, s, "-", "GET", "/api/admin/directories", ""); w.Code != http.StatusUnauthorized {
		t.Errorf("signed out: %d", w.Code)
	}
}

func TestNewDirectoryConfigKeepsWhatIsShared(t *testing.T) {
	s := twoDirectories(t)
	cur := s.store.Get()
	cur.Session.IdleTimeout = 7 * time.Minute
	cur.LDAP.PublicHost, cur.LDAP.CAFile = "ldap.example.org", "/data/ldap-ca.pem"
	req := bundledRequest{Organization: "Gamma", Domain: "gamma.com"}
	req.Settings.Session.IdleMinutes, req.Settings.Session.MaxHours = 99, 99 // what the form held: must be ignored
	req.Settings.Password.MinLength = 11
	_, st, err := bundledLayout(req)
	if err != nil {
		t.Fatal(err)
	}
	cfg := s.newDirectoryConfig(st, "gamma-com", "Gamma", "dc=gamma,dc=com")
	if cfg.Session.IdleTimeout != 7*time.Minute {
		t.Errorf("sessions are shared by every directory: %v", cfg.Session.IdleTimeout)
	}
	if cfg.LDAP.PublicHost != "ldap.example.org" || cfg.LDAP.CAFile != "/data/ldap-ca.pem" {
		t.Errorf("the server's name and certificate are shared: %+v", cfg.LDAP)
	}
	if cfg.Dir != "gamma-com" || len(cfg.Directories) != 3 || cfg.Directories[2].Suffix != "dc=gamma,dc=com" || cfg.Directories[2].Name != "Gamma" {
		t.Errorf("the list: dir=%q %+v", cfg.Dir, cfg.Directories)
	}
	if cfg.Users.BaseDN != "ou=people,dc=gamma,dc=com" || cfg.LDAP.BindDN != "cn=admin,dc=gamma,dc=com" || cfg.Password.MinLength != 11 {
		t.Errorf("the new directory's own settings: %+v %+v", cfg.Users, cfg.LDAP)
	}
	if cfg.Directories[0].Users.BaseDN != "ou=People,dc=a,dc=com" {
		t.Error("the other directories must not change")
	}
	if err := cfg.Validate(); err != nil {
		t.Errorf("the configuration must be valid: %v", err)
	}
}
