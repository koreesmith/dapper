package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/koreesmith/dapper/backend/internal/config"
	"github.com/koreesmith/dapper/backend/internal/ldapclient"
	"github.com/koreesmith/dapper/backend/internal/overlays"
	"github.com/koreesmith/dapper/backend/internal/session"
)

// Importing an existing domain from another server into a new directory on the Dapper-run server.
//
// The source is only read, as its directory manager, whose name and password are used for the check and the copy and
// never stored. The new directory is created like any other (see directories.go), the entries are copied with the code
// shared with Migrate (copy.go), and the directory is added to Dapper only once the copy has been verified. The whole
// thing can be run again: what is already there is brought up to date, and nothing is ever deleted.

type importSource struct {
	URL        string `json:"url"`
	StartTLS   bool   `json:"startTLS"`
	SkipVerify bool   `json:"skipVerify"`
	DN         string `json:"dn"`
	Password   string `json:"password"`
	Suffix     string `json:"suffix"` // which directory on the source, when it holds several
}

type importRequest struct {
	Source          importSource    `json:"source"`
	Name            string          `json:"name"`
	Settings        settingsIO      `json:"settings"` // the layout, as the person confirmed it
	AdminUsername   string          `json:"adminUsername"`
	SkipUnsupported bool            `json:"skipUnsupported"`
	KeepManager     bool            `json:"keepManager"`
	Features        bundledFeatures `json:"features"`
	Confirmed       bool            `json:"confirmed"`
}

type importCheck struct {
	migCheck
	Contexts   []string   `json:"contexts"`
	Name       string     `json:"name"`
	ID         string     `json:"id"`
	Settings   settingsIO `json:"settings"`
	Admins     []string   `json:"adminCandidates"`
	AdminGroup bool       `json:"adminGroupExists"`
}

type importResult struct {
	migResult
	ID              string  `json:"id"`
	Name            string  `json:"name"`
	Suffix          string  `json:"suffix"`
	Registered      bool    `json:"registered"`
	ManagerPassword string  `json:"managerPassword,omitempty"`
	Checks          []check `json:"checks,omitempty"`
	// Checklist is what to do to move the machines over, once the copy is verified and registered.
	Checklist []string `json:"checklist,omitempty"`
}

type importJob struct {
	Running  bool          `json:"running"`
	Phase    string        `json:"phase"`
	Done     int           `json:"done"`
	Total    int           `json:"total"`
	Error    string        `json:"error,omitempty"`
	Result   *importResult `json:"result,omitempty"`
	Started  time.Time     `json:"started"`
	Finished time.Time     `json:"finished"`
}

type importState struct {
	mu  sync.Mutex
	job importJob
	// The directory this session last imported, so it can be copied again (see importStart).
	lastID, lastSuffix string
}

func (s *Server) impSet(f func(j *importJob)) {
	s.imp.mu.Lock()
	f(&s.imp.job)
	s.imp.mu.Unlock()
}

func (s *Server) impFail(msg string) {
	s.impSet(func(j *importJob) { j.Running, j.Error, j.Finished = false, msg, time.Now() })
	log.Printf("import failed: %s", msg)
}

// ---- reading the source ----

func dialImportSource(src importSource) (*ldapclient.Client, error) {
	u := strings.TrimSpace(src.URL)
	if u == "" {
		return nil, validationError("Enter the old server's address, for example ldaps://ldap.example.org.")
	}
	if !strings.HasPrefix(strings.ToLower(u), "ldap://") && !strings.HasPrefix(strings.ToLower(u), "ldaps://") {
		return nil, validationError("The address should start with ldap:// or ldaps://.")
	}
	if strings.TrimSpace(src.DN) == "" || src.Password == "" {
		return nil, validationError("Enter the old server's directory manager name and password.")
	}
	conn, err := ldapclient.Dial(ldapclient.Server{URL: u, StartTLS: src.StartTLS, SkipVerify: src.SkipVerify})
	if err != nil {
		return nil, fmt.Errorf("Dapper couldn't reach the old server: %v", err)
	}
	if err := conn.Bind(strings.TrimSpace(src.DN), src.Password); err != nil {
		conn.Close()
		if errors.Is(err, ldapclient.ErrInvalidCredentials) {
			return nil, validationError("The old server didn't accept that name and password. Use its directory manager, for example cn=admin,dc=example,dc=com.")
		}
		return nil, err
	}
	conn.KeepSecrets() // password hashes are copied as they are, never shown
	return conn, nil
}

