package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/koreesmith/dapper/backend/internal/config"
	"github.com/koreesmith/dapper/backend/internal/ldapclient"
	"github.com/koreesmith/dapper/backend/internal/overlays"
	"github.com/koreesmith/dapper/backend/internal/session"
)

// Migration of an existing directory into a Dapper-run server.
//
// The old server stays untouched: Dapper only reads it, as its directory manager (entered for each check or copy and
// never stored). The new server gets a directory with the same base name, so every name, group and client setting
// stays valid. The copy can be repeated until the person switches Dapper over, and the switch can be undone.

const maxMigrationEntries = 200000

// ---- state ----

type migJob struct {
	Running  bool       `json:"running"`
	Phase    string     `json:"phase"`
	Done     int        `json:"done"`
	Total    int        `json:"total"`
	Error    string     `json:"error,omitempty"`
	Result   *migResult `json:"result,omitempty"`
	Started  time.Time  `json:"started"`
	Finished time.Time  `json:"finished"`
}

type migTarget struct {
	suffix, managerDN, managerPW string
	kept                         bool // the manager's name and password are the old server's, not generated
	verified                     bool
}

type migState struct {
	mu     sync.Mutex
	job    migJob
	target migTarget
}

type migResult struct {
	SourceEntries   int      `json:"sourceEntries"`
	Added           int      `json:"added"`
	Updated         int      `json:"updated"`
	Unchanged       int      `json:"unchanged"`
	Skipped         int      `json:"skipped"`
	Failed          int      `json:"failed"`
	Failures        []string `json:"failures,omitempty"`
	Identical       int      `json:"identical"`
	Mismatched      int      `json:"mismatched"`
	MismatchSample  []string `json:"mismatchSample,omitempty"`
	Extras          int      `json:"extras"`
	ExtrasSample    []string `json:"extrasSample,omitempty"`
	Verified        bool     `json:"verified"`
	CarriedOverlays []string `json:"carriedOverlays,omitempty"`
	ManagerDN       string   `json:"managerDN"`
	ManagerKept     bool     `json:"managerKept"`
}

func (s *Server) migJobSnapshot() migJob {
	s.mig.mu.Lock()
	defer s.mig.mu.Unlock()
	return s.mig.job
}

// chooseManager decides the new directory's manager account. Keeping the old one means the same login and password
// the person typed for the old server, as long as that login lives inside the directory being copied (a login such as
// cn=admin,cn=config belongs to the old server's own configuration and can't be reused).
func chooseManager(suffix string, c migCreds, generate func() string) (dn, pw string, kept bool) {
	old := strings.TrimSpace(c.SourceDN)
	if c.KeepManager && c.SourcePassword != "" && old != "" && strings.HasSuffix(strings.ToLower(old), strings.ToLower(suffix)) {
		return old, c.SourcePassword, true
	}
	return "cn=admin," + suffix, generate(), false
}

// ---- the check ----

type migUnsupported struct {
	Kind   string   `json:"kind"` // object class or attribute
	Name   string   `json:"name"`
	Count  int      `json:"count"`
	Sample []string `json:"sample"`
}

type migHash struct {
	Scheme    string `json:"scheme"`
	Count     int    `json:"count"`
	Supported bool   `json:"supported"`
}

type migCheck struct {
	Suffix        string           `json:"suffix"`
	Entries       int              `json:"entries"`
	Kinds         map[string]int   `json:"kinds"`
	Unsupported   []migUnsupported `json:"unsupported"`
	Affected      int              `json:"affectedEntries"`
	Hashes        []migHash        `json:"hashes"`
	PlainText     int              `json:"plainText"`
	Carry         []string         `json:"carryOverlays"`
	NotCarried    []string         `json:"notCarried"`
	OverlaysKnown bool             `json:"overlaysKnown"`
	Blockers      []string         `json:"blockers"`
	Warnings      []string         `json:"warnings"`
	TargetFound   bool             `json:"targetFound"`
	Host          string           `json:"host,omitempty"`
}

type migCreds struct {
	SourceDN        string `json:"sourceDN"`
	SourcePassword  string `json:"sourcePassword"`
	SkipUnsupported bool   `json:"skipUnsupported"`
	// KeepManager makes the new server's directory manager the old one (same name, same password), so
	// applications that sign in as it keep working. Otherwise a new password is generated.
	KeepManager bool `json:"keepManager"`
	Confirmed   bool `json:"confirmed"`
}

