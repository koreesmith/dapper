package api

import (
	"errors"
	"strings"
	"testing"

	"github.com/go-ldap/ldap/v3"

	"github.com/koreesmith/dapper/backend/internal/ldapclient"
)

func ent(dn string, kv ...string) ldapclient.Entry {
	a := map[string][]string{}
	for i := 0; i+1 < len(kv); i += 2 {
		a[kv[i]] = append(a[kv[i]], kv[i+1])
	}
	return ldapclient.Entry{DN: dn, Attrs: a}
}

// fakeStore is a directory in memory that can be told to refuse some entries.
type fakeStore struct {
	have   map[string]ldapclient.Entry
	refuse map[string]error
	mods   int
}

func newFake() *fakeStore {
	return &fakeStore{have: map[string]ldapclient.Entry{}, refuse: map[string]error{}}
}

func (f *fakeStore) Add(e ldapclient.Entry) error {
	k := strings.ToLower(e.DN)
	if err := f.refuse[k]; err != nil {
		return err
	}
	if _, ok := f.have[k]; ok {
		return &ldap.Error{ResultCode: ldap.LDAPResultEntryAlreadyExists}
	}
	f.have[k] = e
	return nil
}

func (f *fakeStore) GetAttrs(dn string, _ []string) (*ldapclient.Entry, error) {
	e, ok := f.have[strings.ToLower(dn)]
	if !ok {
		return nil, &ldap.Error{ResultCode: ldap.LDAPResultNoSuchObject}
	}
	return &e, nil
}

func (f *fakeStore) Modify(dn string, changes []ldapclient.Change) error {
	f.mods++
	e := f.have[strings.ToLower(dn)]
	attrs := map[string][]string{}
	for k, v := range e.Attrs {
		attrs[k] = v
	}
	for _, c := range changes {
		if c.Op == "delete" {
			delete(attrs, c.Attr)
		} else {
			attrs[c.Attr] = c.Values
		}
	}
	e.Attrs = attrs
	f.have[strings.ToLower(dn)] = e
	return nil
}

func (f *fakeStore) all() []ldapclient.Entry {
	var out []ldapclient.Entry
	for _, e := range f.have {
		out = append(out, e)
	}
	return out
}

func sampleEntries() []ldapclient.Entry {
	return []ldapclient.Entry{
		ent("dc=x,dc=org", "objectClass", "dcObject", "dc", "x"),
		ent("ou=people,dc=x,dc=org", "objectClass", "organizationalUnit", "ou", "people"),
		ent("uid=a,ou=people,dc=x,dc=org", "objectClass", "inetOrgPerson", "uid", "a", "userPassword", "{SSHA}abc"),
		ent("uid=b,ou=people,dc=x,dc=org", "objectClass", "inetOrgPerson", "uid", "b", "userPassword", "{CRYPT}zz"),
		ent("uid=c,ou=people,dc=x,dc=org", "objectClass", "inetOrgPerson", "uid", "c", "userPassword", "secret", "weird", "1"),
		ent("uid=d,ou=people,dc=x,dc=org", "objectClass", "inetOrgPerson", "uid", "d", "userPassword", "{FOO}bar"),
	}
}

func TestHashReport(t *testing.T) {
	h, plain := hashReport(sampleEntries())
	if plain != 1 {
		t.Errorf("plain text: %d", plain)
	}
	got := map[string]bool{}
	for _, x := range h {
		got[x.Scheme] = x.Supported
	}
	if len(h) != 3 || !got["SSHA"] || !got["CRYPT"] || got["FOO"] {
		t.Errorf("schemes: %+v", h)
	}
	if h2, p2 := hashReport(nil); p2 != 0 || h2 == nil || len(h2) != 0 {
		t.Errorf("nothing to report must be an empty list, not null: %v %d", h2, p2)
	}
}