// pickSuffix chooses which of a server's directories to import: the one asked for, or the only one.
func pickSuffix(contexts []string, want string) (string, error) {
	var list []string
	for _, c := range contexts {
		if !strings.EqualFold(strings.TrimSpace(c), "cn=config") && strings.TrimSpace(c) != "" {
			list = append(list, c)
		}
	}
	want = strings.TrimSpace(want)
	if want != "" {
		for _, c := range list {
			if config.WithinOrEqual(c, want) && config.WithinOrEqual(want, c) {
				return c, nil
			}
		}
		return "", validationError("The old server doesn't hold a directory called “" + want + "”.")
	}
	switch len(list) {
	case 0:
		return "", validationError("The old server didn't say which directories it holds. Enter the base name of the one to import, for example dc=example,dc=com.")
	case 1:
		return list[0], nil
	}
	return "", validationError("The old server holds more than one directory (" + strings.Join(list, ", ") + "). Say which one to import.")
}

// ---- working out the layout ----

// commonParent is the container most of the entries sit directly in (the shortest, on a tie).
func commonParent(es []ldapclient.Entry) string {
	n := map[string]int{}
	for _, e := range es {
		if p := parentDN(e.DN); p != "" {
			n[p]++
		}
	}
	best := ""
	for p, c := range n {
		if best == "" || c > n[best] || c == n[best] && len(p) < len(best) {
			best = p
		}
	}
	return best
}

func majorityRDN(es []ldapclient.Entry) string {
	n := map[string]int{}
	for _, e := range es {
		if a, _ := rdnParts(e.DN); a != "" {
			n[strings.ToLower(a)]++
		}
	}
	best := ""
	for a, c := range n {
		if best == "" || c > n[best] || c == n[best] && a < best {
			best = a
		}
	}
	return best
}

var adminGroupNames = []string{"dapper-admins", "directory-admins", "administrators", "admins", "ldap-admins"}

// detectImportSettings works out where the people, groups and administrators live in the entries being imported, and
// how Unix accounts are set up, as Dapper settings for the person to confirm. admins lists likely administrators (the
// members of an existing administrators group, or else some of the people), adminGroup says whether the group exists.
func detectImportSettings(entries []ldapclient.Entry, suffix string) (st settingsIO, admins []string, adminGroup bool) {
	def := config.Config{}
	def.WithDefaults()
	st = toIO(&def)

	var people, groups, posix []ldapclient.Entry
	var units []string
	for _, e := range entries {
		switch migKind(e) {
		case "people":
			people = append(people, e)
		case "groups":
			groups = append(groups, e)
		case "units":
			if p := parentDN(e.DN); strings.EqualFold(p, suffix) {
				units = append(units, e.DN)
			}
		}
		if hasOC(e, "posixAccount") {
			posix = append(posix, e)
		}
	}
	sugg := suggestContainers(suffix, units)
	st.Users.BaseDN, st.Groups.BaseDN, st.Users.SuspendedBaseDN = sugg["usersBaseDN"], sugg["groupsBaseDN"], sugg["suspendedBaseDN"]
	if p := commonParent(people); p != "" {
		st.Users.BaseDN = p
	}
	if p := commonParent(groups); p != "" {
		st.Groups.BaseDN = p
	}
	if a := majorityRDN(people); a != "" {
		st.Users.RDNAttribute = a
		st.Users.LoginAttributes = []string{a}
		for _, l := range def.Users.LoginAttributes {
			if !strings.EqualFold(l, a) {
				st.Users.LoginAttributes = append(st.Users.LoginAttributes, l)
			}
		}
	}
	// A suspended container beside the people (when people are not directly under the suffix)
	if !strings.EqualFold(parentDN(st.Users.BaseDN), suffix) && parentDN(st.Users.BaseDN) != "" && !containsFold(units, st.Users.SuspendedBaseDN) {
		st.Users.SuspendedBaseDN = "ou=suspended," + parentDN(st.Users.BaseDN)
	}

	// group flavour
	var plain, unique int
	for _, g := range groups {
		switch {
		case hasOC(g, "groupOfUniqueNames"):
			unique++
		case hasOC(g, "groupOfNames"):
			plain++
		}
	}
	if unique > plain {
		st.Groups.ObjectClass, st.Groups.MemberAttribute = "groupOfUniqueNames", "uniqueMember"
	}

	// the administrators group
	st.Admin.GroupDN = "cn=dapper-admins," + st.Groups.BaseDN
	for _, name := range adminGroupNames {
		for _, g := range groups {
			if _, v := rdnParts(g.DN); strings.EqualFold(v, name) {
				st.Admin.GroupDN, adminGroup = g.DN, true
				for _, m := range g.Values(st.Groups.MemberAttribute) {
					if _, uid := rdnParts(m); uid != "" {
						admins = append(admins, uid)
					}
				}
				break
			}
		}
		if adminGroup {
			break
		}
	}
	if len(admins) == 0 {
		for _, p := range people {
			if len(admins) >= 20 {
				break
			}
			if _, v := rdnParts(p.DN); v != "" {
				admins = append(admins, v)
			}
		}
	}
	sort.Strings(admins)

	// Unix accounts
	if det := unixFrom(posix); det.Detected {
		st.Unix.Enabled = true
		if det.HomePattern != "" {
			st.Unix.HomePattern = det.HomePattern
		}
		if det.DefaultShell != "" {
			st.Unix.DefaultShell = det.DefaultShell
		}
		// New accounts are numbered from the range, so it must reach down to the ones that exist.
		for _, e := range posix {
			if n, err := strconv.Atoi(first(e.Values("uidNumber"))); err == nil && n > 0 && n < st.Unix.UIDMin {
				st.Unix.UIDMin = n
			}
		}
		for _, e := range entries {
			if hasOC(e, "shadowAccount") {
				st.Unix.Shadow = true
			}
			if hasOC(e, "ldapPublicKey") {
				st.Unix.SSHKeys = true
			}
		}
	}
	return
}