func (s *Server) dialSource(c migCreds) (*ldapclient.Client, error) {
	conn, err := ldapclient.Dial(s.server())
	if err != nil {
		return nil, fmt.Errorf("Dapper couldn't reach the old server: %v", err)
	}
	if err := conn.Bind(strings.TrimSpace(c.SourceDN), c.SourcePassword); err != nil {
		conn.Close()
		if errors.Is(err, ldapclient.ErrInvalidCredentials) {
			return nil, validationError("The old server didn't accept that name and password. Use its directory manager, for example cn=admin,dc=example,dc=com.")
		}
		return nil, err
	}
	conn.KeepSecrets() // password hashes are copied as they are, never shown
	return conn, nil
}

// sourceSuffix is the base name of the directory Dapper manages on the old server.
func (s *Server) sourceSuffix(c *ldapclient.Client) string {
	base := strings.ToLower(s.c().Users.BaseDN)
	if ctxs, err := c.NamingContexts(); err == nil {
		for _, x := range ctxs {
			if strings.HasSuffix(base, strings.ToLower(x)) {
				return x
			}
		}
	}
	return suffixOf(s.c().Users.BaseDN)
}

type migOverlay struct {
	ID     string
	Values map[string]string
}

// sourceOverlays reads the overlays of the old server when the person has unlocked its settings.
func (s *Server) sourceOverlays(sess *session.Session) (carry []migOverlay, skip []string, aclRules int, known bool) {
	cc := sess.ConfigConn(configIdle)
	if cc == nil {
		return nil, nil, 0, false
	}
	st, err := loadOverlayState(cc, s.c().Users.BaseDN)
	if err != nil {
		return nil, nil, 0, false
	}
	for _, id := range []string{"auditlog", "lastbind", "memberof", "ppolicy", "refint", "syncprov", "unique"} {
		o := st.Overlays[id]
		if !overlays.Active(id, o) {
			continue
		}
		isCarried := false
		for _, c := range carriedOverlays {
			if c == id {
				isCarried = true
			}
		}
		if isCarried {
			carry = append(carry, migOverlay{ID: id, Values: overlays.Values(id, o, nil)})
		} else {
			skip = append(skip, id)
		}
	}
	if e, err := cc.GetAttrs(st.DBDN, []string{"olcAccess"}); err == nil {
		aclRules = len(e.Values("olcAccess"))
	}
	return carry, skip, aclRules, true
}

var overlayNames = map[string]string{
	"memberof": "memberOf", "refint": "referential integrity", "unique": "unique values", "lastbind": "last sign-in",
	"ppolicy": "password rules", "syncprov": "replication", "auditlog": "change logging",
}

func overlayLabel(id string) string {
	if n, ok := overlayNames[id]; ok {
		return n
	}
	return id
}

