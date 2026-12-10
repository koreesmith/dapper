package api

import (
	"archive/tar"
	"compress/gzip"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeArchive(t *testing.T, path string, files [][2]string) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zw := gzip.NewWriter(f)
	tw := tar.NewWriter(zw)
	for _, kv := range files {
		if err := tw.WriteHeader(&tar.Header{Name: kv[0], Mode: 0o600, Size: int64(len(kv[1]))}); err != nil {
			t.Fatal(err)
		}
		_, _ = tw.Write([]byte(kv[1]))
	}
	tw.Close()
	zw.Close()
}

const twoDBManifest = "created=2026-12-10T10:00:00Z\nkind=manual\nscope=server\ndatabase1=dc=a,dc=com\nentries1=12\ndatabase2=dc=b,dc=com\nentries2=3\n"

func TestParseManifest(t *testing.T) {
	m := parseManifest(twoDBManifest)
	if m.scope != "server" || len(m.databases) != 2 || m.databases[1].suffix != "dc=b,dc=com" || m.databases[1].entries != 3 || m.databases[0].entries != 12 {
		t.Fatalf("%+v", m)
	}
	// A 2.x manifest has no scope: it is a server backup of one database.
	old := parseManifest("created=2026-11-01T00:00:00Z\nkind=scheduled\ndatabase1=dc=x,dc=org\nentries1=7\n")
	if old.scope != "server" || len(old.databases) != 1 || old.databases[0].suffix != "dc=x,dc=org" {
		t.Fatalf("old: %+v", old)
	}
	if m := parseManifest(""); len(m.databases) != 0 || m.scope != "server" {
		t.Fatalf("empty: %+v", m)
	}
}

func TestReadManifestFromBothArchiveLayouts(t *testing.T) {
	dir := t.TempDir()
	first := filepath.Join(dir, "new.tar.gz")
	writeArchive(t, first, [][2]string{{"manifest", twoDBManifest}, {"config.ldif", "x"}, {"data-1.ldif", strings.Repeat("y", 5000)}})
	last := filepath.Join(dir, "old.tar.gz")
	writeArchive(t, last, [][2]string{{"./config.ldif", "x"}, {"./data-1.ldif", strings.Repeat("y", 5000)}, {"./manifest", twoDBManifest}})
	for _, p := range []string{first, last} {
		if m := readManifest(p); len(m.databases) != 2 {
			t.Errorf("%s: %+v", p, m)
		}
	}
	if m := readManifest(filepath.Join(dir, "missing")); len(m.databases) != 0 {
		t.Errorf("a missing file is simply empty: %+v", m)
	}
	junk := filepath.Join(dir, "junk.tar.gz")
	_ = os.WriteFile(junk, []byte("not an archive"), 0o600)
	if m := readManifest(junk); len(m.databases) != 0 {
		t.Errorf("junk: %+v", m)
	}
}

func TestBackupNames(t *testing.T) {
	for _, n := range []string{"dapper-ldap-manual-20261210-100000.tar.gz", "dapper-ldap-pre-restore-20261210-100000.tar.gz", "dapper-ldap-dir-20261210-100000-dc-b-dc-com.tar.gz"} {
		if !validBackupName(n) {
			t.Errorf("%s should be valid", n)
		}
	}
	for _, n := range []string{"../etc/passwd", "dapper-ldap-dir-20261210-100000-../x.tar.gz", "dapper-ldap-dir-20261210-100000-DC.tar.gz", "other.tar.gz", "dapper-ldap-dir-20261210-100000-.tar.gz"} {
		if validBackupName(n) {
			t.Errorf("%s must be refused", n)
		}
	}
}

func TestBackupsAreListedByDirectoryAndAskedForPerDirectory(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("DAPPER_BACKUP_DIR", dir)
	s := twoDirectories(t)
	s.store.Get().LDAP.PublicHost = "ldap.example.org"
	writeArchive(t, filepath.Join(dir, "dapper-ldap-manual-20261210-100000.tar.gz"), [][2]string{{"manifest", twoDBManifest}})
	writeArchive(t, filepath.Join(dir, "dapper-ldap-dir-20261210-110000-dc-b-dc-com.tar.gz"),
		[][2]string{{"manifest", "kind=manual\nscope=directory\ndatabase1=dc=b,dc=com\nentries1=3\n"}})
	_ = os.WriteFile(filepath.Join(dir, "status.json"), []byte(`{}`), 0o600)

	w := call(t, s, "a", "GET", "/api/admin/backups", "")
	var out struct {
		Backups []backupInfo
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || len(out.Backups) != 2 {
		t.Fatalf("%v %s", err, w.Body)
	}
	one, all := out.Backups[0], out.Backups[1] // newest first
	if one.Kind != "directory" || one.Scope != "directory" || len(one.Directories) != 1 || one.Directories[0].Name != "Beta" || one.Directories[0].Entries != 3 {
		t.Errorf("directory backup: %+v", one)
	}
	if all.Kind != "manual" || all.Scope != "server" || len(all.Directories) != 2 || all.Directories[0].Name != "Alpha" {
		t.Errorf("server backup: %+v", all)
	}

	// Ask for one directory: the request file names its base name.
	if w := call(t, s, "a", "POST", "/api/admin/backups", `{"directory":"b"}`); w.Code != http.StatusAccepted {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "request")); string(b) != "dc=b,dc=com" {
		t.Errorf("the request names the directory: %q", b)
	}
	_ = os.Remove(filepath.Join(dir, "request"))
	if w := call(t, s, "a", "POST", "/api/admin/backups", `{"directory":"nope"}`); w.Code != http.StatusBadRequest {
		t.Errorf("unknown directory: %d", w.Code)
	}
	if _, err := os.Stat(filepath.Join(dir, "request")); err == nil {
		t.Error("a refused request must not leave a request behind")
	}
	// Nothing named: the whole server, an empty request.
	if w := call(t, s, "a", "POST", "/api/admin/backups", ""); w.Code != http.StatusAccepted {
		t.Fatalf("%d", w.Code)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "request")); len(b) != 0 {
		t.Errorf("a whole-server request is empty: %q", b)
	}
}