func containsFold(list []string, v string) bool {
	for _, x := range list {
		if strings.EqualFold(x, v) {
			return true
		}
	}
	return false
}

// importNames suggests the directory's id and display name from its base entry.
func importNames(entries []ldapclient.Entry, suffix string, taken []string) (id, name string) {
	var labels []string
	for _, p := range strings.Split(suffix, ",") {
		if k, v, ok := strings.Cut(strings.TrimSpace(p), "="); ok && strings.EqualFold(k, "dc") {
			labels = append(labels, v)
		}
	}
	domain := strings.Join(labels, ".")
	if domain == "" {
		_, domain = rdnParts(suffix)
	}
	for _, e := range entries {
		if strings.EqualFold(e.DN, suffix) {
			name = first(e.Values("o"))
		}
	}
	if name == "" {
		name = domain
	}
	return directoryIDFor(domain, taken), name
}

// ---- the check ----

func (s *Server) directoryIDs() []string {
	var ids []string
	for _, d := range s.store.Directories() {
		ids = append(ids, d.ID)
	}
	return ids
}

// analyseImport reads the source and compares it with what the new server can hold.
func (s *Server) analyseImport(cc *ldapclient.Client, src importSource) (*importCheck, []ldapclient.Entry, error) {
	conn, err := dialImportSource(src)
	if err != nil {
		return nil, nil, err
	}
	defer conn.Close()
	ctxs, _ := conn.NamingContexts()
	suffix, err := pickSuffix(ctxs, src.Suffix)
	if err != nil {
		return &importCheck{migCheck: migCheck{Blockers: []string{err.Error()}, Warnings: []string{}, Unsupported: []migUnsupported{}, Hashes: []migHash{}, Kinds: map[string]int{}, Carry: []string{}, NotCarried: []string{}}, Contexts: ctxs}, nil, nil
	}
	entries, err := conn.SearchComplete(suffix, "(objectClass=*)", []string{"*"})
	if err != nil {
		return nil, nil, fmt.Errorf("couldn't read the old directory: %w", err)
	}
	if len(entries) > maxMigrationEntries {
		return nil, nil, validationError(fmt.Sprintf("The old directory has %d entries, more than can be imported in one go (%d).", len(entries), maxMigrationEntries))
	}
	rep := &importCheck{Contexts: ctxs, migCheck: migCheck{Suffix: suffix, Entries: len(entries), Kinds: map[string]int{}, Unsupported: []migUnsupported{},
		Hashes: []migHash{}, Carry: []string{}, NotCarried: []string{}, Blockers: []string{}, Warnings: []string{}, TargetFound: true}}
	for _, e := range entries {
		rep.Kinds[migKind(e)]++
	}
	if len(entries) == 0 {
		rep.Blockers = append(rep.Blockers, "Nothing was found under "+suffix+" on the old server. Check the directory manager's name and that it can read the whole directory.")
	}
	if err := checkNewSuffix(suffix, s.store.Directories()); err != nil {
		rep.Blockers = append(rep.Blockers, err.Error())
	}
	rep.Hashes, rep.PlainText = hashReport(entries)
	addHashWarnings(&rep.migCheck)

	classes, e1 := cc.ObjectClassNames()
	attrs, e2 := cc.AttributeNames()
	if e1 != nil || e2 != nil || classes == nil || attrs == nil {
		rep.Warnings = append(rep.Warnings, "Dapper couldn't read the new server's schema, so it can't tell you in advance whether everything will fit.")
	} else {
		rep.Unsupported, rep.Affected = schemaReport(entries, classes, attrs)
		if rep.Affected > 0 {
			rep.Warnings = append(rep.Warnings, fmt.Sprintf("%d entries use schema the new server doesn't have. Add the schema to the new server first (Server, then Schemas), or choose to leave those entries out.", rep.Affected))
		}
	}
	rep.NotCarried = append(rep.NotCarried,
		"The old server's own configuration isn't read: features such as memberOf and referential integrity are chosen below, and its access rules, indexes, certificate and replication settings are not copied.",
		"When each person last changed their password isn't copied, so password expiry clocks start again from the import.")

	rep.ID, rep.Name = importNames(entries, suffix, s.directoryIDs())
	rep.Settings, rep.Admins, rep.AdminGroup = detectImportSettings(entries, suffix)
	return rep, entries, nil
}

