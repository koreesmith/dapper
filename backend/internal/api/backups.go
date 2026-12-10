package api

import (
	"archive/tar"
	"compress/gzip"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/koreesmith/dapper/backend/internal/session"
)

// Backups of a Dapper-run directory server. The server image makes them (on a schedule, and when asked) into a
// volume shared with Dapper; Dapper lists them, asks for one by creating a request file, and offers downloads.

// Whole-server backups are dapper-ldap-<kind>-<time>.tar.gz; a single directory's are dapper-ldap-dir-<time>-<slug>.tar.gz.
var dirBackupRE = regexp.MustCompile(`^dapper-ldap-(scheduled|manual|pre-restore)-(\d{8}-\d{6})\.tar\.gz$`)
var oneDirBackupRE = regexp.MustCompile(`^dapper-ldap-dir-(\d{8}-\d{6})-([a-z0-9-]+)\.tar\.gz$`)

// validBackupName says whether name is one of the backup files the server makes.
func validBackupName(name string) bool {
	return dirBackupRE.MatchString(name) || oneDirBackupRE.MatchString(name)
}

func backupDir() string { return envOr("DAPPER_BACKUP_DIR", "/backups") }

// dapperRuns reports whether the directory server is one Dapper set up and runs. Setup records the server's
// public name, but a server set up by an earlier build has no name saved; the directory server image also leaves
// a status file in the shared backups folder, which only a Dapper-run server does.
func (s *Server) dapperRuns() bool {
	cfg := s.c()
	if cfg.LDAP.PublicHost != "" {
		return true
	}
	// A Dapper-run server may be attached beside the one Dapper manages (while migrating), so the status file
	// only counts when Dapper's own connection is to that server.
	if !strings.EqualFold(strings.TrimRight(cfg.LDAP.URL, "/"), strings.TrimRight(bundledURL(), "/")) {
		return false
	}
	_, err := os.Stat(filepath.Join(backupDir(), "status.json"))
	return err == nil
}

type backupInfo struct {
	Name string `json:"name"`
	Kind string `json:"kind"`
	Time string `json:"time"` // UTC, RFC 3339
	Size int64  `json:"size"`
	// Scope is "server" (every directory and the configuration) or "directory" (one directory's data).
	Scope string `json:"scope"`
	// Directories are what the backup holds, by base name, with the name Dapper knows each by (empty when it doesn't).
	Directories []backupDirectory `json:"directories"`
}

type backupDirectory struct {
	Suffix  string `json:"suffix"`
	Name    string `json:"name,omitempty"`
	Entries int    `json:"entries"`
}

// backupStatus is what the server image's backup loop writes to status.json.
type backupStatus struct {
	LastAttempt   int64  `json:"lastAttempt"`
	LastSuccess   string `json:"lastSuccess"`
	LastError     string `json:"lastError"`
	IntervalHours int    `json:"intervalHours"`
	Keep          int    `json:"keep"`
	DataBytes     int64  `json:"dataBytes"`
	DiskFreeBytes int64  `json:"diskFreeBytes"`
	Image         string `json:"image"`
}

