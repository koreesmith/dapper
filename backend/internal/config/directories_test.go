package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A settings.yaml written by 2.x: one directory, written flat.
const oldFile = `ldap:
  url: ldaps://ldap.example.org:636
  startTLS: false
  skipVerify: false
  publicHost: ldap.example.org
  caFile: /data/ldap-ca.pem
  bindDN: cn=dapper,ou=services,dc=example,dc=org
  bindPassword: old-secret
users:
  baseDN: ou=People,dc=example,dc=org
  suspendedBaseDN: ou=Suspended,dc=example,dc=org
groups:
  baseDN: ou=Group,dc=example,dc=org
admin:
  groupDN: cn=admins,ou=Group,dc=example,dc=org
unix:
  enabled: true
  uidMin: 20000
  uidMax: 29999
mail:
  enabled: false
`

func openIn(t *testing.T, content string) (*Store, string) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("DAPPER_DATA_DIR", dir)
	if content != "" {
		if err := os.WriteFile(filepath.Join(dir, "settings.yaml"), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	s, err := Open("")
	if err != nil {
		t.Fatal(err)
	}
	return s, dir
}

func TestSuffixOf(t *testing.T) {
	for in, want := range map[string]string{
		"ou=People,dc=example,dc=com": "dc=example,dc=com",
		"dc=example, dc=com":          "dc=example,dc=com",
		"cn=x,ou=y,o=acme":            "",
		"ou=dc=odd,dc=a,DC=b":         "dc=a,DC=b",
		"":                            "",
	} {
		if got := SuffixOf(in); got != want {
			t.Errorf("SuffixOf(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPre3SettingsBecomeOneDirectory(t *testing.T) {
	s, dir := openIn(t, oldFile)
	c := s.Get()
	if len(c.Directories) != 1 || c.Directories[0].ID != DefaultDirectoryID {
		t.Fatalf("a 2.x file must become one directory: %+v", c.Directories)
	}
	d := c.Directories[0]
	if d.Suffix != "dc=example,dc=org" || d.Name != "dc=example,dc=org" || d.BindPassword != "old-secret" {
		t.Fatalf("lifted directory wrong: %+v", d)
	}
	// The flat fields behave exactly as before.
	if c.LDAP.BindDN != "cn=dapper,ou=services,dc=example,dc=org" || c.LDAP.BindPassword != "old-secret" ||
		c.LDAP.URL != "ldaps://ldap.example.org:636" || c.LDAP.PublicHost != "ldap.example.org" || c.LDAP.CAFile != "/data/ldap-ca.pem" {
		t.Fatalf("LDAP: %+v", c.LDAP)
	}
	if c.Users.BaseDN != "ou=People,dc=example,dc=org" || c.Users.SuspendedBaseDN != "ou=Suspended,dc=example,dc=org" ||
		c.Groups.BaseDN != "ou=Group,dc=example,dc=org" || c.Admin.GroupDN != "cn=admins,ou=Group,dc=example,dc=org" ||
		!c.Unix.Enabled || c.Unix.UIDMin != 20000 || c.Unix.UIDMax != 29999 {
		t.Fatalf("settings changed by the upgrade: %+v", c.Settings)
	}
	if !s.Configured() {
		t.Fatal("an upgraded install must still be configured")
	}
	// Opening alone doesn't rewrite the file, but the old one is kept the moment it is lifted.
	if b, err := os.ReadFile(filepath.Join(dir, "settings.yaml.2x")); err != nil || string(b) != oldFile {
		t.Fatalf("the 2.x file should be copied aside unchanged: %v", err)
	}
	if st, _ := os.Stat(filepath.Join(dir, "settings.yaml.2x")); st.Mode().Perm() != 0o600 {
		t.Fatal("the copy holds a password: owner-only")
	}
}

func TestSavedFileHasTheNewShapeAndReloads(t *testing.T) {
	s, dir := openIn(t, oldFile)
	cfg := s.Merge(s.Get().Settings)
	cfg.Password.MinLength = 12
	if err := s.Save(cfg); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(dir, "settings.yaml"))
	text := string(b)
	if !strings.Contains(text, "directories:") || !strings.Contains(text, "id: default") {
		t.Fatalf("expected a directories list:\n%s", text)
	}
	// The account moved into the directory; the shared connection keeps no account of its own.
	if strings.Count(text, "bindPassword") != 1 {
		t.Fatalf("the service account password should be written once, in the directory:\n%s", text)
	}
	if strings.Contains(text, "\nusers:") || strings.Contains(text, "\ngroups:") || strings.Contains(text, "\nunix:") {
		t.Fatalf("pre-3.0 top-level sections must not be written back:\n%s", text)
	}
	if st, _ := os.Stat(filepath.Join(dir, "settings.yaml")); st.Mode().Perm() != 0o600 {
		t.Fatal("settings must be owner-only")
	}
	s2, _ := Open("")
	c := s2.Get()
	if c.Password.MinLength != 12 || c.LDAP.BindPassword != "old-secret" || c.Users.BaseDN != "ou=People,dc=example,dc=org" || len(c.Directories) != 1 {
		t.Fatalf("reload lost something: %+v", c.Settings)
	}
	// Saving again does not touch the kept 2.x copy.
	if b, _ := os.ReadFile(filepath.Join(dir, "settings.yaml.2x")); string(b) != oldFile {
		t.Fatal("the kept 2.x file must stay as it was")
	}
}

func TestSecondDirectoryHasItsOwnSettings(t *testing.T) {
	s, _ := openIn(t, oldFile)
	cur := s.Get()
	cfg := s.Merge(cur.Settings)
	cfg.Directories = append(append([]Directory(nil), cfg.Directories...), Directory{
		ID: "acme", Name: "Acme", Suffix: "dc=acme,dc=com",
		BindDN: "cn=dapper,ou=services,dc=acme,dc=com", BindPassword: "acme-secret",
		Users:  Users{BaseDN: "ou=People,dc=acme,dc=com"},
		Groups: Groups{BaseDN: "ou=Group,dc=acme,dc=com"},
		Admin:  Admin{GroupDN: "cn=admins,ou=Group,dc=acme,dc=com"},
	})
	if err := s.Save(cfg); err != nil {
		t.Fatal(err)
	}

	s2, _ := Open("")
	if got := s2.Directories(); len(got) != 2 || got[1].ID != "acme" || got[1].Name != "Acme" {
		t.Fatalf("directory list: %+v", got)
	}
	a, ok := s2.View("acme")
	if !ok || a.Users.BaseDN != "ou=People,dc=acme,dc=com" || a.LDAP.BindPassword != "acme-secret" || a.Dir != "acme" {
		t.Fatalf("acme view: ok=%v %+v", ok, a)
	}
	// Defaults are filled in for a directory that only set a few things.
	if a.Users.RDNAttribute != "uid" || a.Unix.UIDMin != 10000 {
		t.Fatalf("defaults missing in the second directory's view: %+v", a.Users)
	}
	// The shared connection is the same for every directory.
	if a.LDAP.URL != "ldaps://ldap.example.org:636" || a.Session != s2.Get().Session {
		t.Fatalf("shared settings differ: %+v", a.LDAP)
	}
	// Code that doesn't know about directories still gets the first one, and nothing leaks across.
	g := s2.Get()
	if g.Dir != DefaultDirectoryID || g.Users.BaseDN != "ou=People,dc=example,dc=org" || g.LDAP.BindPassword != "old-secret" {
		t.Fatalf("Get must stay the first directory: %+v", g.Settings)
	}
	if d, _ := s2.View(DefaultDirectoryID); d.Admin.GroupDN != "cn=admins,ou=Group,dc=example,dc=org" {
		t.Fatalf("first directory changed: %+v", d.Admin)
	}
}

func TestSavingOneDirectoryLeavesTheOthersAlone(t *testing.T) {
	s, _ := openIn(t, oldFile)
	cfg := s.Merge(s.Get().Settings)
	cfg.Directories = append(append([]Directory(nil), cfg.Directories...), Directory{
		ID: "acme", Name: "Acme", Suffix: "dc=acme,dc=com", BindDN: "cn=svc,dc=acme,dc=com", BindPassword: "acme-secret",
		Users: Users{BaseDN: "ou=People,dc=acme,dc=com"}, Admin: Admin{GroupDN: "cn=a,dc=acme,dc=com"},
	})
	if err := s.Save(cfg); err != nil {
		t.Fatal(err)
	}
	// Change acme through its own view; a blank password keeps the saved one.
	in := Settings{LDAP: LDAP{URL: "ldaps://ldap.example.org:636", BindDN: "cn=svc,dc=acme,dc=com"},
		Users: Users{BaseDN: "ou=Staff,dc=acme,dc=com"}, Admin: Admin{GroupDN: "cn=a,dc=acme,dc=com"}}
	next, ok := s.MergeFor("acme", in)
	if !ok {
		t.Fatal("acme should exist")
	}
	if next.LDAP.BindPassword != "acme-secret" || next.Dir != "acme" {
		t.Fatalf("merge for acme: %+v", next.LDAP)
	}
	if err := s.Save(next); err != nil {
		t.Fatal(err)
	}
	a, _ := s.View("acme")
	f, _ := s.View(DefaultDirectoryID)
	if a.Users.BaseDN != "ou=Staff,dc=acme,dc=com" || f.Users.BaseDN != "ou=People,dc=example,dc=org" || f.LDAP.BindPassword != "old-secret" {
		t.Fatalf("a save for one directory changed another: acme=%+v default=%+v", a.Users, f.Users)
	}
	if s.Get().Dir != DefaultDirectoryID {
		t.Fatal("Get must still be the first directory after saving another")
	}
}

func TestUnknownDirectory(t *testing.T) {
	s, _ := openIn(t, oldFile)
	if _, ok := s.View("nope"); ok {
		t.Fatal("an unknown directory must not resolve")
	}
	if _, ok := s.MergeFor("nope", Settings{}); ok {
		t.Fatal("an unknown directory must not merge")
	}
}

func TestEnvironmentLocksApplyToTheFirstDirectoryOnly(t *testing.T) {
	t.Setenv("DAPPER_USERS_BASE_DN", "ou=Env,dc=example,dc=org")
	s, _ := openIn(t, oldFile)
	if s.Get().Users.BaseDN != "ou=Env,dc=example,dc=org" || !s.Locked()["users.baseDN"] {
		t.Fatal("env should override the first directory")
	}
	cfg := s.Merge(s.Get().Settings)
	cfg.Directories = append(append([]Directory(nil), cfg.Directories...), Directory{
		ID: "acme", Suffix: "dc=acme,dc=com", BindDN: "cn=svc", BindPassword: "p",
		Users: Users{BaseDN: "ou=People,dc=acme,dc=com"}, Admin: Admin{GroupDN: "cn=a,dc=acme,dc=com"},
	})
	if err := s.Save(cfg); err != nil {
		t.Fatal(err)
	}
	next, _ := s.MergeFor("acme", Settings{LDAP: LDAP{URL: "ldaps://ldap.example.org:636", BindDN: "cn=svc"},
		Users: Users{BaseDN: "ou=Changed,dc=acme,dc=com"}, Admin: Admin{GroupDN: "cn=a,dc=acme,dc=com"}})
	if next.Users.BaseDN != "ou=Changed,dc=acme,dc=com" {
		t.Fatal("a locked setting belongs to the first directory; acme must be editable")
	}
}

func TestNewInstallCreatesTheFirstDirectoryOnSave(t *testing.T) {
	s, dir := openIn(t, "")
	if len(s.Get().Directories) != 0 || s.Configured() {
		t.Fatal("a blank install has no directories")
	}
	cfg := s.Merge(Settings{
		LDAP:  LDAP{URL: "ldaps://x:636", BindDN: "cn=svc,dc=x,dc=org", BindPassword: "secret"},
		Users: Users{BaseDN: "ou=People,dc=x,dc=org"}, Admin: Admin{GroupDN: "cn=admins,dc=x,dc=org"},
	})
	if err := s.Save(cfg); err != nil {
		t.Fatal(err)
	}
	c := s.Get()
	if len(c.Directories) != 1 || c.Dir != DefaultDirectoryID || c.Directories[0].Suffix != "dc=x,dc=org" {
		t.Fatalf("first save should create the directory: %+v", c.Directories)
	}
	if _, err := os.Stat(filepath.Join(dir, "settings.yaml.2x")); err == nil {
		t.Fatal("nothing to keep on a new install")
	}
}
