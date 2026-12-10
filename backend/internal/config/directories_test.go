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

func dirFor(id, suffix string) Directory {
	return Directory{
		ID: id, Name: id, Suffix: suffix, BindDN: "cn=svc," + suffix, BindPassword: "p",
		Users:  Users{BaseDN: "ou=People," + suffix},
		Groups: Groups{BaseDN: "ou=Group," + suffix},
		Admin:  Admin{GroupDN: "cn=admins,ou=Group," + suffix},
	}
}

func TestDirectoryListIsValidated(t *testing.T) {
	good := []Directory{dirFor("a", "dc=a,dc=com"), dirFor("b", "dc=b,dc=com")}
	if err := validateDirectories(good); err != nil {
		t.Fatalf("a good list: %v", err)
	}

	bad := func(name string, mutate func(l []Directory), want string) {
		t.Helper()
		l := append([]Directory(nil), good...)
		mutate(l)
		err := validateDirectories(l)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: want an error mentioning %q, got %v", name, want, err)
		}
	}
	bad("same name", func(l []Directory) { l[1].ID = "A" }, "two directories")
	bad("no name", func(l []Directory) { l[1].ID = "" }, "short name")
	bad("name with a slash", func(l []Directory) { l[1].ID = "x/y" }, "short name")
	bad("same suffix", func(l []Directory) { l[1] = dirFor("b", "dc=a,dc=com") }, "overlap")
	bad("nested suffix", func(l []Directory) { l[1] = dirFor("b", "dc=hr,dc=a,dc=com") }, "overlap")
	bad("parent suffix", func(l []Directory) { l[1] = dirFor("c", "dc=com") }, "overlap")
	bad("users container in the other directory", func(l []Directory) { l[1].Users.BaseDN = "ou=People,dc=a,dc=com" }, "must be inside")
	bad("groups container in the other directory", func(l []Directory) { l[1].Groups.BaseDN = "ou=Group,dc=a,dc=com" }, "must be inside")
	bad("admin group in the other directory", func(l []Directory) { l[1].Admin.GroupDN = "cn=admins,ou=Group,dc=a,dc=com" }, "must be inside")
	bad("suspended container in the other directory", func(l []Directory) { l[1].Users.SuspendedBaseDN = "ou=Suspended,dc=a,dc=com" }, "must be inside")
	bad("look-alike suffix", func(l []Directory) { l[1].Users.BaseDN = "ou=People,dc=xb,dc=com" }, "must be inside")
	bad("not a name", func(l []Directory) { l[1].Suffix = "not a dn" }, "isn't a valid")

	// Spacing and case in the suffix don't matter.
	l := append([]Directory(nil), good...)
	l[1].Users.BaseDN = "OU=People, DC=B, DC=com"
	if err := validateDirectories(l); err != nil {
		t.Errorf("DN spelling must not matter: %v", err)
	}
}

func TestOneDirectoryKeepsAWorkingTwoXSetupSavable(t *testing.T) {
	// A 2.x install whose containers are not all under the suffix taken from the users container must
	// still be able to save its settings; the containment rule is for telling directories apart.
	s, _ := openIn(t, strings.Replace(oldFile, "baseDN: ou=Group,dc=example,dc=org", "baseDN: ou=Group,o=elsewhere", 1))
	if err := s.Save(s.Merge(s.Get().Settings)); err != nil {
		t.Fatalf("an unusual single-directory setup must stay savable: %v", err)
	}
}

func TestSaveRefusesADirectoryThatReachesIntoAnother(t *testing.T) {
	s, _ := openIn(t, oldFile)
	cfg := s.Merge(s.Get().Settings)
	other := dirFor("acme", "dc=acme,dc=com")
	other.Users.BaseDN = "ou=People,dc=example,dc=org" // the first directory's people
	cfg.Directories = append(append([]Directory(nil), cfg.Directories...), other)
	err := s.Save(cfg)
	if err == nil || !strings.Contains(err.Error(), "must be inside") {
		t.Fatalf("saving must refuse a directory pointing at another: %v", err)
	}
	if len(s.Get().Directories) != 1 {
		t.Fatal("a refused save must change nothing")
	}
}