func (s *Server) backupsGet(w http.ResponseWriter, _ *http.Request, _ *session.Session) {
	dir := backupDir()
	if !s.dapperRuns() {
		writeJSON(w, map[string]any{"enabled": false})
		return
	}
	es, err := os.ReadDir(dir)
	if err != nil {
		writeJSON(w, map[string]any{"enabled": false, "message": "Dapper can't see the server's backup folder. Check that the backups volume is shared with Dapper (see docker-compose.server.yml)."})
		return
	}
	list := []backupInfo{}
	for _, e := range es {
		kind, stamp := "", ""
		if m := dirBackupRE.FindStringSubmatch(e.Name()); m != nil {
			kind, stamp = m[1], m[2]
		} else if m := oneDirBackupRE.FindStringSubmatch(e.Name()); m != nil {
			kind, stamp = "directory", m[1]
		} else {
			continue
		}
		t, err := time.Parse("20060102-150405", stamp)
		fi, ferr := e.Info()
		if err != nil || ferr != nil {
			continue
		}
		mf := s.backupContents(filepath.Join(dir, e.Name()), fi)
		b := backupInfo{Name: e.Name(), Kind: kind, Time: t.UTC().Format(time.RFC3339), Size: fi.Size(), Scope: mf.scope, Directories: []backupDirectory{}}
		if kind == "directory" {
			b.Scope = "directory"
		}
		for _, d := range mf.databases {
			b.Directories = append(b.Directories, backupDirectory{Suffix: d.suffix, Entries: d.entries, Name: s.nameOfSuffix(d.suffix)})
		}
		list = append(list, b)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Time > list[j].Time })

	var st backupStatus
	if b, err := os.ReadFile(filepath.Join(dir, "status.json")); err == nil {
		_ = json.Unmarshal(b, &st)
	}
	_, reqErr := os.Stat(filepath.Join(dir, "request"))

	// A plain-words problem, if there is one: no backup, an old one, or a failing one.
	problem := ""
	var newest time.Time
	for _, b := range list {
		if b.Kind != "pre-restore" {
			newest, _ = time.Parse(time.RFC3339, b.Time)
			break
		}
	}
	switch {
	case st.LastError != "":
		problem = "The last backup failed: " + st.LastError
	case newest.IsZero():
		problem = "There is no backup yet."
	case st.IntervalHours > 0 && time.Since(newest) > time.Duration(2*st.IntervalHours)*time.Hour:
		problem = "The newest backup is more than twice as old as the schedule says it should be."
	case st.IntervalHours == 0 && time.Since(newest) > 7*24*time.Hour:
		problem = "Scheduled backups are off and the newest backup is over a week old."
	}
	writeJSON(w, map[string]any{
		"enabled": true, "backups": list, "status": st, "problem": problem, "requested": reqErr == nil, "directories": s.directoryRows(""),
	})
}

// backupsCreate asks the server to make a backup now.
func (s *Server) backupsCreate(w http.ResponseWriter, r *http.Request, sess *session.Session) {
	if !s.dapperRuns() {
		fail(w, http.StatusConflict, "This directory server isn't run by Dapper.")
		return
	}
	// Nothing asked for is the whole server; a directory's id asks for just that directory.
	var in struct{ Directory string }
	_ = json.NewDecoder(r.Body).Decode(&in)
	suffix := ""
	if in.Directory != "" {
		for _, d := range s.store.Directories() {
			if d.ID == in.Directory {
				suffix = d.Suffix
			}
		}
		if suffix == "" {
			fail(w, http.StatusBadRequest, "There is no such directory.")
			return
		}
	}
	f, err := os.OpenFile(filepath.Join(backupDir(), "request"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o660)
	if os.IsExist(err) {
		writeJSONStatus(w, http.StatusAccepted, map[string]bool{"requested": true})
		return
	}
	if err != nil {
		fail(w, http.StatusBadGateway, "Dapper couldn't ask the server for a backup (is the backups volume shared with Dapper and writable?): "+err.Error()+".")
		return
	}
	_, werr := f.WriteString(suffix)
	f.Close()
	if werr != nil {
		_ = os.Remove(f.Name())
		fail(w, http.StatusBadGateway, "Dapper couldn't ask the server for a backup: "+werr.Error()+".")
		return
	}
	audit(sess, "backup.request", "now", "directory", in.Directory)
	writeJSONStatus(w, http.StatusAccepted, map[string]bool{"requested": true})
}

// backupsDownload sends a backup file. A backup holds every password hash, so it needs the server settings to
// be unlocked (the separate configuration login) as well as an administrator.
func (s *Server) backupsDownload(w http.ResponseWriter, r *http.Request, sess *session.Session) {
	if sess.ConfigConn(configIdle) == nil {
		fail(w, http.StatusForbidden, "Backups contain every password hash, so downloading one needs the server settings unlocked. Unlock them below and try again.")
		return
	}
	name := r.URL.Query().Get("name")
	if !validBackupName(name) {
		fail(w, http.StatusBadRequest, "Unknown backup.")
		return
	}
	f, err := os.Open(filepath.Join(backupDir(), name))
	if err != nil {
		fail(w, http.StatusNotFound, "That backup isn't there any more.")
		return
	}
	defer f.Close()
	audit(sess, "backup.download", name)
	w.Header().Set("Content-Type", "application/gzip")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	w.Header().Set("Cache-Control", "no-store")
	fi, _ := f.Stat()
	http.ServeContent(w, r, name, fi.ModTime(), f)
}

// nameOfSuffix is the name Dapper knows a directory by, "" when it manages no directory with that base name.
func (s *Server) nameOfSuffix(suffix string) string {
	for _, d := range s.store.Directories() {
		if strings.EqualFold(strings.ReplaceAll(d.Suffix, " ", ""), strings.ReplaceAll(suffix, " ", "")) {
			return d.Name
		}
	}
	return ""
}

type manifestDB struct {
	suffix  string
	entries int
}

type backupManifest struct {
	scope     string
	databases []manifestDB
}

var (
	manifestMu    sync.Mutex
	manifestCache = map[string]backupManifest{} // by file name, size and time, since an archive never changes
)

// backupContents reads what an archive holds from its manifest. The server image writes the manifest first, so this
// reads only the start of an archive; older archives (2.x) have it anywhere, so they are searched, once.
func (s *Server) backupContents(path string, fi os.FileInfo) backupManifest {
	key := path + "|" + strconv.FormatInt(fi.Size(), 10) + "|" + fi.ModTime().String()
	manifestMu.Lock()
	if m, ok := manifestCache[key]; ok {
		manifestMu.Unlock()
		return m
	}
	manifestMu.Unlock()
	m := readManifest(path)
	manifestMu.Lock()
	manifestCache[key] = m
	manifestMu.Unlock()
	return m
}

func readManifest(path string) backupManifest {
	m := backupManifest{scope: "server"}
	f, err := os.Open(path)
	if err != nil {
		return m
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		return m
	}
	tr := tar.NewReader(zr)
	for {
		h, err := tr.Next()
		if err != nil {
			return m
		}
		if strings.TrimPrefix(h.Name, "./") != "manifest" || h.Size > 1<<20 {
			continue
		}
		b, _ := io.ReadAll(tr)
		return parseManifest(string(b))
	}
}

func parseManifest(text string) backupManifest {
	m := backupManifest{scope: "server"}
	entries := map[string]int{}
	order := []string{}
	names := map[string]string{}
	for _, line := range strings.Split(text, "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok {
			continue
		}
		switch {
		case k == "scope":
			m.scope = v
		case strings.HasPrefix(k, "database"):
			n := strings.TrimPrefix(k, "database")
			names[n] = v
			order = append(order, n)
		case strings.HasPrefix(k, "entries"):
			entries[strings.TrimPrefix(k, "entries")], _ = strconv.Atoi(v)
		}
	}
	for _, n := range order {
		m.databases = append(m.databases, manifestDB{suffix: names[n], entries: entries[n]})
	}
	return m
}

