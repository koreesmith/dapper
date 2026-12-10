package api

import (
	"fmt"
	"sort"
	"strings"

	"github.com/go-ldap/ldap/v3"

	"github.com/koreesmith/dapper/backend/internal/ldapclient"
)

// Copying a directory's entries into another one, whatever the source and wherever the target. Migrating to a
// Dapper-run server and importing a domain into a directory both use these: they take entries and a target
// connection, and know nothing about which Dapper settings or server either side belongs to.

// passwordSchemes the Dapper-run server can verify (its image loads the modules for these).
var supportedHashes = map[string]bool{
	"SSHA": true, "SHA": true, "SMD5": true, "MD5": true, "CRYPT": true, "CLEARTEXT": true, "ARGON2": true,
	"SSHA256": true, "SHA256": true, "SSHA384": true, "SHA384": true, "SSHA512": true, "SHA512": true,
	"PBKDF2": true, "PBKDF2-SHA1": true, "PBKDF2-SHA256": true, "PBKDF2-SHA512": true, "APR1": true,
}

// overlays Dapper can carry over (the others are reported so the person can set them up again).
var carriedOverlays = []string{"memberof", "refint", "unique", "lastbind"}

// hashScheme names the scheme of a stored password, "" when it is plain text.
func hashScheme(v string) string {
	if strings.HasPrefix(v, "{") {
		if i := strings.Index(v, "}"); i > 1 {
			return strings.ToUpper(v[1:i])
		}
	}
	return ""
}

func hasOC(e ldapclient.Entry, names ...string) bool {
	for _, v := range e.Values("objectClass") {
		for _, n := range names {
			if strings.EqualFold(v, n) {
				return true
			}
		}
	}
	return false
}

func isGroupEntry(e ldapclient.Entry) bool {
	return hasOC(e, "groupOfNames", "groupOfUniqueNames", "posixGroup")
}

func migKind(e ldapclient.Entry) string {
	switch {
	case isGroupEntry(e):
		return "groups"
	case hasOC(e, "person", "inetOrgPerson", "posixAccount"):
		return "people"
	case hasOC(e, "organizationalUnit"):
		return "units"
	}
	return "other"
}

func migDepth(dn string) int {
	if d, err := ldap.ParseDN(dn); err == nil {
		return len(d.RDNs)
	}
	return strings.Count(dn, ",") + 1
}

// orderForCopy puts parents before children and people before groups, so memberOf is complete when it is on.
func orderForCopy(es []ldapclient.Entry) []ldapclient.Entry {
	out := append([]ldapclient.Entry(nil), es...)
	sort.SliceStable(out, func(i, j int) bool {
		gi, gj := isGroupEntry(out[i]), isGroupEntry(out[j])
		if gi != gj {
			return !gi
		}
		return migDepth(out[i].DN) < migDepth(out[j].DN)
	})
	return out
}

func sameValues(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	x, y := append([]string(nil), a...), append([]string(nil), b...)
	sort.Strings(x)
	sort.Strings(y)
	for i := range x {
		if x[i] != y[i] {
			return false
		}
	}
	return true
}

// diffAttrs gives the changes that turn an entry with attributes have into one with attributes want.
func diffAttrs(want, have map[string][]string) []ldapclient.Change {
	low := map[string][]string{}
	for k, v := range have {
		low[strings.ToLower(k)] = v
	}
	var ch []ldapclient.Change
	wantLow := map[string]bool{}
	keys := make([]string, 0, len(want))
	for k := range want {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		wantLow[strings.ToLower(k)] = true
		if !sameValues(want[k], low[strings.ToLower(k)]) {
			ch = append(ch, ldapclient.Change{Op: "replace", Attr: k, Values: want[k]})
		}
	}
	extra := make([]string, 0)
	for k := range have {
		if !wantLow[strings.ToLower(k)] {
			extra = append(extra, k)
		}
	}
	sort.Strings(extra)
	for _, k := range extra {
		ch = append(ch, ldapclient.Change{Op: "delete", Attr: k})
	}
	return ch
}

// unsupportedFor lists the schema an entry uses that the new server doesn't know.
func unsupportedFor(e ldapclient.Entry, classes, attrs map[string]bool) (cls, att []string) {
	for _, oc := range e.Values("objectClass") {
		if !classes[strings.ToLower(oc)] {
			cls = append(cls, oc)
		}
	}
	for k := range e.Attrs {
		base := strings.ToLower(strings.SplitN(k, ";", 2)[0])
		if base == "objectclass" {
			continue
		}
		if !attrs[base] {
			att = append(att, strings.SplitN(k, ";", 2)[0])
		}
	}
	sort.Strings(att)
	return
}

// hashReport counts the password storage schemes in entries (plain text counted separately).
func hashReport(entries []ldapclient.Entry) (hashes []migHash, plainText int) {
	schemes := map[string]int{}
	for _, e := range entries {
		for _, v := range e.Values("userPassword") {
			if sc := hashScheme(v); sc == "" {
				plainText++
			} else {
				schemes[sc]++
			}
		}
	}
	names := make([]string, 0, len(schemes))
	for k := range schemes {
		names = append(names, k)
	}
	sort.Strings(names)
	hashes = []migHash{}
	for _, k := range names {
		hashes = append(hashes, migHash{Scheme: k, Count: schemes[k], Supported: supportedHashes[k]})
	}
	return
}