// importContext checks that the request is for a Dapper-run server and that the server settings are unlocked.
func (s *Server) importContext(w http.ResponseWriter, sess *session.Session) *ldapclient.Client {
	if !s.dapperRuns() {
		fail(w, http.StatusConflict, "Importing a directory works only on a directory server that Dapper runs.")
		return nil
	}
	cc := sess.ConfigConn(configIdle)
	if cc == nil {
		fail(w, http.StatusForbidden, "Importing a directory changes the server's configuration, so it needs the server settings unlocked. Unlock them on the Server page and try again.")
	}
	return cc
}

func (s *Server) importCheckHandler(w http.ResponseWriter, r *http.Request, sess *session.Session) {
	var in struct {
		Source importSource `json:"source"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		fail(w, http.StatusBadRequest, "Invalid request.")
		return
	}
	cc := s.importContext(w, sess)
	if cc == nil {
		return
	}
	rep, _, err := s.analyseImport(cc, in.Source)
	if err != nil {
		failLDAP(w, err)
		return
	}
	writeJSON(w, rep)
}

// ---- the copy ----

func (s *Server) importStatus(w http.ResponseWriter, _ *http.Request, _ *session.Session) {
	s.imp.mu.Lock()
	defer s.imp.mu.Unlock()
	writeJSON(w, s.imp.job)
}

// importAck forgets a finished job (and with it the directory manager's password the page has now shown).
func (s *Server) importAck(w http.ResponseWriter, _ *http.Request, _ *session.Session) {
	s.imp.mu.Lock()
	if !s.imp.job.Running {
		s.imp.job = importJob{}
	}
	s.imp.mu.Unlock()
	writeJSON(w, map[string]bool{"ok": true})
}

func (s *Server) importStart(w http.ResponseWriter, r *http.Request, sess *session.Session) {
	var req importRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		fail(w, http.StatusBadRequest, "Invalid request.")
		return
	}
	if !req.Confirmed {
		fail(w, http.StatusBadRequest, "Please approve the import first.")
		return
	}
	if strings.TrimSpace(req.AdminUsername) == "" {
		fail(w, http.StatusBadRequest, "Say which person is to be this directory's first administrator.")
		return
	}
	cc := s.importContext(w, sess)
	if cc == nil {
		return
	}
	s.imp.mu.Lock()
	if s.imp.job.Running {
		s.imp.mu.Unlock()
		fail(w, http.StatusConflict, "An import is already running.")
		return
	}
	s.imp.mu.Unlock()

	// A directory this session imported a moment ago may be copied again (to catch up before cutover).
	// Otherwise the domain must be new to Dapper, which analyseImport reports as a blocker.
	rep, entries, err := s.analyseImportForRun(cc, req.Source)
	if err != nil {
		failLDAP(w, err)
		return
	}
	if len(rep.Blockers) > 0 {
		fail(w, http.StatusBadRequest, rep.Blockers[0])
		return
	}
	if rep.Affected > 0 && !req.SkipUnsupported {
		fail(w, http.StatusBadRequest, "Some entries use schema the new server doesn't have. Add it to the new server, or choose to leave those entries out.")
		return
	}
	id, name := rep.ID, strings.TrimSpace(req.Name)
	if name == "" {
		name = rep.Name
	}
	s.imp.mu.Lock()
	again := rep.Suffix == s.imp.lastSuffix && s.imp.lastSuffix != ""
	if again {
		id = s.imp.lastID
	}
	s.imp.job = importJob{Running: true, Phase: "Starting", Started: time.Now()}
	s.imp.mu.Unlock()
	audit(sess, "directory.import", rep.Suffix, "source", strings.TrimSpace(req.Source.URL))

	go s.runImport(cc, req, rep.Suffix, id, name, entries, again)
	writeJSONStatus(w, http.StatusAccepted, map[string]bool{"started": true})
}

// analyseImportForRun is analyseImport, except that a domain this session already imported is not a blocker.
func (s *Server) analyseImportForRun(cc *ldapclient.Client, src importSource) (*importCheck, []ldapclient.Entry, error) {
	rep, entries, err := s.analyseImport(cc, src)
	if err != nil || rep == nil {
		return rep, entries, err
	}
	s.imp.mu.Lock()
	last := s.imp.lastSuffix
	s.imp.mu.Unlock()
	if last != "" && strings.EqualFold(rep.Suffix, last) {
		keep := rep.Blockers[:0]
		for _, b := range rep.Blockers {
			if !strings.Contains(b, "already manages") {
				keep = append(keep, b)
			}
		}
		rep.Blockers = keep
	}
	return rep, entries, nil
}

func (s *Server) runImport(cc *ldapclient.Client, req importRequest, suffix, id, name string, entries []ldapclient.Entry, again bool) {
	s.dirMu.Lock()
	defer s.dirMu.Unlock()

	var (
		tgt       *ldapclient.Client
		managerPW string
		managerDN string
		kept      bool
		st        = req.Settings
	)
	view, registered := s.store.View(id)
	registered = registered && again
	if registered {
		s.impSet(func(j *importJob) { j.Phase = "Connecting to the new directory" })
		c, err := dialSvc(view)
		if err != nil {
			s.impFail("Couldn't sign in to the new directory: " + err.Error())
			return
		}
		tgt, managerDN = c, view.LDAP.BindDN
	} else {
		if !again {
			if err := checkNewSuffix(suffix, s.store.Directories()); err != nil {
				s.impFail(err.Error())
				return
			}
		}
		s.impSet(func(j *importJob) { j.Phase = "Creating the directory on the new server" })
		folder, err := askForFolder(id, 30*time.Second)
		if err != nil {
			s.impFail("Couldn't make a data folder for the new directory: " + err.Error() + ".")
			return
		}
		creds := migCreds{SourceDN: req.Source.DN, SourcePassword: req.Source.Password, KeepManager: req.KeepManager}
		managerDN, managerPW, kept = chooseManager(suffix, creds, func() string { return generatePassword(24) })
		dbDN, err := createDatabase(cc, suffix, managerDN, managerPW, folder)
		if err != nil {
			_, msg := friendlyOverlayError(err, "the directory")
			s.impFail("Couldn't create the directory on the new server. " + msg)
			return
		}
		s.imp.mu.Lock()
		s.imp.lastID, s.imp.lastSuffix = id, suffix // from here on a repeat run knows this database is ours
		s.imp.mu.Unlock()
		ctx := overlays.Context{Suffix: suffix, UsersBase: st.Users.BaseDN, GroupsBase: st.Groups.BaseDN,
			GroupClass: st.Groups.ObjectClass, MemberAttr: st.Groups.MemberAttribute, PlaceholderDN: "cn=placeholder," + st.Groups.BaseDN}
		if err := enableOverlaysWith(cc, dbDN, suffix, req.Features, ctx, true); err != nil {
			s.impFail("Couldn't turn on the chosen features: " + err.Error())
			return
		}
		c, err := ldapclient.Dial(ldapclient.Server{URL: bundledURL(), CAFile: s.caPath()})
		if err != nil {
			s.impFail("Couldn't connect to the new directory: " + err.Error())
			return
		}
		if err := c.Bind(managerDN, managerPW); err != nil {
			c.Close()
			s.impFail("Couldn't sign in to the new directory as its manager: " + err.Error())
			return
		}
		tgt = c
	}
	defer tgt.Close()
	tgt.KeepSecrets() // so the check can compare password hashes too

	// A database that already held entries (not ours) must not be mixed into.
	if !again && !registered {
		if have, err := tgt.SearchComplete(suffix, "(objectClass=*)", []string{"1.1"}); err == nil && len(have) > 0 {
			s.impFail("The server already holds entries under " + suffix + " that did not come from this import, so Dapper stopped without copying anything. Remove them first.")
			return
		}
	}

	classes, _ := cc.ObjectClassNames()
	attrs, _ := cc.AttributeNames()
	res := &importResult{ID: id, Name: name, Suffix: suffix}
	res.SourceEntries, res.ManagerDN, res.ManagerKept = len(entries), managerDN, kept
	todo, skipped := partitionSupported(entries, classes, attrs)
	res.Skipped = len(skipped)
	todo = orderForCopy(todo)
	s.impSet(func(j *importJob) { j.Phase, j.Total, j.Done = "Copying", 2*len(todo), 0 })
	tally := copyEntries(tgt, todo, func(i int) { s.impSet(func(j *importJob) { j.Done = i }) })
	res.Added, res.Updated, res.Unchanged, res.Failed, res.Failures = tally.Added, tally.Updated, tally.Unchanged, tally.Failed, tally.Failures

	s.impSet(func(j *importJob) { j.Phase, j.Done = "Checking the copy", len(todo) })
	back, err := tgt.SearchComplete(suffix, "(objectClass=*)", []string{"*"})
	if err != nil {
		s.impFail("The copy was made, but Dapper couldn't read the new directory to check it: " + err.Error())
		return
	}
	v := verifyCopy(back, todo, skipped, func(i int) { s.impSet(func(j *importJob) { j.Done = len(todo) + i }) })
	res.Identical, res.Mismatched, res.MismatchSample, res.Extras, res.ExtrasSample = v.Identical, v.Mismatched, v.MismatchSample, v.Extras, v.ExtrasSample
	res.Verified = res.Failed == 0 && res.Mismatched == 0

	if res.Verified && !registered {
		s.impSet(func(j *importJob) { j.Phase = "Adding the directory to Dapper" })
		st.LDAP.URL, st.LDAP.StartTLS, st.LDAP.SkipVerify = bundledURL(), false, false
		st.LDAP.BindDN, st.LDAP.BindPassword = managerDN, managerPW
		cfg := s.newDirectoryConfig(st, id, name, suffix)
		admin := setupAdmin{Mode: "person", Username: req.AdminUsername}
		checks, err := s.prepareDirectory(cfg, true, admin)
		var inc setupIncomplete
		switch {
		case errors.As(err, &inc):
			res.Checks = inc.checks
			s.impFail("The entries were copied and checked, but the directory isn't ready for Dapper yet: " + inc.Error())
			s.impKeep(res)
			return
		case err != nil:
			s.impFail("The entries were copied and checked, but Dapper couldn't finish preparing the directory: " + err.Error())
			s.impKeep(res)
			return
		}
		res.Checks = checks
		if err := s.store.Save(cfg); err != nil {
			s.impFail("The directory is ready but Dapper couldn't save its settings: " + err.Error())
			return
		}
		res.Registered = true
		if !kept {
			res.ManagerPassword = managerPW
		}
	} else if registered {
		res.Registered = true
	}
	if res.Verified && res.Registered {
		res.Checklist = importChecklist(s.serverHost(), envOr("LDAPS_PORT", "636"), suffix, res, kept, req.Source.URL)
	}
	s.impSet(func(j *importJob) {
		j.Running, j.Phase, j.Done, j.Total, j.Result, j.Finished = false, "Finished", len(todo)*2, len(todo)*2, res, time.Now()
	})
	log.Printf("import finished: %d added, %d updated, %d unchanged, %d failed, verified=%v", res.Added, res.Updated, res.Unchanged, res.Failed, res.Verified)
}

// impKeep notes that the copy up to now is in place, so running the import again carries on from it.
func (s *Server) impKeep(res *importResult) {
	s.impSet(func(j *importJob) { j.Result = res })
}
