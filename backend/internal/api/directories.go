package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/go-ldap/ldap/v3"

	"github.com/koreesmith/dapper/backend/internal/config"
	"github.com/koreesmith/dapper/backend/internal/ldapclient"
	"github.com/koreesmith/dapper/backend/internal/session"
)

// Adding and removing directories on a Dapper-run server. Every directory is a database of its own on the
// one server, with its own directory manager. Creating or deleting a database needs the server's
// configuration login, which Dapper never keeps: an administrator unlocks it on the Server page, as for
// the other server-wide changes, and it is held only for that session.

var directoryIDRE = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)

// directoryIDFor makes a short name for a new directory from its domain (example.org becomes example-org),
// adding -2, -3 and so on if that name is taken.
func directoryIDFor(domain string, taken []string) string {
	id := strings.Trim(strings.ReplaceAll(strings.ToLower(strings.TrimSpace(domain)), ".", "-"), "-")
	if len(id) > 36 {
		id = strings.TrimRight(id[:36], "-")
	}
	used := map[string]bool{}
	for _, t := range taken {
		used[strings.ToLower(t)] = true
	}
	candidate := id
	for n := 2; used[candidate]; n++ {
		candidate = fmt.Sprintf("%s-%d", id, n)
	}
	return candidate
}

// checkNewSuffix refuses a directory name that one Dapper already manages holds, or that would sit inside
// (or contain) one.
func checkNewSuffix(suffix string, existing []config.DirectoryInfo) error {
	for _, d := range existing {
		switch {
		case d.Suffix == "":
			continue
		case config.WithinOrEqual(d.Suffix, suffix) && config.WithinOrEqual(suffix, d.Suffix):
			return validationError("Dapper already manages “" + suffix + "” (as “" + d.Name + "”).")
		case config.WithinOrEqual(d.Suffix, suffix) || config.WithinOrEqual(suffix, d.Suffix):
			return validationError("“" + suffix + "” overlaps “" + d.Suffix + "”, which Dapper already manages. Each directory needs a domain of its own, such as example.org and example.com.")
		}
	}
	return nil
}

// checkRemovable says whether a directory may be removed by someone signed in to signedIn.
func checkRemovable(id, signedIn string, existing []config.DirectoryInfo) error {
	found := false
	for _, d := range existing {
		if d.ID == id {
			found = true
		}
	}
	switch {
	case !found:
		return validationError("There is no such directory.")
	case id == signedIn:
		return validationError("You are signed in to this directory. Sign in to a different one to remove it.")
	case len(existing) < 2:
		return validationError("This is the only directory, so it can't be removed.")
	}
	return nil
}

// confirmsName reports whether typed is the directory's name or its domain name (case doesn't matter).
func confirmsName(typed string, d config.DirectoryInfo) bool {
	t := strings.ToLower(strings.TrimSpace(typed))
	return t != "" && (t == strings.ToLower(strings.TrimSpace(d.Name)) || t == strings.ToLower(d.Suffix))
}

// ---- asking the directory server to make or remove a data folder ----

var errNoFolderAnswer = errors.New("the directory server didn't answer. A server set up with an earlier version of Dapper needs its image updated (docker compose pull, then up -d) before it can hold more than one directory")

// askForFolder asks the server image to make the data folder of a new database, by leaving a request file in the folder
// the two share, and waits for its answer. It returns the folder. (Folders are never deleted: see directoryRemove.)
func askForFolder(name string, wait time.Duration) (string, error) {
	if !directoryIDRE.MatchString(name) {
		return "", validationError("That isn't a usable directory name.")
	}
	req := filepath.Join(filepath.Dir(handoffPath()), "db-create-"+name)
	for _, stale := range []string{req + ".done", req + ".failed"} {
		_ = os.Remove(stale)
	}
	f, err := os.OpenFile(req, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o660)
	if os.IsExist(err) {
		_ = os.Remove(req) // an earlier request that was never picked up
		f, err = os.OpenFile(req, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o660)
	}
	if err != nil {
		return "", fmt.Errorf("Dapper couldn't ask the server (is the handoff volume shared with Dapper and writable?): %w", err)
	}
	f.Close()
	defer func() { _ = os.Remove(req); _ = os.Remove(req + ".done"); _ = os.Remove(req + ".failed") }()

	deadline := time.Now().Add(wait)
	for time.Now().Before(deadline) {
		if b, err := os.ReadFile(req + ".done"); err == nil {
			return strings.TrimSpace(string(b)), nil
		}
		if b, err := os.ReadFile(req + ".failed"); err == nil {
			return "", errors.New(strings.TrimSpace(string(b)))
		}
		time.Sleep(150 * time.Millisecond)
	}
	return "", errNoFolderAnswer
}

