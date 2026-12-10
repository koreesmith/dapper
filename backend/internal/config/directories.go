package config

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/go-ldap/ldap/v3"
)

// Directory is one directory (naming context, such as dc=example,dc=com) that Dapper manages on a
// Dapper-run server. Everything that differs between directories lives here; the connection to the
// server, the certificate, mail and sessions are shared by all of them.
//
// The flat fields of Config (LDAP bind account, Users, Groups, Admin, Password, Unix) are the view of
// one directory, named by Config.Dir. Code that is not yet directory-aware keeps using them and gets
// the first directory.
type Directory struct {
	ID     string `yaml:"id"`
	Name   string `yaml:"name"`
	Suffix string `yaml:"suffix"`

	BindDN       string `yaml:"bindDN"`       // this directory's service account
	BindPassword string `yaml:"bindPassword"` // never sent to the browser

	Users    Users    `yaml:"users"`
	Groups   Groups   `yaml:"groups"`
	Admin    Admin    `yaml:"admin"`
	Password Password `yaml:"password"`
	Unix     Unix     `yaml:"unix"`

	// Messages is this directory's own wording for the emails Dapper sends, and its sender name. It is not one of
	// the flat settings fields: it is carried through saves of them (see syncDirectory) and changed on its own.
	Messages Messages `yaml:"messages,omitempty"`

	// Lifecycle is what this directory does around end dates. Like Messages it is not a flat settings field.
	Lifecycle Lifecycle `yaml:"lifecycle,omitempty"`
}

// Lifecycle holds a directory's choices about end dates: whether a reminder goes out a week before one.
type Lifecycle struct {
	RemindPerson bool `yaml:"remindPerson,omitempty" json:"remindPerson"` // email the person whose account is ending
	RemindAdmins bool `yaml:"remindAdmins,omitempty" json:"remindAdmins"` // email the administrators about accounts and memberships ending
}

// Messages is the wording of a directory's emails. A kind with no entry uses Dapper's built-in wording, and an empty
// FromName uses the server-wide sender name.
type Messages struct {
	FromName  string              `yaml:"fromName,omitempty" json:"fromName"`
	Templates map[string]Template `yaml:"templates,omitempty" json:"templates"`
}

// Template is the subject and body of one kind of email, with {placeholders} Dapper fills in.
type Template struct {
	Subject string `yaml:"subject" json:"subject"`
	Body    string `yaml:"body" json:"body"`
}

// DirectoryInfo is what may be shown to anyone choosing a directory.
type DirectoryInfo struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Suffix string `json:"suffix"`
}

// DefaultDirectoryID names the directory made from a pre-3.0 settings file.
const DefaultDirectoryID = "default"

// SuffixOf returns the trailing dc= components of a DN, for example "dc=example,dc=com" for
// "ou=People,dc=example,dc=com". It is empty if the DN has none.
func SuffixOf(dn string) string {
	parts := strings.Split(dn, ",")
	i := len(parts)
	for i > 0 && strings.HasPrefix(strings.ToLower(strings.TrimSpace(parts[i-1])), "dc=") {
		i--
	}
	if i == len(parts) {
		return ""
	}
	out := make([]string, 0, len(parts)-i)
	for _, p := range parts[i:] {
		out = append(out, strings.TrimSpace(p))
	}
	return strings.Join(out, ",")
}

// directoryOf returns the directory the flat fields currently describe.
func (c *Settings) directoryOf() Directory {
	return Directory{
		BindDN: c.LDAP.BindDN, BindPassword: c.LDAP.BindPassword,
		Users: c.Users, Groups: c.Groups, Admin: c.Admin, Password: c.Password, Unix: c.Unix,
	}
}

// applyDirectory makes the flat fields the view of d.
func (c *Settings) applyDirectory(d Directory) {
	c.Dir = d.ID
	c.LDAP.BindDN, c.LDAP.BindPassword = d.BindDN, d.BindPassword
	c.Users, c.Groups, c.Admin, c.Password, c.Unix = d.Users, d.Groups, d.Admin, d.Password, d.Unix
}