func TestWithinOrEqual(t *testing.T) {
	for _, c := range []struct {
		base, dn string
		want     bool
	}{
		{"dc=a,dc=com", "dc=a,dc=com", true},
		{"dc=a,dc=com", "ou=x,dc=a,dc=com", true},
		{"DC=A, DC=com", "uid=x,ou=y,dc=a,dc=COM", true},
		{"dc=a,dc=com", "dc=com", false},
		{"dc=a,dc=com", "dc=b,dc=com", false},
		{"dc=a,dc=com", "uid=x,dc=xa,dc=com", false},
		{"dc=a,dc=com", "cn=config", false},
		{"dc=a,dc=com", "", false},
		{"", "dc=a,dc=com", false},
		{"dc=a,dc=com", "garbage", false},
	} {
		if got := WithinOrEqual(c.base, c.dn); got != c.want {
			t.Errorf("WithinOrEqual(%q, %q) = %v, want %v", c.base, c.dn, got, c.want)
		}
	}
}

func TestSettingsFromTheEnvironmentAloneStillHaveADirectory(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("DAPPER_DATA_DIR", dir)
	t.Setenv("DAPPER_LDAP_URL", "ldaps://ldap.example.org:636")
	t.Setenv("DAPPER_LDAP_BIND_DN", "cn=svc,dc=example,dc=org")
	t.Setenv("DAPPER_LDAP_BIND_PASSWORD", "envpw")
	t.Setenv("DAPPER_USERS_BASE_DN", "ou=People,dc=example,dc=org")
	t.Setenv("DAPPER_ADMIN_GROUP_DN", "cn=admins,dc=example,dc=org")
	s, err := Open("")
	if err != nil {
		t.Fatal(err)
	}
	if !s.Configured() {
		t.Fatal("fully set by environment")
	}
	list := s.Directories()
	if len(list) != 1 || list[0].ID != DefaultDirectoryID || list[0].Suffix != "dc=example,dc=org" {
		t.Fatalf("a configured install must have a directory to sign in to: %+v", list)
	}
	v, ok := s.View(DefaultDirectoryID)
	if !ok || v.LDAP.BindPassword != "envpw" {
		t.Fatalf("view: %v %+v", ok, v)
	}
	if id, ok := s.DirectoryOf("uid=x,ou=People,dc=example,dc=org"); !ok || id != DefaultDirectoryID {
		t.Fatalf("DirectoryOf: %q %v", id, ok)
	}
	if _, ok := s.DirectoryOf("uid=x,dc=other,dc=org"); ok {
		t.Fatal("a name outside every directory belongs to none")
	}
}

func TestDirectoryOfPicksTheDirectoryHoldingTheName(t *testing.T) {
	s, _ := openIn(t, oldFile)
	cfg := s.Merge(s.Get().Settings)
	cfg.Directories = append(append([]Directory(nil), cfg.Directories...), dirFor("acme", "dc=acme,dc=com"))
	if err := s.Save(cfg); err != nil {
		t.Fatal(err)
	}
	for dn, want := range map[string]string{
		"uid=x,ou=People,dc=acme,dc=com":    "acme",
		"UID=x, OU=People, DC=ACME, DC=com": "acme",
		"uid=x,ou=People,dc=example,dc=org": DefaultDirectoryID,
		"dc=acme,dc=com":                    "acme",
	} {
		if id, ok := s.DirectoryOf(dn); !ok || id != want {
			t.Errorf("DirectoryOf(%q) = %q, %v; want %q", dn, id, ok, want)
		}
	}
	for _, dn := range []string{"uid=x,dc=xacme,dc=com", "dc=com", "cn=config", ""} {
		if id, ok := s.DirectoryOf(dn); ok {
			t.Errorf("DirectoryOf(%q) = %q; want none", dn, id)
		}
	}
}

func TestRemoveDirectory(t *testing.T) {
	s, dir := openIn(t, oldFile)
	cfg := s.Merge(s.Get().Settings)
	cfg.Directories = append(append([]Directory(nil), cfg.Directories...), dirFor("acme", "dc=acme,dc=com"))
	if err := s.Save(cfg); err != nil {
		t.Fatal(err)
	}
	if err := s.Remove("nope"); err == nil {
		t.Error("an unknown directory")
	}
	if err := s.Remove("acme"); err != nil {
		t.Fatal(err)
	}
	if l := s.Directories(); len(l) != 1 || l[0].ID != DefaultDirectoryID {
		t.Fatalf("after removing acme: %+v", l)
	}
	if err := s.Remove(DefaultDirectoryID); err == nil || !strings.Contains(err.Error(), "last") {
		t.Fatalf("the last directory can't go: %v", err)
	}
	// It is gone from the file too.
	s2, _ := Open("")
	if len(s2.Directories()) != 1 {
		t.Fatalf("reload: %+v", s2.Directories())
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "settings.yaml")); strings.Contains(string(b), "acme") {
		t.Fatalf("the removed directory's account is still in the file:\n%s", b)
	}

	// Removing the first makes the next one the live view.
	cfg = s2.Merge(s2.Get().Settings)
	cfg.Directories = append(append([]Directory(nil), cfg.Directories...), dirFor("acme", "dc=acme,dc=com"))
	if err := s2.Save(cfg); err != nil {
		t.Fatal(err)
	}
	if err := s2.Remove(DefaultDirectoryID); err != nil {
		t.Fatal(err)
	}
	g := s2.Get()
	if g.Dir != "acme" || g.Users.BaseDN != "ou=People,dc=acme,dc=com" || g.LDAP.BindPassword != "p" {
		t.Fatalf("the remaining directory should be the live view: %+v", g.Settings)
	}
}