// ---- listing ----

func (s *Server) directoriesGet(w http.ResponseWriter, _ *http.Request, sess *session.Session) {
	list := []map[string]any{}
	for _, d := range s.store.Directories() {
		list = append(list, map[string]any{"id": d.ID, "name": d.Name, "suffix": d.Suffix, "current": d.ID == sess.Dir})
	}
	writeJSON(w, map[string]any{
		"enabled":     s.dapperRuns(),
		"directories": list,
		"unlocked":    sess.ConfigConn(configIdle) != nil,
		"hideList":    s.store.Get().HideDirectoryList,
	})
}

// signInListPut turns the public list of directory names on the sign-in page on or off. Server administrators only
// (the route says so): it is a setting of the whole server, not of one directory.
func (s *Server) signInListPut(w http.ResponseWriter, r *http.Request, sess *session.Session) {
	var in struct{ HideList bool }
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		fail(w, http.StatusBadRequest, "Invalid request.")
		return
	}
	if err := s.store.SetHideDirectoryList(in.HideList); err != nil {
		fail(w, http.StatusInternalServerError, "Couldn't save that: "+err.Error()+".")
		return
	}
	audit(sess, "directories.sign-in-list", map[bool]string{true: "hidden", false: "shown"}[in.HideList])
	writeJSON(w, map[string]bool{"hideList": in.HideList})
}

// ---- adding ----

func directoryPlan(req bundledRequest, suffix, folder string) []string {
	plan := []string{
		"Create the directory “" + suffix + "” on your directory server, in a data folder of its own (" + folder + "), with its own directory manager account (cn=admin) and a generated password",
		"Create the top entry for “" + strings.TrimSpace(req.Organization) + "”",
		"Create the containers ou=people, ou=groups and ou=suspended",
		"Create the account “" + strings.ToLower(strings.TrimSpace(req.Admin.Username)) + "” as this directory's first administrator, and the group cn=dapper-admins that makes it one",
	}
	if req.Features.MemberOf {
		plan = append(plan, "Turn on “memberOf” for this directory, so each person shows which groups they belong to")
	}
	if req.Features.Refint {
		plan = append(plan, "Turn on “referential integrity” for this directory, so deleting a person also removes them from groups")
	}
	return append(plan, "Add it to Dapper, so people can choose it when they sign in. The other directories are not changed")
}

// newDirectory works out what a new directory would be called, or why it can't be added.
func (s *Server) newDirectory(req bundledRequest) (id, suffix string, st settingsIO, err error) {
	if suffix, st, err = bundledLayout(req); err != nil {
		return
	}
	existing := s.store.Directories()
	if err = checkNewSuffix(suffix, existing); err != nil {
		return
	}
	ids := make([]string, 0, len(existing))
	for _, d := range existing {
		ids = append(ids, d.ID)
	}
	id = directoryIDFor(req.Domain, ids)
	return
}

func (s *Server) directoryPreview(w http.ResponseWriter, r *http.Request, _ *session.Session) {
	var req bundledRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		fail(w, http.StatusBadRequest, "Invalid request.")
		return
	}
	id, suffix, _, err := s.newDirectory(req)
	if err != nil {
		failLDAP(w, err)
		return
	}
	writeJSON(w, map[string]any{"id": id, "suffix": suffix, "plan": directoryPlan(req, suffix, firstDataDir+"/"+id)})
}

// newDirectoryConfig is the configuration that includes the new directory (as the one its flat fields
// describe). Everything shared between directories stays as it is.
func (s *Server) newDirectoryConfig(st settingsIO, id, name, suffix string) *config.Config {
	cur := s.store.Get()
	base := config.Settings{
		LDAP:         config.LDAP{PublicHost: cur.LDAP.PublicHost, CAFile: cur.LDAP.CAFile},
		PreviousLDAP: cur.PreviousLDAP,
		Directories:  append(append([]config.Directory(nil), cur.Directories...), config.Directory{ID: id, Name: name, Suffix: suffix}),
		Dir:          id,
	}
	merged := applyIO(base, st)
	merged.Session, merged.Mail = cur.Session, cur.Mail // shared by every directory; what the form held is ignored
	cfg := &config.Config{Listen: cur.Listen, Static: cur.Static, DataDir: cur.DataDir, Settings: merged}
	cfg.WithDefaults()
	return cfg
}