// analyse reads the old directory and compares it with what the new server can hold.
func (s *Server) analyse(sess *session.Session, creds migCreds) (*migCheck, []ldapclient.Entry, error) {
	src, err := s.dialSource(creds)
	if err != nil {
		return nil, nil, err
	}
	defer src.Close()
	suffix := s.sourceSuffix(src)
	entries, err := src.SearchComplete(suffix, "(objectClass=*)", []string{"*"})
	if err != nil {
		return nil, nil, fmt.Errorf("couldn't read the old directory: %w", err)
	}
	if len(entries) > maxMigrationEntries {
		return nil, nil, validationError(fmt.Sprintf("The old directory has %d entries, more than this tool carries over in one go (%d).", len(entries), maxMigrationEntries))
	}
	rep := &migCheck{Suffix: suffix, Entries: len(entries), Kinds: map[string]int{}, Unsupported: []migUnsupported{}, Hashes: []migHash{},
		Carry: []string{}, NotCarried: []string{}, Blockers: []string{}, Warnings: []string{}}
	for _, e := range entries {
		rep.Kinds[migKind(e)]++
	}
	if len(entries) == 0 {
		rep.Blockers = append(rep.Blockers, "Nothing was found under "+suffix+" on the old server. Check the directory manager's name and that it can read the whole directory.")
	}

	rep.Hashes, rep.PlainText = hashReport(entries)
	unsupportedHashes := 0
	for _, h := range rep.Hashes {
		if !h.Supported {
			unsupportedHashes += h.Count
		}
	}
	if unsupportedHashes > 0 {
		rep.Warnings = append(rep.Warnings, fmt.Sprintf("%d passwords use a storage method the new server can't check. Those people won't be able to sign in until their password is reset.", unsupportedHashes))
	}
	if rep.PlainText > 0 {
		rep.Warnings = append(rep.Warnings, fmt.Sprintf("%d passwords are stored in plain text on the old server. They are copied as they are; reset them afterwards so they are stored safely.", rep.PlainText))
	}

	// the new server
	h, herr := readHandoff()
	if herr != nil {
		_, why := diagnoseNoHandoff(herr)
		rep.Blockers = append(rep.Blockers, why)
	} else {
		rep.Host = h.Host
		cc, err := s.configConn(h)
		if err != nil {
			rep.Blockers = append(rep.Blockers, "Dapper found the new server's first-start file but couldn't connect to it: "+err.Error()+".")
		} else {
			defer cc.Close()
			rep.TargetFound = true
			classes, e1 := cc.ObjectClassNames()
			attrs, e2 := cc.AttributeNames()
			if e1 != nil || e2 != nil || classes == nil || attrs == nil {
				rep.Warnings = append(rep.Warnings, "Dapper couldn't read the new server's schema, so it can't tell you in advance whether everything will fit.")
			} else {
				rep.Unsupported, rep.Affected = schemaReport(entries, classes, attrs)
				affected := rep.Affected
				if affected > 0 {
					rep.Warnings = append(rep.Warnings, fmt.Sprintf("%d entries use schema the new server doesn't have. Add the schema to the new server first (Server → Schemas), or choose to leave those entries out.", affected))
				}
			}
		}
	}

	// features on the old server
	carry, skip, acls, known := s.sourceOverlays(sess)
	rep.OverlaysKnown = known
	for _, c := range carry {
		rep.Carry = append(rep.Carry, c.ID)
	}
	if known {
		for _, id := range skip {
			rep.NotCarried = append(rep.NotCarried, "The “"+overlayLabel(id)+"” feature is on at the old server. Set it up again on the new one under Server after switching.")
		}
		if acls > 0 {
			rep.NotCarried = append(rep.NotCarried, fmt.Sprintf("The old server's %d access rules aren't copied. The new server starts with sensible defaults; review them under Server.", acls))
		}
	} else {
		rep.Warnings = append(rep.Warnings, "Unlock the server settings on the Server page first if you want Dapper to carry over features such as memberOf and to list what it can't carry over.")
	}
	rep.NotCarried = append(rep.NotCarried,
		"Indexes, the server's certificate, replication settings and anything else in the old server's own configuration aren't copied. The new server has its own certificate and indexes for the usual attributes.",
		"When each person last changed their password isn't copied, so password expiry clocks start again from the move.")
	return rep, entries, nil
}

func (s *Server) migrationEligible(w http.ResponseWriter) bool {
	if s.dapperRuns() {
		fail(w, http.StatusConflict, "This directory server is already run by Dapper, so there is nothing to migrate.")
		return false
	}
	return true
}

func (s *Server) migrationCheckHandler(w http.ResponseWriter, r *http.Request, sess *session.Session) {
	if !s.migrationEligible(w) {
		return
	}
	var in migCreds
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || strings.TrimSpace(in.SourceDN) == "" || in.SourcePassword == "" {
		fail(w, http.StatusBadRequest, "Enter the old server's directory manager name and password.")
		return
	}
	rep, _, err := s.analyse(sess, in)
	if err != nil {
		failLDAP(w, err)
		return
	}
	audit(sess, "migration.check", rep.Suffix)
	writeJSON(w, rep)
}

