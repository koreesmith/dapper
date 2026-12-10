package passkeys

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/go-webauthn/webauthn/webauthn"
)

func cred(id string) webauthn.Credential {
	return webauthn.Credential{ID: []byte(id), PublicKey: []byte("pk-" + id)}
}

func TestStoreKeepsPasskeysPerDirectoryAndPerson(t *testing.T) {
	s := Memory()
	now := time.Now()
	_ = s.Add("a", "u1", "Laptop", cred("c1"), now)
	_ = s.Add("a", "u1", "Phone", cred("c2"), now.Add(time.Minute))
	_ = s.Add("b", "u1", "Other directory", cred("c3"), now)
	if s.Count("a", "u1") != 2 || s.Count("b", "u1") != 1 || s.Count("a", "u2") != 0 {
		t.Fatalf("counts: %d %d %d", s.Count("a", "u1"), s.Count("b", "u1"), s.Count("a", "u2"))
	}
	l := s.List("a", "u1")
	if l[0].Name != "Laptop" || l[1].Name != "Phone" {
		t.Errorf("oldest first: %+v", l)
	}
	if _, _, ok := s.Find("b", []byte("c1")); ok {
		t.Error("a credential must not be found in another directory")
	}
	if who, p, ok := s.Find("a", []byte("c2")); !ok || who != "u1" || p.Name != "Phone" {
		t.Errorf("find: %v %v %v", who, p, ok)
	}
}

func TestStoreRemoves(t *testing.T) {
	s := Memory()
	now := time.Now()
	_ = s.Add("a", "u1", "x", cred("c1"), now)
	_ = s.Add("a", "u1", "y", cred("c2"), now)
	if ok, _ := s.Remove("a", "u1", ID([]byte("c1"))); !ok || s.Count("a", "u1") != 1 {
		t.Error("remove one")
	}
	if ok, _ := s.Remove("a", "u2", ID([]byte("c2"))); ok {
		t.Error("another person's passkey must not be removable")
	}
	if n, _ := s.RemoveAll("a", "u1"); n != 1 || s.Count("a", "u1") != 0 {
		t.Error("remove all")
	}
	_ = s.Add("b", "u1", "x", cred("c9"), now)
	_ = s.ForgetDirectory("b")
	if s.Count("b", "u1") != 0 {
		t.Error("forgetting a directory drops its passkeys")
	}
}

func TestStoreLimit(t *testing.T) {
	s := Memory()
	for i := 0; i < MaxPerPerson; i++ {
		if err := s.Add("a", "u", "k", cred(string(rune('a'+i))), time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Add("a", "u", "one too many", cred("zz"), time.Now()); err != ErrTooMany {
		t.Errorf("want ErrTooMany, got %v", err)
	}
}

func TestStoreIsPrivateAndSurvivesARestart(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	if err := s.Add("a", "u1", "Laptop", cred("c1"), now); err != nil {
		t.Fatal(err)
	}
	c := cred("c1")
	c.Authenticator.SignCount = 7
	_ = s.Used("a", "u1", c, now.Add(time.Hour))
	fi, err := os.Stat(filepath.Join(dir, "passkeys.json"))
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("the file must be owner-only: %v %v", fi, err)
	}
	again, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	l := again.List("a", "u1")
	if len(l) != 1 || l[0].Name != "Laptop" || l[0].Cred.Authenticator.SignCount != 7 || !l[0].LastUsed.Equal(now.Add(time.Hour)) {
		t.Errorf("after a restart: %+v", l)
	}
	if err := os.WriteFile(filepath.Join(dir, "passkeys.json"), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(dir); err == nil {
		t.Error("a damaged file should be reported, not silently emptied")
	}
}