func (s *Server) directoryCreate(w http.ResponseWriter, r *http.Request, sess *session.Session) {
	var req bundledRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		fail(w, http.StatusBadRequest, "Invalid request.")
		return
	}
	if !s.dapperRuns() {
		fail(w, http.StatusConflict, "Adding a directory works only on a directory server that Dapper runs.")
		return
	}
	req.Admin.Mode = "new"
	if err := validateFirstAdmin(req.Admin); err != nil {
		failLDAP(w, err)
		return
	}
	if !req.Confirmed {
		fail(w, http.StatusBadRequest, "Please approve the changes Dapper will make first.")
		return
	}
	cc := sess.ConfigConn(configIdle)
	if cc == nil {
		fail(w, http.StatusForbidden, "Adding a directory changes the server's configuration, so it needs the server settings unlocked. Unlock them on the Server page and try again.")
		return
	}
	s.dirMu.Lock()
	defer s.dirMu.Unlock()
	id, suffix, st, err := s.newDirectory(req)
	if err != nil {
		failLDAP(w, err)
		return
	}

	folder, err := askForFolder(id, 30*time.Second)
	if err != nil {
		fail(w, http.StatusBadGateway, "Couldn't make a data folder for the new directory: "+err.Error()+".")
		return
	}
	managerPW := generatePassword(24)
	st.LDAP.BindPassword = managerPW
	dbDN, err := createDatabase(cc, suffix, st.LDAP.BindDN, managerPW, folder)
	if err != nil {
		code, msg := friendlyOverlayError(err, "the directory")
		fail(w, code, "Couldn't create the directory on the server. "+msg)
		return
	}

	cfg := s.newDirectoryConfig(st, id, strings.TrimSpace(req.Organization), suffix)
	svc, err := dialSvc(cfg)
	if err != nil {
		fail(w, http.StatusBadGateway, "The directory was created, but Dapper couldn't sign in to it: "+err.Error()+". Try again; it picks up where it stopped.")
		return
	}
	defer svc.Close()
	if ok, _ := svc.Exists(suffix); !ok {
		label := strings.TrimPrefix(strings.SplitN(suffix, ",", 2)[0], "dc=")
		if err := svc.Add(ldapclient.Entry{DN: suffix, Attrs: map[string][]string{
			"objectClass": {"dcObject", "organization"}, "dc": {label}, "o": {strings.TrimSpace(req.Organization)},
		}}); err != nil {
			failLDAP(w, err)
			return
		}
	}
	if err := enableOverlays(cc, dbDN, suffix, req.Features); err != nil {
		code, msg := friendlyOverlayError(err, "the overlay")
		fail(w, code, msg)
		return
	}
	if err := cfg.Validate(); err != nil {
		fail(w, http.StatusBadRequest, capitalize(err.Error())+".")
		return
	}
	checks, err := s.prepareDirectory(cfg, true, req.Admin)
	var inc setupIncomplete
	switch {
	case errors.As(err, &inc):
		writeJSONStatus(w, http.StatusBadRequest, map[string]any{"error": inc.Error(), "checks": inc.checks})
		return
	case err != nil:
		failLDAP(w, err)
		return
	}
	if err := s.store.Save(cfg); err != nil {
		fail(w, http.StatusInternalServerError, "The directory is ready but Dapper couldn't save its settings: "+err.Error()+".")
		return
	}
	audit(sess, "directory.create", suffix, "id", id)
	writeJSON(w, map[string]any{
		"ok": true, "id": id, "name": strings.TrimSpace(req.Organization), "suffix": suffix, "checks": checks,
		"host": s.store.Get().LDAP.PublicHost, "managerDN": st.LDAP.BindDN, "managerPassword": managerPW,
	})
}

// ---- removing ----

