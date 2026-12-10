package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	auditrec "github.com/koreesmith/dapper/backend/internal/audit"
	"github.com/koreesmith/dapper/backend/internal/session"
)

// withAuditLog points the package's audit log at a temporary one for a test.
func withAuditLog(t *testing.T) {
	t.Helper()
	old := auditLog
	l, err := auditrec.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	auditLog = l
	t.Cleanup(func() { l.Close(); auditLog = old })
}

func activityFor(t *testing.T, s *Server, dir string, server bool, query string) (targets []string, body string) {
	t.Helper()
	w := callRole(t, s, dir, true, server, "GET", "/api/admin/audit"+query)
	if w.Code != http.StatusOK {
		t.Fatalf("%s: %d %s", query, w.Code, w.Body)
	}
	var out struct {
		Events []struct {
			Target, Directory string
		}
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	for _, e := range out.Events {
		targets = append(targets, e.Target)
	}
	return targets, w.Body.String()
}

func TestActivityShowsEachDirectoryItsOwnRecords(t *testing.T) {
	withAuditLog(t)
	s := twoDirectories(t) // "a" is the first directory
	sa := &session.Session{DN: "uid=ann," + aPeople, Dir: "a"}
	sb := &session.Session{DN: "uid=bob," + bPeople, Dir: "b"}
	audit(sa, "user.create", "in-a")
	audit(sb, "user.create", "in-b")
	audit(sb, "backup.request", "server-thing") // a server-wide action, whichever directory the administrator was in
	auditIn("b", nil, "login.failed", "failed-in-b")
	audit(nil, "login.failed", "unknown-directory")                                          // names no directory
	auditLog.Add(auditrec.Event{Actor: "uid=old", Action: "user.create", Target: "from-2x"}) // before there were directories

	has := func(list []string, want ...string) {
		t.Helper()
		got := strings.Join(list, ",")
		for _, w := range want {
			if !strings.Contains(got, w) {
				t.Errorf("want %q in %v", w, list)
			}
		}
	}
	lacks := func(list []string, not ...string) {
		t.Helper()
		got := strings.Join(list, ",")
		for _, n := range not {
			if strings.Contains(got, n) {
				t.Errorf("%q must not be in %v", n, list)
			}
		}
	}

	a, _ := activityFor(t, s, "a", false, "")
	has(a, "in-a", "from-2x")
	lacks(a, "in-b", "failed-in-b", "server-thing", "unknown-directory")

	b, _ := activityFor(t, s, "b", false, "")
	has(b, "in-b", "failed-in-b")
	lacks(b, "in-a", "from-2x", "server-thing", "unknown-directory")

	// A directory administrator can't widen the view by asking.
	b, _ = activityFor(t, s, "b", false, "?directory=a")
	lacks(b, "in-a", "from-2x")
	b, _ = activityFor(t, s, "b", false, "?directory=*")
	lacks(b, "server-thing")

	all, body := activityFor(t, s, "a", true, "")
	has(all, "in-a", "in-b", "server-thing", "from-2x", "unknown-directory")
	if !strings.Contains(body, `"directories"`) {
		t.Error("a server administrator is told the directories to filter by")
	}
	if _, body := activityFor(t, s, "b", false, ""); strings.Contains(body, `"directories"`) {
		t.Error("a directory administrator is not")
	}
	one, _ := activityFor(t, s, "a", true, "?directory=b")
	has(one, "in-b", "failed-in-b")
	lacks(one, "in-a", "server-thing")
	srv, _ := activityFor(t, s, "a", true, "?directory=*")
	has(srv, "server-thing", "unknown-directory")
	lacks(srv, "in-a", "in-b")
	first, _ := activityFor(t, s, "a", true, "?directory=a")
	has(first, "in-a", "from-2x")

	// The download follows the same rules and names the directory.
	w := callRole(t, s, "b", true, false, "GET", "/api/admin/audit?format=csv")
	if !strings.Contains(w.Body.String(), ",directory") || !strings.Contains(w.Body.String(), "Beta") || strings.Contains(w.Body.String(), "in-a") {
		t.Errorf("csv: %s", w.Body)
	}
}

func TestServerWideActionsAreRecognised(t *testing.T) {
	for _, a := range []string{"directory.create", "directories.sign-in-list", "backup.request", "mail.update", "mail.test", "settings.ca.update", "server.apply", "server-admins.set", "overlays.unlock", "migration.copy", "setup.complete"} {
		if !serverWideAction(a) {
			t.Errorf("%s concerns the whole server", a)
		}
	}
	for _, a := range []string{"user.create", "group.delete", "settings.update", "serviceaccount.create", "login", "password.reset", "mail.reminders.run", "reminder.sent"} {
		if serverWideAction(a) {
			t.Errorf("%s concerns one directory", a)
		}
	}
}

func TestServerPageWorksOnTheNamedDirectory(t *testing.T) {
	s := twoDirectories(t)
	get := func(dir string, server bool, path string) (int, map[string]any) {
		w := callRole(t, s, dir, true, server, "GET", path)
		var out map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}
	note := func(out map[string]any) map[string]any {
		n, _ := out["directory"].(map[string]any)
		return n
	}
	code, out := get("a", true, "/api/admin/overlays")
	if code != http.StatusOK || note(out)["id"] != "a" || note(out)["name"] != "Alpha" || note(out)["suffix"] != "dc=a,dc=com" {
		t.Fatalf("by default the directory signed in to: %d %v", code, out)
	}
	code, out = get("a", true, "/api/admin/overlays?directory=b")
	if code != http.StatusOK || note(out)["id"] != "b" || note(out)["name"] != "Beta" || note(out)["suffix"] != "dc=b,dc=com" {
		t.Fatalf("a named directory: %d %v", code, out)
	}
	if code, _ := get("a", true, "/api/admin/overlays?directory=nope"); code != http.StatusBadRequest {
		t.Errorf("an unknown directory: %d", code)
	}
	// Naming a directory is a server administrator's privilege, not a way for a directory administrator in.
	for _, path := range []string{"/api/admin/overlays?directory=b", "/api/admin/server/config?directory=b"} {
		if code, _ := get("a", false, path); code != http.StatusForbidden {
			t.Errorf("%s as a directory administrator: %d", path, code)
		}
	}
}