// backupsLDIF streams one directory's data out of a backup as an LDIF file: the export of that directory, with
// password hashes, as it was when the backup was made. Like downloading the whole backup it needs the server settings
// unlocked, and it is recorded on the Activity page. The archive is read as a stream, so a large directory is never
// held in memory.
func (s *Server) backupsLDIF(w http.ResponseWriter, r *http.Request, sess *session.Session) {
	if sess.ConfigConn(configIdle) == nil {
		fail(w, http.StatusForbidden, "An export contains every password hash, so it needs the server settings unlocked. Unlock them on the Server page and try again.")
		return
	}
	name, suffix := r.URL.Query().Get("name"), strings.TrimSpace(r.URL.Query().Get("suffix"))
	if !validBackupName(name) || suffix == "" {
		fail(w, http.StatusBadRequest, "Unknown backup.")
		return
	}
	path := filepath.Join(backupDir(), name)
	file := ""
	for i, d := range readManifest(path).databases {
		if strings.EqualFold(strings.ReplaceAll(d.suffix, " ", ""), strings.ReplaceAll(suffix, " ", "")) {
			file, suffix = "data-"+strconv.Itoa(i+1)+".ldif", d.suffix
			break
		}
	}
	if file == "" {
		fail(w, http.StatusNotFound, "That backup doesn't hold that directory.")
		return
	}
	f, err := os.Open(path)
	if err != nil {
		fail(w, http.StatusNotFound, "That backup isn't there any more.")
		return
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		fail(w, http.StatusBadGateway, "That backup can't be read.")
		return
	}
	tr := tar.NewReader(zr)
	for {
		h, err := tr.Next()
		if err != nil {
			fail(w, http.StatusNotFound, "That backup doesn't hold that directory's data.")
			return
		}
		if strings.TrimPrefix(h.Name, "./") != file {
			continue
		}
		slug := strings.Trim(regexp.MustCompile(`[^a-z0-9]+`).ReplaceAllString(strings.ToLower(suffix), "-"), "-")
		out := "dapper-export-" + slug + ".ldif"
		audit(sess, "directory.export", suffix, "from", name)
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="`+out+`"`)
		w.Header().Set("Cache-Control", "no-store")
		_, _ = io.Copy(w, tr)
		return
	}
}