// directoryCounts counts what a directory holds, as a plain summary for the person about to delete it.
func (s *Server) directoryCounts(id string) (people, groups, total int, err error) {
	sc := s.scope(id)
	cfg := sc.c()
	svc, err := dialSvc(cfg)
	if err != nil {
		return 0, 0, 0, err
	}
	defer svc.Close()
	all, err := svc.SearchComplete(cfg.Suffix(), "(objectClass=*)", []string{"objectClass"})
	if err != nil {
		return 0, 0, 0, err
	}
	for _, e := range all {
		for _, oc := range e.Values("objectClass") {
			switch strings.ToLower(oc) {
			case "person", "inetorgperson":
				people++
			case "groupofnames", "posixgroup", "groupofuniquenames":
				groups++
			}
		}
	}
	return people, groups, len(all), nil
}

func (s *Server) directoryRemovePreview(w http.ResponseWriter, r *http.Request, sess *session.Session) {
	id := r.URL.Query().Get("id")
	list := s.store.Directories()
	if err := checkRemovable(id, sess.Dir, list); err != nil {
		failLDAP(w, err)
		return
	}
	var d config.DirectoryInfo
	for _, x := range list {
		if x.ID == id {
			d = x
		}
	}
	out := map[string]any{"id": d.ID, "name": d.Name, "suffix": d.Suffix}
	if people, groups, total, err := s.directoryCounts(id); err != nil {
		out["countError"] = "Dapper couldn't count what is in it: " + err.Error()
	} else {
		out["people"], out["groups"], out["entries"] = people, groups, total
	}
	var st backupStatus
	if b, err := os.ReadFile(filepath.Join(backupDir(), "status.json")); err == nil {
		_ = json.Unmarshal(b, &st)
	}
	out["lastBackup"] = st.LastSuccess
	writeJSON(w, out)
}

// emptyDirectory deletes every entry in a directory, deepest first, as the directory manager.
func emptyDirectory(c *ldapclient.Client, suffix string) error {
	all, err := c.SearchComplete(suffix, "(objectClass=*)", []string{"1.1"})
	if ldapclient.IsCode(err, ldapclient.CodeNoSuchObject) {
		return nil // already empty
	}
	if err != nil {
		return err
	}
	sort.SliceStable(all, func(i, j int) bool { return migDepth(all[i].DN) > migDepth(all[j].DN) })
	for _, e := range all {
		if err := c.Delete(e.DN); err != nil && !ldapclient.IsCode(err, ldapclient.CodeNoSuchObject) {
			return err
		}
	}
	return nil
}

// directoryRemove deletes everything in a directory and takes it out of Dapper. The database itself stays registered
// (empty) on the server: OpenLDAP 2.6 can crash when a database is deleted while it runs, which would stop every
// directory, so Dapper doesn't do it. Adding the same domain again reuses the empty database.
func (s *Server) directoryRemove(w http.ResponseWriter, r *http.Request, sess *session.Session) {
	var in struct{ ID, Confirm string }
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		fail(w, http.StatusBadRequest, "Invalid request.")
		return
	}
	s.dirMu.Lock()
	defer s.dirMu.Unlock()
	list := s.store.Directories()
	if err := checkRemovable(in.ID, sess.Dir, list); err != nil {
		failLDAP(w, err)
		return
	}
	var d config.DirectoryInfo
	for _, x := range list {
		if x.ID == in.ID {
			d = x
		}
	}
	if !confirmsName(in.Confirm, d) {
		fail(w, http.StatusBadRequest, "Type the directory's name exactly to confirm that you want to delete it and everything in it.")
		return
	}
	cc := sess.ConfigConn(configIdle)
	if cc == nil {
		fail(w, http.StatusForbidden, "Removing a directory changes the server's configuration, so it needs the server settings unlocked. Unlock them on the Server page and try again.")
		return
	}

	// Empty it as its own directory manager. Every step can be repeated: what is already gone is skipped.
	victim, _ := s.store.View(in.ID)
	svc, err := dialSvc(victim)
	if err != nil {
		fail(w, http.StatusBadGateway, "Couldn't reach the directory to empty it: "+err.Error()+".")
		return
	}
	err = emptyDirectory(svc, d.Suffix)
	svc.Close()
	if err != nil {
		failLDAP(w, err)
		return
	}
	if err := s.store.Remove(d.ID); err != nil {
		fail(w, http.StatusInternalServerError, "The directory is empty but Dapper couldn't update its settings: "+err.Error()+".")
		return
	}
	ended := s.sessions.RevokeDirectory(d.ID)
	if st, _, err := s.passkeys(); err == nil {
		if err := st.ForgetDirectory(d.ID); err != nil {
			log.Printf("passkeys: couldn't forget the removed directory's passkeys: %v", err)
		}
	}

	// The old directory manager password must not keep working on the empty database.
	note := ""
	dbs, err := cc.SearchAttrs("cn=config", "(&(objectClass=olcDatabaseConfig)(olcSuffix="+ldap.EscapeFilter(d.Suffix)+"))", []string{"olcSuffix"}, 0)
	if err == nil && len(dbs) > 0 {
		err = cc.Modify(dbs[0].DN, []ldapclient.Change{{Op: "replace", Attr: "olcRootPW", Values: []string{hashArgon2(generatePassword(32))}}})
	}
	if err != nil {
		note = "The directory was deleted, but its old directory manager password could not be changed on the server (" + err.Error() + "). Adding the same domain again replaces it."
		log.Printf("removing directory %s: %s", d.Suffix, note)
	}
	audit(sess, "directory.remove", d.Suffix, "id", d.ID, "sessionsEnded", fmt.Sprint(ended))
	writeJSON(w, map[string]any{"ok": true, "note": note})
}