// diagnoseNoHandoff says, in plain words, why Dapper has no first-start file from a new server to work with.
func diagnoseNoHandoff(readErr error) (reason, message string) {
	if !os.IsNotExist(readErr) {
		return "unusable", "Dapper found the new server's first-start file but couldn't use it: " + readErr.Error() + "."
	}
	dir := filepath.Dir(handoffPath())
	if _, err := os.Stat(dir); err != nil {
		return "no-volume", "Dapper wasn't started together with its directory server: the folder they share (" + dir + ") isn't there. Start both with the command below."
	}
	u, err := url.Parse(bundledURL())
	if err != nil || u.Host == "" {
		return "server-down", "Dapper can't tell where the new server is. Check DAPPER_BUNDLED_URL."
	}
	host := u.Host
	if u.Port() == "" {
		host = net.JoinHostPort(u.Hostname(), "636")
	}
	c, err := net.DialTimeout("tcp", host, 3*time.Second)
	if err != nil {
		return "server-down", "Dapper can't reach the new server at " + host + ". It isn't running, or it isn't on the same Docker network as Dapper. Start it with the command below."
	}
	c.Close()
	return "already-used", "The new server is running, but its one-time first-start file is gone, which means it was already set up (or a migration already used it). A new server can be migrated into only once, while it is still empty. To start over with a fresh one, see “If something goes wrong” in docs/migrating.md."
}

// ---- status ----

func (s *Server) migrationStatus(w http.ResponseWriter, _ *http.Request, _ *session.Session) {
	cfg := s.c()
	out := map[string]any{"dapperRun": s.dapperRuns(), "job": s.migJobSnapshot()}
	if cfg.PreviousLDAP != nil {
		out["canRollback"] = true
		out["previousURL"] = cfg.PreviousLDAP.URL
	}
	if !s.dapperRuns() {
		out["sourceURL"] = cfg.LDAP.URL
		nf := map[string]any{"found": false}
		h, err := readHandoff()
		if err == nil {
			nf["found"], nf["host"] = true, h.Host
			if cc, err := s.configConn(h); err == nil {
				cc.Close()
				nf["reachable"] = true
			} else {
				nf["reachable"], nf["message"] = false, "Dapper found the new server's first-start file but couldn't connect to it: "+err.Error()+"."
			}
		} else {
			nf["reason"], nf["message"] = diagnoseNoHandoff(err)
		}
		out["newServer"] = nf
	}
	s.mig.mu.Lock()
	out["readyToSwitch"] = s.mig.target.verified && s.mig.target.managerPW != ""
	out["suffix"] = s.mig.target.suffix
	s.mig.mu.Unlock()
	writeJSON(w, out)
}

// ---- the copy ----

func (s *Server) migrationCopy(w http.ResponseWriter, r *http.Request, sess *session.Session) {
	if !s.migrationEligible(w) {
		return
	}
	var in migCreds
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || strings.TrimSpace(in.SourceDN) == "" || in.SourcePassword == "" {
		fail(w, http.StatusBadRequest, "Enter the old server's directory manager name and password.")
		return
	}
	if !in.Confirmed {
		fail(w, http.StatusBadRequest, "Please approve the copy first.")
		return
	}
	s.mig.mu.Lock()
	if s.mig.job.Running {
		s.mig.mu.Unlock()
		fail(w, http.StatusConflict, "A copy is already running.")
		return
	}
	s.mig.mu.Unlock()

	// check first, on the same terms the person saw
	rep, _, err := s.analyse(sess, in)
	if err != nil {
		failLDAP(w, err)
		return
	}
	if len(rep.Blockers) > 0 {
		fail(w, http.StatusBadRequest, rep.Blockers[0])
		return
	}
	if rep.Affected > 0 && !in.SkipUnsupported {
		fail(w, http.StatusBadRequest, "Some entries use schema the new server doesn't have. Add it to the new server, or choose to leave those entries out.")
		return
	}
	carry, _, _, _ := s.sourceOverlays(sess)
	ctx := s.overlayContext()
	placeholder := s.placeholderDN()

	s.mig.mu.Lock()
	s.mig.job = migJob{Running: true, Phase: "Starting", Started: time.Now()}
	s.mig.target = migTarget{}
	s.mig.mu.Unlock()
	audit(sess, "migration.copy", rep.Suffix)

	go s.runMigration(in, rep.Suffix, carry, ctx, placeholder)
	writeJSONStatus(w, http.StatusAccepted, map[string]bool{"started": true})
}

func (s *Server) migSet(f func(j *migJob)) {
	s.mig.mu.Lock()
	f(&s.mig.job)
	s.mig.mu.Unlock()
}

func (s *Server) migFail(msg string) {
	s.migSet(func(j *migJob) { j.Running, j.Error, j.Finished = false, msg, time.Now() })
	log.Printf("migration failed: %s", msg)
}