func TestServerAdminGroupDefaultsToTheFirstDirectorysAdmins(t *testing.T) {
	s, _ := openIn(t, oldFile)
	dir, group := s.ServerAdminGroup()
	if dir != DefaultDirectoryID || group == "" || group != s.Get().Admin.GroupDN {
		t.Fatalf("default: %q %q", dir, group)
	}
	cfg := s.Merge(s.Get().Settings)
	cfg.Directories = append(append([]Directory(nil), cfg.Directories...), dirFor("acme", "dc=acme,dc=com"))
	if err := s.Save(cfg); err != nil {
		t.Fatal(err)
	}
	if err := s.SetServerAdmins("nope", "cn=x"); err == nil {
		t.Error("an unknown directory")
	}
	if err := s.SetServerAdmins("acme", " "); err == nil {
		t.Error("no group")
	}
	if err := s.SetServerAdmins("acme", "cn=ops,ou=groups,dc=acme,dc=com"); err != nil {
		t.Fatal(err)
	}
	if dir, group := s.ServerAdminGroup(); dir != "acme" || group != "cn=ops,ou=groups,dc=acme,dc=com" {
		t.Fatalf("designated: %q %q", dir, group)
	}
	s2, _ := Open("")
	if dir, group := s2.ServerAdminGroup(); dir != "acme" || group != "cn=ops,ou=groups,dc=acme,dc=com" {
		t.Fatalf("after reload: %q %q", dir, group)
	}
	// Saving another directory's settings keeps the designation.
	cfg = s2.Merge(s2.Get().Settings)
	cfg.Password.MinLength = 11
	if err := s2.Save(cfg); err != nil {
		t.Fatal(err)
	}
	if dir, _ := s2.ServerAdminGroup(); dir != "acme" {
		t.Fatal("a save must not reset the designation")
	}
}

func TestResolveDirectoryByIDNameOrBaseName(t *testing.T) {
	s, _ := openIn(t, oldFile)
	cfg := s.Merge(s.Get().Settings)
	acme := dirFor("acme", "dc=acme,dc=com")
	acme.Name = "Acme Corp"
	cfg.Directories = append(append([]Directory(nil), cfg.Directories...), acme)
	if err := s.Save(cfg); err != nil {
		t.Fatal(err)
	}
	first := s.Get().Directories[0].ID
	for text, want := range map[string]string{
		"":                first, // nothing typed: the first directory
		"  ":              first,
		"acme":            "acme",
		"ACME":            "acme",
		"acme corp":       "acme",
		" AcmeCorp ":      "acme",
		"dc=acme,dc=com":  "acme",
		"DC=Acme, DC=com": "acme",
		first:             first,
	} {
		if got, ok := s.ResolveDirectory(text); !ok || got != want {
			t.Errorf("%q: %q %v, want %q", text, got, ok, want)
		}
	}
	for _, text := range []string{"acm", "acme corp x", "../acme", "dc=acme", "nope"} {
		if got, ok := s.ResolveDirectory(text); ok {
			t.Errorf("%q must not resolve, got %q", text, got)
		}
	}
}

func TestHideDirectoryListIsKeptAcrossSavesAndReloads(t *testing.T) {
	s, _ := openIn(t, oldFile)
	if s.Get().HideDirectoryList {
		t.Fatal("the list is shown unless someone turns it off")
	}
	if err := s.SetHideDirectoryList(true); err != nil {
		t.Fatal(err)
	}
	s2, _ := Open("")
	if !s2.Get().HideDirectoryList {
		t.Fatal("after reload")
	}
	cfg := s2.Merge(s2.Get().Settings)
	cfg.Password.MinLength = 11
	if err := s2.Save(cfg); err != nil {
		t.Fatal(err)
	}
	if !s2.Get().HideDirectoryList {
		t.Fatal("saving a directory's settings must not turn the list back on")
	}
	if err := s2.SetHideDirectoryList(false); err != nil {
		t.Fatal(err)
	}
	if s3, _ := Open(""); s3.Get().HideDirectoryList {
		t.Fatal("turned back on")
	}
}
