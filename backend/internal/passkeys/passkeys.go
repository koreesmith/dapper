// Package passkeys keeps the passkeys people have registered. They are stored per directory, in a file in Dapper's
// data directory that only Dapper can read; nothing is written to the LDAP directory.
//
// A passkey belongs to a person, identified by the directory's own stable id for the entry (its entryUUID) rather
// than by the entry's name, so renaming someone or moving them keeps their passkeys, and a new person who is given an
// old name does not inherit them.
package passkeys

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/go-webauthn/webauthn/webauthn"
)

// Passkey is one registered passkey.
type Passkey struct {
	ID       string              `json:"id"` // the credential id, base64url
	Name     string              `json:"name"`
	Created  time.Time           `json:"created"`
	LastUsed time.Time           `json:"lastUsed,omitzero"`
	Cred     webauthn.Credential `json:"credential"`
}

// MaxPerPerson is how many passkeys one person can have.
const MaxPerPerson = 10

// ErrTooMany is returned when a person already has MaxPerPerson passkeys.
var ErrTooMany = errors.New("too many passkeys")

// Store is the set of passkeys. The zero value is not usable; use Open or Memory.
type Store struct {
	mu   sync.Mutex
	path string                           // "" keeps everything in memory (tests)
	data map[string]map[string][]*Passkey // directory -> person id -> passkeys
}

// Memory returns a store that is never written to disk.
func Memory() *Store { return &Store{data: map[string]map[string][]*Passkey{}} }

// Open loads the passkeys from dataDir (an empty or missing file is an empty store).
func Open(dataDir string) (*Store, error) {
	s := Memory()
	if dataDir == "" {
		return s, nil
	}
	s.path = filepath.Join(dataDir, "passkeys.json")
	b, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	if len(b) > 0 {
		if err := json.Unmarshal(b, &s.data); err != nil {
			return nil, errors.New("the passkeys file can't be read: " + err.Error())
		}
	}
	if s.data == nil {
		s.data = map[string]map[string][]*Passkey{}
	}
	return s, nil
}

// save writes the file. The caller holds the lock.
func (s *Store) save() error {
	if s.path == "" {
		return nil
	}
	b, err := json.MarshalIndent(s.data, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o750); err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

// ID is how a credential id is written down.
func ID(raw []byte) string { return base64.RawURLEncoding.EncodeToString(raw) }

// List returns a person's passkeys, oldest first (copies, so the caller can't change the store).
func (s *Store) List(dir, person string) []Passkey {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Passkey
	for _, p := range s.data[dir][person] {
		out = append(out, *p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Created.Before(out[j].Created) })
	return out
}

// Count is how many passkeys a person has.
func (s *Store) Count(dir, person string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.data[dir][person])
}

// Credentials are a person's credentials in the form the WebAuthn library wants.
func (s *Store) Credentials(dir, person string) []webauthn.Credential {
	var out []webauthn.Credential
	for _, p := range s.List(dir, person) {
		out = append(out, p.Cred)
	}
	return out
}

// Find returns the passkey with this credential id in a directory and whose person it belongs to.
func (s *Store) Find(dir string, credID []byte) (person string, p Passkey, ok bool) {
	id := ID(credID)
	s.mu.Lock()
	defer s.mu.Unlock()
	for who, list := range s.data[dir] {
		for _, k := range list {
			if k.ID == id {
				return who, *k, true
			}
		}
	}
	return "", Passkey{}, false
}

// Add stores a new passkey for a person.
func (s *Store) Add(dir, person, name string, cred webauthn.Credential, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.data[dir][person]) >= MaxPerPerson {
		return ErrTooMany
	}
	if s.data[dir] == nil {
		s.data[dir] = map[string][]*Passkey{}
	}
	s.data[dir][person] = append(s.data[dir][person], &Passkey{ID: ID(cred.ID), Name: name, Created: now, Cred: cred})
	return s.save()
}

// Used records a successful sign-in with a passkey: its time and the authenticator's new counter.
func (s *Store) Used(dir, person string, cred webauthn.Credential, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, k := range s.data[dir][person] {
		if k.ID == ID(cred.ID) {
			k.Cred, k.LastUsed = cred, now
			return s.save()
		}
	}
	return nil
}

// Remove deletes one of a person's passkeys and reports whether it existed.
func (s *Store) Remove(dir, person, id string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	list := s.data[dir][person]
	for i, k := range list {
		if k.ID == id {
			s.data[dir][person] = append(list[:i:i], list[i+1:]...)
			if len(s.data[dir][person]) == 0 {
				delete(s.data[dir], person)
			}
			return true, s.save()
		}
	}
	return false, nil
}

// RemoveAll deletes every passkey a person has and returns how many there were.
func (s *Store) RemoveAll(dir, person string) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := len(s.data[dir][person])
	if n == 0 {
		return 0, nil
	}
	delete(s.data[dir], person)
	return n, s.save()
}

// ForgetDirectory deletes every passkey in a directory (it has been removed from the server).
func (s *Store) ForgetDirectory(dir string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.data[dir]; !ok {
		return nil
	}
	delete(s.data, dir)
	return s.save()
}