func (s *Server) runMigration(creds migCreds, suffix string, carry []migOverlay, ctx overlays.Context, placeholder string) {
	ctx.PlaceholderDN = placeholder
	s.migSet(func(j *migJob) { j.Phase = "Connecting to the new server" })
	h, err := readHandoff()
	if err != nil {
		s.migFail("Dapper can't find the new server's first-start file any more.")
		return
	}
	cc, err := s.configConn(h)
	if err != nil {
		s.migFail("Couldn't connect to the new server: " + err.Error())
		return
	}
	defer cc.Close()

	managerDN, managerPW, kept := chooseManager(suffix, creds, func() string { return generatePassword(24) })
	s.migSet(func(j *migJob) { j.Phase = "Creating the directory on the new server" })
	dbDN, err := createDatabase(cc, suffix, managerDN, managerPW, firstDataDir)
	if err != nil {
		_, msg := friendlyOverlayError(err, "the directory")
		s.migFail("Couldn't create the directory on the new server. " + msg)
		return
	}
	var carried []string
	st := &overlays.State{DBDN: dbDN, Suffix: suffix, ModuleDN: "cn=module{0},cn=config", Overlays: map[string]*overlays.Overlay{}}
	st.Modules = []string{"memberof", "refint", "unique", "lastbind", "auditlog", "ppolicy", "syncprov"}
	for _, o := range carry {
		plan, err := overlays.BuildPlan(ctx, st, o.ID, "enable", o.Values, overlays.Facts{})
		if err != nil {
			s.migFail("Couldn't turn on “" + overlayLabel(o.ID) + "” on the new server: " + err.Error())
			return
		}
		for _, op := range plan.Ops {
			if op.Target == "data" {
				continue
			}
			if err := applyOp(cc, op); err != nil && !ldapclient.IsCode(err, ldapclient.CodeAlreadyExists) {
				s.migFail("Couldn't turn on “" + overlayLabel(o.ID) + "” on the new server: " + err.Error())
				return
			}
		}
		carried = append(carried, o.ID)
	}

	tgt, err := ldapclient.Dial(ldapclient.Server{URL: bundledURL(), CAFile: s.caPath()})
	if err != nil {
		s.migFail("Couldn't connect to the new directory: " + err.Error())
		return
	}
	defer tgt.Close()
	if err := tgt.Bind(managerDN, managerPW); err != nil {
		s.migFail("Couldn't sign in to the new directory as its manager: " + err.Error())
		return
	}
	tgt.KeepSecrets() // so the check can compare password hashes too

	s.migSet(func(j *migJob) { j.Phase = "Reading the old directory" })
	src, err := s.dialSource(creds)
	if err != nil {
		s.migFail(err.Error())
		return
	}
	defer src.Close()
	entries, err := src.SearchComplete(suffix, "(objectClass=*)", []string{"*"})
	if err != nil {
		s.migFail("Couldn't read the old directory: " + err.Error())
		return
	}
	classes, _ := cc.ObjectClassNames()
	attrs, _ := cc.AttributeNames()

	res := &migResult{SourceEntries: len(entries), CarriedOverlays: carried, ManagerDN: managerDN, ManagerKept: kept}
	todo, skipped := partitionSupported(entries, classes, attrs)
	res.Skipped = len(skipped)
	todo = orderForCopy(todo)
	s.migSet(func(j *migJob) { j.Phase, j.Total, j.Done = "Copying", 2*len(todo), 0 })

	tally := copyEntries(tgt, todo, func(i int) { s.migSet(func(j *migJob) { j.Done = i }) })
	res.Added, res.Updated, res.Unchanged, res.Failed, res.Failures = tally.Added, tally.Updated, tally.Unchanged, tally.Failed, tally.Failures

	// check the copy: every entry on the new server must equal the old one
	s.migSet(func(j *migJob) { j.Phase, j.Done = "Checking the copy", len(todo) })
	back, err := tgt.SearchComplete(suffix, "(objectClass=*)", []string{"*"})
	if err != nil {
		s.migFail("The copy was made, but Dapper couldn't read the new directory to check it: " + err.Error())
		return
	}
	v := verifyCopy(back, todo, skipped, func(i int) { s.migSet(func(j *migJob) { j.Done = len(todo) + i }) })
	res.Identical, res.Mismatched, res.MismatchSample, res.Extras, res.ExtrasSample = v.Identical, v.Mismatched, v.MismatchSample, v.Extras, v.ExtrasSample
	res.Verified = res.Failed == 0 && res.Mismatched == 0

	s.mig.mu.Lock()
	s.mig.target = migTarget{suffix: suffix, managerDN: managerDN, managerPW: managerPW, kept: kept, verified: res.Verified}
	s.mig.job.Running, s.mig.job.Phase, s.mig.job.Done, s.mig.job.Total = false, "Finished", len(todo)*2, len(todo)*2
	s.mig.job.Result, s.mig.job.Finished = res, time.Now()
	s.mig.mu.Unlock()
	log.Printf("migration copy finished: %d added, %d updated, %d unchanged, %d failed, verified=%v", res.Added, res.Updated, res.Unchanged, res.Failed, res.Verified)
}