// schemaReport lists the object classes and attributes in entries that a target does not have, most used first, and
// how many entries use at least one of them.
func schemaReport(entries []ldapclient.Entry, classes, attrs map[string]bool) (list []migUnsupported, affected int) {
	type acc struct {
		kind, name string
		n          int
		sample     []string
	}
	found := map[string]*acc{}
	for _, e := range entries {
		cls, att := unsupportedFor(e, classes, attrs)
		if len(cls)+len(att) == 0 {
			continue
		}
		affected++
		add := func(kind, name string) {
			k := kind + "|" + strings.ToLower(name)
			a := found[k]
			if a == nil {
				a = &acc{kind: kind, name: name}
				found[k] = a
			}
			a.n++
			if len(a.sample) < 3 {
				a.sample = append(a.sample, e.DN)
			}
		}
		for _, c := range cls {
			add("object class", c)
		}
		for _, a := range att {
			add("attribute", a)
		}
	}
	list = []migUnsupported{}
	for _, a := range found {
		list = append(list, migUnsupported{Kind: a.kind, Name: a.name, Count: a.n, Sample: a.sample})
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].Count != list[j].Count {
			return list[i].Count > list[j].Count
		}
		return list[i].Name < list[j].Name
	})
	return
}

// partitionSupported splits entries into those the target can hold and the DNs (lower case) of those it can't.
// When the target's schema is unknown (nil), everything is attempted.
func partitionSupported(entries []ldapclient.Entry, classes, attrs map[string]bool) (todo []ldapclient.Entry, skipped map[string]bool) {
	skipped = map[string]bool{}
	for _, e := range entries {
		if classes != nil && attrs != nil {
			if cls, att := unsupportedFor(e, classes, attrs); len(cls)+len(att) > 0 {
				skipped[strings.ToLower(e.DN)] = true
				continue
			}
		}
		todo = append(todo, e)
	}
	return
}

// entryStore is the part of a directory connection a copy writes through.
type entryStore interface {
	Add(e ldapclient.Entry) error
	GetAttrs(dn string, attrs []string) (*ldapclient.Entry, error)
	Modify(dn string, changes []ldapclient.Change) error
}

type copyTally struct {
	Added, Updated, Unchanged, Failed int
	Failures                          []string
}

// copyEntries writes todo (parents first, see orderForCopy) into tgt. An entry that already exists is brought up to date
// instead, so a copy can be repeated. progress is called every 25 entries with how many were handled.
func copyEntries(tgt entryStore, todo []ldapclient.Entry, progress func(done int)) copyTally {
	var t copyTally
	fail := func(dn string, err error) {
		t.Failed++
		if len(t.Failures) < 20 {
			t.Failures = append(t.Failures, dn+": "+err.Error())
		}
	}
	for i, e := range todo {
		err := tgt.Add(e)
		switch {
		case err == nil:
			t.Added++
		case ldapclient.IsCode(err, ldapclient.CodeAlreadyExists):
			cur, gerr := tgt.GetAttrs(e.DN, []string{"*"})
			if gerr != nil {
				fail(e.DN, gerr)
				break
			}
			if ch := diffAttrs(e.Attrs, cur.Attrs); len(ch) == 0 {
				t.Unchanged++
			} else if merr := tgt.Modify(e.DN, ch); merr != nil {
				fail(e.DN, merr)
			} else {
				t.Updated++
			}
		default:
			fail(e.DN, err)
		}
		if progress != nil && i%25 == 0 {
			progress(i)
		}
	}
	return t
}

type copyVerdict struct {
	Identical, Mismatched, Extras int
	MismatchSample, ExtrasSample  []string
}

// verifyCopy compares what is now in the target (back) with what was meant to be copied (todo): every entry must be
// equal, and nothing may be there that wasn't copied or deliberately skipped.
func verifyCopy(back, todo []ldapclient.Entry, skipped map[string]bool, progress func(done int)) copyVerdict {
	var v copyVerdict
	got := map[string]ldapclient.Entry{}
	for _, e := range back {
		got[strings.ToLower(e.DN)] = e
	}
	want := map[string]bool{}
	for i, e := range todo {
		want[strings.ToLower(e.DN)] = true
		cur, ok := got[strings.ToLower(e.DN)]
		if ok && len(diffAttrs(e.Attrs, cur.Attrs)) == 0 {
			v.Identical++
		} else {
			v.Mismatched++
			if len(v.MismatchSample) < 10 {
				v.MismatchSample = append(v.MismatchSample, e.DN)
			}
		}
		if progress != nil && i%50 == 0 {
			progress(i)
		}
	}
	for _, e := range back {
		if !want[strings.ToLower(e.DN)] && !skipped[strings.ToLower(e.DN)] {
			v.Extras++
			if len(v.ExtrasSample) < 10 {
				v.ExtrasSample = append(v.ExtrasSample, e.DN)
			}
		}
	}
	return v
}

// addHashWarnings adds the warnings about password storage that a check shows.
func addHashWarnings(rep *migCheck) {
	unsupported := 0
	for _, h := range rep.Hashes {
		if !h.Supported {
			unsupported += h.Count
		}
	}
	if unsupported > 0 {
		rep.Warnings = append(rep.Warnings, fmt.Sprintf("%d passwords use a storage method the new server can't check. Those people won't be able to sign in until their password is reset.", unsupported))
	}
	if rep.PlainText > 0 {
		rep.Warnings = append(rep.Warnings, fmt.Sprintf("%d passwords are stored in plain text on the old server. They are copied as they are; reset them afterwards so they are stored safely.", rep.PlainText))
	}
}