// syncDirectory writes the flat fields back into the directory list (adding the directory if the list
// is empty, as it is on a new install) and returns the list.
func (c *Settings) syncDirectory() []Directory {
	id := c.Dir
	if id == "" {
		if len(c.Directories) > 0 {
			id = c.Directories[0].ID
		} else {
			id = DefaultDirectoryID
		}
	}
	d := c.directoryOf()
	d.ID = id
	list := append([]Directory(nil), c.Directories...)
	for i := range list {
		if list[i].ID == id {
			d.Messages, d.Lifecycle = list[i].Messages, list[i].Lifecycle
			d.Name, d.Suffix = list[i].Name, list[i].Suffix
			if d.Suffix == "" {
				d.Suffix = SuffixOf(d.Users.BaseDN)
			}
			if d.Name == "" {
				d.Name = d.Suffix
			}
			list[i] = d
			return list
		}
	}
	d.Suffix = SuffixOf(d.Users.BaseDN)
	d.Name = d.Suffix
	return append(list, d)
}

// stored is the shape of settings.yaml. The pre-3.0 shape (one directory, written flat) is still read.
type stored struct {
	PreviousLDAP *LDAP        `yaml:"previousLDAP,omitempty"`
	LDAP         storedLDAP   `yaml:"ldap"`
	Directories  []Directory  `yaml:"directories,omitempty"`
	Session      Session      `yaml:"session"`
	Mail         Mail         `yaml:"mail"`
	ServerAdmins ServerAdmins `yaml:"serverAdmins,omitempty"`
	HideList     bool         `yaml:"hideDirectoryList,omitempty"`

	// Read from pre-3.0 files only; never written.
	Users    *Users    `yaml:"users,omitempty"`
	Groups   *Groups   `yaml:"groups,omitempty"`
	Admin    *Admin    `yaml:"admin,omitempty"`
	Password *Password `yaml:"password,omitempty"`
	Unix     *Unix     `yaml:"unix,omitempty"`
}

// storedLDAP is the server-wide connection. The account fields are only read, from pre-3.0 files.
type storedLDAP struct {
	URL          string `yaml:"url"`
	StartTLS     bool   `yaml:"startTLS"`
	SkipVerify   bool   `yaml:"skipVerify"`
	PublicHost   string `yaml:"publicHost"`
	CAFile       string `yaml:"caFile"`
	BindDN       string `yaml:"bindDN,omitempty"`
	BindPassword string `yaml:"bindPassword,omitempty"`
}

func (s *stored) legacy() bool {
	return len(s.Directories) == 0 && (s.LDAP.BindDN != "" || (s.Users != nil && s.Users.BaseDN != ""))
}

// settings turns a file into Settings, lifting a pre-3.0 file into a one-directory list.
// lifted reports whether it was one.
func (s *stored) settings() (st Settings, lifted bool) {
	st.PreviousLDAP = s.PreviousLDAP
	st.ServerAdmins = s.ServerAdmins
	st.HideDirectoryList = s.HideList
	st.LDAP = LDAP{URL: s.LDAP.URL, StartTLS: s.LDAP.StartTLS, SkipVerify: s.LDAP.SkipVerify,
		PublicHost: s.LDAP.PublicHost, CAFile: s.LDAP.CAFile}
	st.Session, st.Mail = s.Session, s.Mail
	st.Directories = s.Directories
	if s.legacy() {
		d := Directory{ID: DefaultDirectoryID, BindDN: s.LDAP.BindDN, BindPassword: s.LDAP.BindPassword}
		if s.Users != nil {
			d.Users = *s.Users
		}
		if s.Groups != nil {
			d.Groups = *s.Groups
		}
		if s.Admin != nil {
			d.Admin = *s.Admin
		}
		if s.Password != nil {
			d.Password = *s.Password
		}
		if s.Unix != nil {
			d.Unix = *s.Unix
		}
		d.Suffix = SuffixOf(d.Users.BaseDN)
		d.Name = d.Suffix
		st.Directories = []Directory{d}
		lifted = true
	}
	if len(st.Directories) > 0 {
		st.applyDirectory(st.Directories[0])
	}
	return st, lifted
}

// forFile builds what is written to settings.yaml from cfg.
func forFile(cfg *Config) stored {
	l := cfg.LDAP
	return stored{
		PreviousLDAP: cfg.PreviousLDAP,
		LDAP:         storedLDAP{URL: l.URL, StartTLS: l.StartTLS, SkipVerify: l.SkipVerify, PublicHost: l.PublicHost, CAFile: l.CAFile},
		Directories:  cfg.Directories,
		Session:      cfg.Session,
		Mail:         cfg.Mail,
		ServerAdmins: cfg.ServerAdmins,
		HideList:     cfg.HideDirectoryList,
	}
}