// ---- switching over, and back ----

func managerChecklistItem(suffix string, kept bool) string {
	if kept {
		return "The directory manager is the same one as on the old server (same name, same password), so anything that signs in as it keeps working. Applications don't need the directory manager at all: give each one its own read-only account under Service accounts."
	}
	return "Anything that signs in to the directory as the old directory manager (for example cn=admin," + suffix + ") needs the NEW directory manager password shown on this page: sssd, and applications such as Semaphore, Zabbix, Nextcloud or Gitea. Better, give each application its own read-only account under Service accounts."
}

func cutoverChecklist(host, suffix string, r *migResult, keptManager bool) []string {
	l := []string{
		"Stop making changes on the old server while you switch. If anything changed since the last copy, run the copy again first: it updates what changed.",
		"Point your DNS name (or the address your machines use for the directory) at the new server. Dapper can't change DNS for you.",
		"Make sure ports 636 (LDAPS) and/or 389 (StartTLS) are open to your machines. The new server only accepts encrypted connections.",
		"Give every machine and application the new server's certificate to trust (Server → Connect your machines has the download and commands).",
		"Update `/etc/sssd/sssd.conf` or `ldap.conf` where the address, certificate or search base changed. The directory name stays " + suffix + ".",
		managerChecklistItem(suffix, keptManager),
		"The new server refuses unencrypted connections. Applications still using plain ldap:// without StartTLS must switch to StartTLS on port 389 or LDAPS on port 636, and must trust the new certificate. Web applications in a container need the certificate file mounted in; PHP on a system with SELinux may need it in the system trust store (update-ca-trust) rather than under /etc/openldap.",
		"To see which applications still fail, read the new server's log: docker logs --since 15m <server container> 2>&1 | grep -E 'TLS negotiation failure|RESULT tag=97 err=(49|13)'. err=49 is a wrong password, err=13 is an unencrypted connection, and a TLS negotiation failure means the client doesn't trust the certificate. See docs/migrating.md.",
		"Review the new server's access rules under Server (they are not copied from the old one).",
		"Turn on again, under Server, any feature that was on at the old server and isn't listed as carried over (password rules, replication, change logging).",
		"People who use SSH keys, sudo or other attributes keep them: they were copied with their entries.",
		"Password expiry clocks start again from the move, because when each password was last changed isn't copied.",
		"Keep the old server running until everything works. Rollback in Dapper is one click until you finish the migration.",
	}
	if host == "" || host == "localhost" {
		l = append([]string{"The new server's certificate is for “localhost”. Set LDAP_HOSTNAME to your real name and recreate the server's certificate before switching real machines."}, l...)
	}
	if r != nil && r.Skipped > 0 {
		l = append(l, fmt.Sprintf("%d entries were left out because they use schema the new server doesn't have.", r.Skipped))
	}
	return l
}

