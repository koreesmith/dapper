package api

import (
	"net/http"
	"strings"
	"testing"

	"github.com/koreesmith/dapper/backend/internal/ldapclient"
)

type ldapEntryAlias = ldapclient.Entry

func TestPickSuffix(t *testing.T) {
	one := []string{"dc=acme,dc=com", "cn=config"}
	if s, err := pickSuffix(one, ""); err != nil || s != "dc=acme,dc=com" {
		t.Errorf("a single directory is chosen: %q %v", s, err)
	}
	two := []string{"dc=a,dc=com", "dc=b,dc=com"}
	if _, err := pickSuffix(two, ""); err == nil || !strings.Contains(err.Error(), "more than one") {
		t.Errorf("several need a choice: %v", err)
	}
	if s, err := pickSuffix(two, " DC=B, DC=com"); err != nil || s != "dc=b,dc=com" {
		t.Errorf("choice by name, any case: %q %v", s, err)
	}
	if _, err := pickSuffix(two, "dc=zzz,dc=com"); err == nil {
		t.Error("a directory the server doesn't hold")
	}
	if _, err := pickSuffix(nil, ""); err == nil {
		t.Error("nothing known")
	}
}

func TestImportNames(t *testing.T) {
	es := []ldapEntryAlias{ent("dc=acme,dc=com", "o", "Acme Corporation")}
	id, name := importNames(es, "dc=acme,dc=com", []string{"default"})
	if id != "acme-com" || name != "Acme Corporation" {
		t.Errorf("%q %q", id, name)
	}
	id, name = importNames(nil, "dc=acme,dc=com", []string{"acme-com"})
	if id != "acme-com-2" || name != "acme.com" {
		t.Errorf("taken id and no organization: %q %q", id, name)
	}
}

func importSample() []ldapEntryAlias {
	s := "dc=acme,dc=com"
	return []ldapEntryAlias{
		ent(s, "objectClass", "dcObject"),
		ent("ou=Staff,"+s, "objectClass", "organizationalUnit"),
		ent("ou=Teams,"+s, "objectClass", "organizationalUnit"),
		ent("uid=ann,ou=Staff,"+s, "objectClass", "inetOrgPerson", "uid", "ann"),
		ent("uid=bob,ou=Staff,"+s, "objectClass", "inetOrgPerson", "objectClass", "posixAccount", "objectClass", "shadowAccount", "uid", "bob", "uidNumber", "2001", "homeDirectory", "/home/bob", "loginShell", "/bin/zsh"),
		ent("uid=cy,ou=Staff,"+s, "objectClass", "inetOrgPerson", "objectClass", "posixAccount", "uid", "cy", "uidNumber", "2002", "homeDirectory", "/home/cy", "loginShell", "/bin/zsh"),
		ent("cn=admins,ou=Teams,"+s, "objectClass", "groupOfNames", "member", "uid=ann,ou=Staff,"+s),
		ent("cn=devs,ou=Teams,"+s, "objectClass", "groupOfNames", "member", "uid=bob,ou=Staff,"+s),
	}
}

func TestDetectImportSettings(t *testing.T) {
	st, admins, found := detectImportSettings(importSample(), "dc=acme,dc=com")
	if st.Users.BaseDN != "ou=Staff,dc=acme,dc=com" || st.Groups.BaseDN != "ou=Teams,dc=acme,dc=com" {
		t.Errorf("containers are found where the data is, whatever they are called: %q %q", st.Users.BaseDN, st.Groups.BaseDN)
	}
	if st.Users.RDNAttribute != "uid" || st.Users.LoginAttributes[0] != "uid" {
		t.Errorf("login: %+v", st.Users)
	}
	if !found || st.Admin.GroupDN != "cn=admins,ou=Teams,dc=acme,dc=com" || len(admins) != 1 || admins[0] != "ann" {
		t.Errorf("an existing administrators group is used, its members offered: %q %v %v", st.Admin.GroupDN, admins, found)
	}
	if !st.Unix.Enabled || st.Unix.DefaultShell != "/bin/zsh" || !st.Unix.Shadow || st.Unix.SSHKeys || st.Unix.UIDMin != 2001 {
		t.Errorf("unix: %+v", st.Unix)
	}
	if st.Groups.ObjectClass != "groupOfNames" || st.Groups.MemberAttribute != "member" {
		t.Errorf("groups: %+v", st.Groups)
	}
	if st.Users.SuspendedBaseDN == "" {
		t.Error("a suspended container is always proposed")
	}
}