// keepOldFile copies a pre-3.0 settings file aside, once, before it is first rewritten in the new shape.
func keepOldFile(path string) {
	backup := path + ".2x"
	if _, err := os.Stat(backup); err == nil {
		return
	}
	if b, err := os.ReadFile(path); err == nil {
		_ = os.WriteFile(backup, b, 0o600)
	}
}

// Directories lists the directories people can sign in to, without any account details.
func (s *Store) Directories() []DirectoryInfo {
	cfg := s.Get()
	out := make([]DirectoryInfo, 0, len(cfg.Directories))
	for _, d := range cfg.Directories {
		out = append(out, DirectoryInfo{ID: d.ID, Name: d.Name, Suffix: d.Suffix})
	}
	return out
}

// View returns the configuration as seen by one directory: the shared settings plus that directory's
// own. The boolean is false if there is no such directory.
func (s *Store) View(id string) (*Config, bool) {
	base := s.Get()
	if len(base.Directories) == 0 {
		// Nothing has been saved yet (a new install, or a test): the flat settings are the only directory.
		if id == "" {
			v := *base
			return &v, true
		}
		return nil, false
	}
	if id == "" {
		id = base.Directories[0].ID
	}
	for _, d := range base.Directories {
		if d.ID == id {
			v := *base
			v.applyDirectory(d)
			v.WithDefaults() // a directory that left a setting blank gets the same defaults as the first
			return &v, true
		}
	}
	return nil, false
}

// Suffix is the suffix of the directory these settings describe, such as dc=example,dc=com.
func (c *Settings) Suffix() string {
	for _, d := range c.Directories {
		if d.ID == c.Dir && d.Suffix != "" {
			return d.Suffix
		}
	}
	return SuffixOf(c.Users.BaseDN)
}

// WithinOrEqual reports whether dn is base or lies below it. Names are compared the way the directory
// does (case and spacing don't matter). An unreadable name is never within anything.
func WithinOrEqual(base, dn string) bool {
	b, err1 := ldap.ParseDN(base)
	d, err2 := ldap.ParseDN(dn)
	if err1 != nil || err2 != nil || len(b.RDNs) == 0 {
		return false
	}
	return b.AncestorOfFold(d) || b.EqualFold(d)
}

// validateDirectories checks the list as a whole: every directory has its own name and suffix, no suffix
// sits inside another, and every container a directory names lies inside that directory's own suffix, so
// a directory can never be pointed at another one's entries.
func validateDirectories(list []Directory) error {
	ids := map[string]bool{}
	for i, d := range list {
		if d.ID == "" || strings.ContainsAny(d.ID, " /?#&\t\n") {
			return errors.New("every directory needs a short name without spaces")
		}
		if ids[strings.ToLower(d.ID)] {
			return fmt.Errorf("there are two directories called %q", d.ID)
		}
		ids[strings.ToLower(d.ID)] = true
		if d.Suffix == "" {
			continue // an external server: Dapper doesn't know the suffix, and there is only one directory
		}
		if _, err := ldap.ParseDN(d.Suffix); err != nil {
			return fmt.Errorf("%q isn't a valid directory name", d.Suffix)
		}
		for _, other := range list[:i] {
			if other.Suffix != "" && (WithinOrEqual(other.Suffix, d.Suffix) || WithinOrEqual(d.Suffix, other.Suffix)) {
				return fmt.Errorf("the directories %q and %q overlap", other.Suffix, d.Suffix)
			}
		}
		if len(list) < 2 {
			continue // one directory can't reach into another; don't turn away a working 2.x setup
		}
		for what, dn := range map[string]string{
			"users container": d.Users.BaseDN, "suspended-people container": d.Users.SuspendedBaseDN,
			"groups container": d.Groups.BaseDN, "administrators group": d.Admin.GroupDN,
		} {
			if dn != "" && !WithinOrEqual(d.Suffix, dn) {
				return fmt.Errorf("the %s of %q (%s) must be inside %s", what, d.ID, dn, d.Suffix)
			}
		}
	}
	return nil
}

// DirectoryOf returns the id of the directory that holds dn, if any. Directories never overlap, so there
// is at most one.
func (s *Store) DirectoryOf(dn string) (string, bool) {
	if len(s.Get().Directories) == 0 {
		return "", true // the one implicit directory
	}
	for _, d := range s.Get().Directories {
		if d.Suffix != "" && WithinOrEqual(d.Suffix, dn) {
			return d.ID, true
		}
	}
	// An external server: one directory whose suffix Dapper doesn't know.
	if list := s.Get().Directories; len(list) == 1 && list[0].Suffix == "" {
		return list[0].ID, true
	}
	return "", false
}