// ---- who the server administrators are ----

func (s *Server) serverAdminsGet(w http.ResponseWriter, _ *http.Request, _ *session.Session) {
	dir, group := s.store.ServerAdminGroup()
	set := s.store.Get().ServerAdmins
	writeJSON(w, map[string]any{"directory": dir, "groupDN": group, "isDefault": set.Directory == "" || set.GroupDN == "", "directories": s.directoryRows("")})
}

func (s *Server) directoryRows(current string) []map[string]any {
	rows := []map[string]any{}
	for _, d := range s.store.Directories() {
		rows = append(rows, map[string]any{"id": d.ID, "name": d.Name, "suffix": d.Suffix, "current": d.ID == current})
	}
	return rows
}

// serverAdminsPut designates the group whose members are server administrators. The person making the change must
// still be one afterwards, so it can't be used to lock everyone out; everyone else's server access ends until they
// sign in again.
func (s *Server) serverAdminsPut(w http.ResponseWriter, r *http.Request, sess *session.Session) {
	var in struct{ Directory, GroupDN string }
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		fail(w, http.StatusBadRequest, "Invalid request.")
		return
	}
	in.GroupDN = strings.TrimSpace(in.GroupDN)
	view, ok := s.store.View(in.Directory)
	if !ok || in.GroupDN == "" {
		fail(w, http.StatusBadRequest, "Choose a directory and a group in it.")
		return
	}
	if in.Directory != sess.Dir {
		fail(w, http.StatusBadRequest, "You are signed in to a different directory, so you would lose server administrator access yourself. Sign in to that directory and make the change there.")
		return
	}
	s.dirMu.Lock()
	defer s.dirMu.Unlock()
	svc, err := dialSvc(view)
	if err != nil {
		fail(w, http.StatusBadGateway, "Couldn't reach the directory: "+err.Error()+".")
		return
	}
	defer svc.Close()
	exists, err := svc.Exists(in.GroupDN)
	if err != nil {
		failLDAP(w, err)
		return
	}
	if !exists || !config.WithinOrEqual(view.Suffix(), in.GroupDN) {
		fail(w, http.StatusBadRequest, "That group doesn't exist in the directory.")
		return
	}
	member, err := svc.IsMember(in.GroupDN, sess.DN)
	if err != nil {
		failLDAP(w, err)
		return
	}
	if !member && !strings.EqualFold(in.GroupDN, view.Admin.GroupDN) {
		fail(w, http.StatusBadRequest, "You are not a member of that group, so you would lose server administrator access yourself. Add yourself to it first.")
		return
	}
	if err := s.store.SetServerAdmins(in.Directory, in.GroupDN); err != nil {
		fail(w, http.StatusBadRequest, capitalize(err.Error())+".")
		return
	}
	s.sessions.DemoteServerAdmins(sess.ID)
	audit(sess, "server-admins.set", in.GroupDN, "directory", in.Directory)
	writeJSON(w, map[string]bool{"ok": true})
}