func TestDetectImportSettingsWithoutAdminGroupOrUnixAndUniqueMembers(t *testing.T) {
	s := "dc=x,dc=org"
	es := []ldapEntryAlias{
		ent("uid=a,ou=people,"+s, "objectClass", "inetOrgPerson", "uid", "a"),
		ent("uid=b,ou=people,"+s, "objectClass", "inetOrgPerson", "uid", "b"),
		ent("cn=g1,ou=groups,"+s, "objectClass", "groupOfUniqueNames", "uniqueMember", "uid=a,ou=people,"+s),
		ent("cn=g2,ou=groups,"+s, "objectClass", "groupOfUniqueNames", "uniqueMember", "uid=b,ou=people,"+s),
	}
	st, admins, found := detectImportSettings(es, s)
	if found || st.Admin.GroupDN != "cn=dapper-admins,ou=groups,"+s {
		t.Errorf("a new administrators group is proposed: %q %v", st.Admin.GroupDN, found)
	}
	if len(admins) != 2 || admins[0] != "a" {
		t.Errorf("some people are offered: %v", admins)
	}
	if st.Unix.Enabled {
		t.Error("no Unix accounts, no Unix settings")
	}
	if st.Groups.ObjectClass != "groupOfUniqueNames" || st.Groups.MemberAttribute != "uniqueMember" {
		t.Errorf("groups: %+v", st.Groups)
	}
}

func TestImportRefusals(t *testing.T) {
	s := twoDirectories(t)
	body := `{"source":{"url":"ldaps://old.example.org","dn":"cn=admin,dc=old,dc=org","password":"x"},"adminUsername":"ann","confirmed":true}`
	if w := call(t, s, "a", "POST", "/api/admin/directories/import/check", body); w.Code != http.StatusConflict {
		t.Errorf("an external server can't import: %d %s", w.Code, w.Body)
	}
	s.store.Get().LDAP.PublicHost = "ldap.example.org"
	for _, path := range []string{"/api/admin/directories/import/check", "/api/admin/directories/import"} {
		if w := call(t, s, "a", "POST", path, body); w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "Unlock") {
			t.Errorf("%s while locked: %d %s", path, w.Code, w.Body)
		}
	}
	if w := call(t, s, "a", "POST", "/api/admin/directories/import", strings.Replace(body, `"confirmed":true`, `"confirmed":false`, 1)); w.Code != http.StatusBadRequest {
		t.Errorf("unapproved: %d %s", w.Code, w.Body)
	}
	if w := call(t, s, "a", "POST", "/api/admin/directories/import", strings.Replace(body, `"adminUsername":"ann"`, `"adminUsername":""`, 1)); w.Code != http.StatusBadRequest {
		t.Errorf("no administrator named: %d %s", w.Code, w.Body)
	}
	if w := call(t, s, "-", "GET", "/api/admin/directories/import", ""); w.Code != http.StatusUnauthorized {
		t.Errorf("signed out: %d", w.Code)
	}
	if w := call(t, s, "a", "GET", "/api/admin/directories/import", ""); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"running":false`) {
		t.Errorf("status when idle: %d %s", w.Code, w.Body)
	}
}

func TestDialImportSourceValidatesInput(t *testing.T) {
	for _, src := range []importSource{
		{}, {URL: "old.example.org", DN: "cn=a", Password: "x"}, {URL: "ldaps://x", DN: "", Password: "x"}, {URL: "ldaps://x", DN: "cn=a"},
	} {
		if _, err := dialImportSource(src); err == nil {
			t.Errorf("%+v should be refused before connecting", src)
		}
	}
}

func TestImportChecklistFitsAnImport(t *testing.T) {
	r := &importResult{}
	l := importChecklist("ldap.example.org", "636", "dc=acme,dc=com", r, false, "ldap://old:389")
	all := strings.Join(l, "\n")
	for _, want := range []string{"ldaps://ldap.example.org:636", "dc=acme,dc=com", "Run the copy again just before the switch", "certificate", "sssd", "access rules", "NEW directory manager", "(ldap://old:389) switched off or read-only"} {
		if !strings.Contains(all, want) {
			t.Errorf("the checklist should mention %q:\n%s", want, all)
		}
	}
	for _, not := range []string{"Rollback", "rollback", "Password expiry clocks", "\u2014"} {
		if strings.Contains(all, not) {
			t.Errorf("an import has no %q:\n%s", not, all)
		}
	}
	kept := strings.Join(importChecklist("", "3636", "dc=x,dc=org", r, true, "ldap://old"), "\n")
	if !strings.Contains(kept, "<this server's address>:3636") || !strings.Contains(kept, "same one as on the old server") {
		t.Errorf("kept manager, unknown host:\n%s", kept)
	}
}