// ensureDirectory gives a configured install its directory list. A deployment set up only with
// environment variables has no settings file to lift one from.
func (c *Config) ensureDirectory() {
	if len(c.Directories) == 0 && len(c.Missing()) == 0 {
		c.Directories = c.syncDirectory()
		c.Dir = c.Directories[0].ID
	}
}

// Remove takes a directory out of the settings. The last directory can't be removed. Nothing in the
// directory server itself is touched.
func (s *Store) Remove(id string) error {
	cur := s.Get()
	var keep []Directory
	found := false
	for _, d := range cur.Directories {
		if d.ID == id {
			found = true
			continue
		}
		keep = append(keep, d)
	}
	switch {
	case !found:
		return fmt.Errorf("there is no directory called %q", id)
	case len(keep) == 0:
		return errors.New("the last directory can't be removed")
	}
	c := *cur
	c.Directories = keep
	c.applyDirectory(keep[0]) // the live view is always the first directory
	c.WithDefaults()
	return s.saveList(&c)
}

// ServerAdminGroup is the group whose members are server administrators: the directory it is in, and its DN.
func (s *Store) ServerAdminGroup() (dir, groupDN string) {
	cur := s.Get()
	if cur.ServerAdmins.Directory != "" && cur.ServerAdmins.GroupDN != "" {
		return cur.ServerAdmins.Directory, cur.ServerAdmins.GroupDN
	}
	first, _ := s.View("")
	if first == nil {
		return "", ""
	}
	return first.Dir, first.Admin.GroupDN
}

// SetServerAdmins designates the server administrators' group. The directory must exist.
func (s *Store) SetServerAdmins(dir, groupDN string) error {
	if _, ok := s.View(dir); !ok {
		return fmt.Errorf("there is no directory called %q", dir)
	}
	if strings.TrimSpace(groupDN) == "" {
		return errors.New("name the group")
	}
	c := *s.Get()
	c.ServerAdmins = ServerAdmins{Directory: dir, GroupDN: strings.TrimSpace(groupDN)}
	return s.saveList(&c)
}

// SetHideDirectoryList turns the public list of directory names on the sign-in page off (true) or on (false).
func (s *Store) SetHideDirectoryList(hide bool) error {
	c := *s.Get()
	c.HideDirectoryList = hide
	return s.saveList(&c)
}

// ResolveDirectory finds the directory a person named on the sign-in page: its id (what the list sends) or, when the
// list is hidden, the name or base name they typed, in any letter case. Nothing typed means the first directory.
func (s *Store) ResolveDirectory(text string) (string, bool) {
	text = strings.TrimSpace(text)
	if text == "" {
		if v, ok := s.View(""); ok {
			return v.Dir, true
		}
		return "", false
	}
	squash := func(v string) string { return strings.ToLower(strings.ReplaceAll(v, " ", "")) }
	want := squash(text)
	for _, d := range s.Get().Directories {
		if squash(d.ID) == want || squash(d.Name) == want || squash(d.Suffix) == want {
			return d.ID, true
		}
	}
	return "", false
}

// MessagesOf is a directory's own email wording (empty when it has none, or there is no such directory).
func (s *Store) MessagesOf(id string) Messages {
	for _, d := range s.Get().Directories {
		if d.ID == id || id == "" && d.ID == s.Get().Dir {
			return d.Messages
		}
	}
	return Messages{}
}

// SetMessages saves a directory's email wording and sender name.
func (s *Store) SetMessages(id string, m Messages) error {
	c := *s.Get()
	list := append([]Directory(nil), c.Directories...)
	for i := range list {
		if list[i].ID == id {
			list[i].Messages = m
			c.Directories = list
			return s.saveList(&c)
		}
	}
	return fmt.Errorf("there is no directory called %q", id)
}

// LifecycleOf is a directory's end date choices.
func (s *Store) LifecycleOf(id string) Lifecycle {
	for _, d := range s.Get().Directories {
		if d.ID == id || id == "" && d.ID == s.Get().Dir {
			return d.Lifecycle
		}
	}
	return Lifecycle{}
}

// SetLifecycle saves a directory's end date choices.
func (s *Store) SetLifecycle(id string, l Lifecycle) error {
	c := *s.Get()
	list := append([]Directory(nil), c.Directories...)
	for i := range list {
		if list[i].ID == id {
			list[i].Lifecycle = l
			c.Directories = list
			return s.saveList(&c)
		}
	}
	return fmt.Errorf("there is no directory called %q", id)
}