func TestSchemaReportAndPartition(t *testing.T) {
	classes := map[string]bool{"dcobject": true, "organizationalunit": true, "inetorgperson": true}
	attrs := map[string]bool{"objectclass": true, "dc": true, "ou": true, "uid": true, "userpassword": true}
	list, affected := schemaReport(sampleEntries(), classes, attrs)
	if affected != 1 || len(list) != 1 || list[0].Name != "weird" || list[0].Kind != "attribute" || list[0].Sample[0] != "uid=c,ou=people,dc=x,dc=org" {
		t.Fatalf("report: %d %+v", affected, list)
	}
	todo, skipped := partitionSupported(sampleEntries(), classes, attrs)
	if len(todo) != 5 || len(skipped) != 1 || !skipped["uid=c,ou=people,dc=x,dc=org"] {
		t.Fatalf("partition: %d todo, skipped %v", len(todo), skipped)
	}
	// With the schema unknown, everything is attempted.
	if todo, skipped := partitionSupported(sampleEntries(), nil, nil); len(todo) != 6 || len(skipped) != 0 {
		t.Fatalf("unknown schema: %d %v", len(todo), skipped)
	}
}

func TestCopyEntriesIsRepeatableAndReportsFailures(t *testing.T) {
	todo := orderForCopy(sampleEntries())
	st := newFake()
	st.refuse["uid=d,ou=people,dc=x,dc=org"] = errors.New("nope")

	var calls []int
	first := copyEntries(st, todo, func(i int) { calls = append(calls, i) })
	if first.Added != 5 || first.Failed != 1 || len(first.Failures) != 1 || !strings.Contains(first.Failures[0], "uid=d") || !strings.Contains(first.Failures[0], "nope") {
		t.Fatalf("first run: %+v", first)
	}
	if len(calls) == 0 || calls[0] != 0 {
		t.Errorf("progress should be reported: %v", calls)
	}

	// Second run, nothing changed: nothing added, nothing rewritten.
	second := copyEntries(st, todo, nil)
	if second.Added != 0 || second.Unchanged != 5 || second.Updated != 0 || st.mods != 0 {
		t.Fatalf("repeat: %+v mods=%d", second, st.mods)
	}

	// The source changed: the entry is brought up to date.
	changed := orderForCopy(sampleEntries())
	for i := range changed {
		if changed[i].DN == "uid=a,ou=people,dc=x,dc=org" {
			changed[i].Attrs = map[string][]string{"objectClass": {"inetOrgPerson"}, "uid": {"a"}, "userPassword": {"{SSHA}new"}}
		}
	}
	third := copyEntries(st, changed, nil)
	if third.Updated != 1 || third.Unchanged != 4 || st.have["uid=a,ou=people,dc=x,dc=org"].Attrs["userPassword"][0] != "{SSHA}new" {
		t.Fatalf("update: %+v", third)
	}
}

func TestVerifyCopy(t *testing.T) {
	src := sampleEntries()
	classes := map[string]bool{"dcobject": true, "organizationalunit": true, "inetorgperson": true}
	attrs := map[string]bool{"objectclass": true, "dc": true, "ou": true, "uid": true, "userpassword": true}
	todo, skipped := partitionSupported(src, classes, attrs)
	st := newFake()
	copyEntries(st, orderForCopy(todo), nil)

	v := verifyCopy(st.all(), todo, skipped, nil)
	if v.Identical != 5 || v.Mismatched != 0 || v.Extras != 0 {
		t.Fatalf("a faithful copy: %+v", v)
	}
	// Damage: one entry differs, one is missing, one is extra. The skipped one is not an extra.
	st.have["uid=a,ou=people,dc=x,dc=org"] = ent("uid=a,ou=people,dc=x,dc=org", "objectClass", "inetOrgPerson", "uid", "a")
	delete(st.have, "uid=b,ou=people,dc=x,dc=org")
	st.have["uid=z,ou=people,dc=x,dc=org"] = ent("uid=z,ou=people,dc=x,dc=org", "uid", "z")
	st.have["uid=c,ou=people,dc=x,dc=org"] = src[4]
	v = verifyCopy(st.all(), todo, skipped, nil)
	if v.Identical != 3 || v.Mismatched != 2 || v.Extras != 1 || v.ExtrasSample[0] != "uid=z,ou=people,dc=x,dc=org" {
		t.Fatalf("a damaged copy: %+v", v)
	}
}