func (s *Server) migrationSwitch(w http.ResponseWriter, r *http.Request, sess *session.Session) {
	if !s.migrationEligible(w) {
		return
	}
	var in struct{ Confirmed bool }
	_ = json.NewDecoder(r.Body).Decode(&in)
	if !in.Confirmed {
		fail(w, http.StatusBadRequest, "Please approve the switch first.")
		return
	}
	s.mig.mu.Lock()
	t := s.mig.target
	res := s.mig.job.Result
	running := s.mig.job.Running
	s.mig.mu.Unlock()
	if running {
		fail(w, http.StatusConflict, "A copy is still running.")
		return
	}
	if !t.verified || t.managerPW == "" {
		fail(w, http.StatusConflict, "Run the copy first and wait for it to be checked. (If Dapper was restarted since the copy, run it again; that is quick and safe.)")
		return
	}
	h, err := readHandoff()
	if err != nil {
		fail(w, http.StatusConflict, "Dapper can't find the new server's first-start file any more.")
		return
	}

	cfg := *s.c()
	prev := cfg.LDAP
	cfg.PreviousLDAP = &prev
	cfg.LDAP = config.LDAP{URL: bundledURL(), BindDN: t.managerDN, BindPassword: t.managerPW, CAFile: s.caPath(), PublicHost: h.Host}
	checks, cc := s.runChecks(&cfg)
	if cc != nil {
		cc.Close()
	}
	if !allOK(checks) {
		writeJSONStatus(w, http.StatusConflict, map[string]any{"error": "The new directory isn't ready to be used by Dapper yet, so nothing was switched.", "checks": checks})
		return
	}
	if err := s.store.Save(&cfg); err != nil {
		fail(w, http.StatusInternalServerError, "Couldn't save the settings: "+err.Error()+".")
		return
	}
	s.sessions.RevokeAll("")
	_ = os.Remove(handoffPath())
	s.mig.mu.Lock()
	s.mig.target = migTarget{}
	s.mig.mu.Unlock()
	audit(sess, "migration.switch", t.suffix)
	out := map[string]any{
		"ok": true, "suffix": t.suffix, "host": h.Host,
		"managerDN": t.managerDN, "managerKept": t.kept,
		"configDN": h.ConfigDN, "configPassword": h.ConfigPassword, "certificate": h.Certificate,
		"checklist": cutoverChecklist(h.Host, t.suffix, res, t.kept),
	}
	if !t.kept {
		out["managerPassword"] = t.managerPW // a generated password is shown once; a kept one is the person's own
	}
	writeJSON(w, out)
}

// migrationRollback puts Dapper back on the old server.
func (s *Server) migrationRollback(w http.ResponseWriter, r *http.Request, sess *session.Session) {
	var in struct{ Confirmed bool }
	_ = json.NewDecoder(r.Body).Decode(&in)
	cfg := *s.c()
	if cfg.PreviousLDAP == nil {
		fail(w, http.StatusConflict, "There is nothing to roll back to.")
		return
	}
	if !in.Confirmed {
		fail(w, http.StatusBadRequest, "Please approve the rollback first.")
		return
	}
	back := cfg
	back.LDAP = *cfg.PreviousLDAP
	back.PreviousLDAP = nil
	c, err := dialSvc(&back)
	if err != nil {
		fail(w, http.StatusBadGateway, "Dapper can't reach the old server with its saved connection, so it stays on the new one: "+err.Error()+".")
		return
	}
	c.Close()
	if err := s.store.Save(&back); err != nil {
		fail(w, http.StatusInternalServerError, "Couldn't save the settings: "+err.Error()+".")
		return
	}
	s.sessions.RevokeAll("")
	audit(sess, "migration.rollback", back.LDAP.URL)
	writeJSON(w, map[string]any{"ok": true, "url": back.LDAP.URL})
}

// migrationFinish forgets the old connection (and its saved password) once the person is happy.
func (s *Server) migrationFinish(w http.ResponseWriter, r *http.Request, sess *session.Session) {
	var in struct{ Confirmed bool }
	_ = json.NewDecoder(r.Body).Decode(&in)
	cfg := *s.c()
	if cfg.PreviousLDAP == nil {
		fail(w, http.StatusConflict, "The migration is already finished.")
		return
	}
	if !in.Confirmed {
		fail(w, http.StatusBadRequest, "Please approve finishing first: after this Dapper forgets the old server's saved connection and you can't roll back.")
		return
	}
	cfg.PreviousLDAP = nil
	if err := s.store.Save(&cfg); err != nil {
		fail(w, http.StatusInternalServerError, "Couldn't save the settings: "+err.Error()+".")
		return
	}
	audit(sess, "migration.finish", "")
	writeJSON(w, map[string]bool{"ok": true})
}
