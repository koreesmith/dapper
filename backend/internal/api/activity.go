package api

import (
	"encoding/csv"
	"net/http"
	"strconv"
	"time"

	auditrec "github.com/koreesmith/dapper/backend/internal/audit"
	"github.com/koreesmith/dapper/backend/internal/session"
)

// listAudit serves the Activity page: who did what, newest first, with search and a category filter.
// format=csv downloads every match instead of one page.
func (s *Server) listAudit(w http.ResponseWriter, r *http.Request, sess *session.Session) {
	q := r.URL.Query()
	page, _ := strconv.Atoi(q.Get("page"))
	size, _ := strconv.Atoi(q.Get("pageSize"))
	query := auditrec.Query{Text: q.Get("q"), Category: q.Get("category"), Page: page, PageSize: size, Allow: s.auditScope(sess, q.Get("directory"))}
	if q.Get("format") == "csv" {
		query.Page, query.PageSize = 1, 500
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="dapper-activity.csv"`)
		cw := csv.NewWriter(w)
		_ = cw.Write([]string{"time", "who", "action", "target", "details", "directory"})
		for {
			evs, total := auditLog.Find(query)
			for _, e := range evs {
				d := ""
				for k, v := range e.Detail {
					d += k + "=" + v + "; "
				}
				who := e.Actor
				if who == "-" {
					who = "" // not signed in
				}
				_ = cw.Write([]string{e.Time.Format(time.RFC3339), csvSafe(who), e.Action, csvSafe(e.Target), csvSafe(d), csvSafe(s.auditDirectoryName(e))})
			}
			if query.Page*query.PageSize >= total || len(evs) == 0 {
				break
			}
			query.Page++
		}
		cw.Flush()
		return
	}
	evs, total := auditLog.Find(query)
	out := []auditrec.Event{}
	for _, e := range evs {
		e.Directory = s.auditDirectoryID(e) // events from before there were several directories belong to the first
		out = append(out, e)
	}
	res := map[string]any{"events": out, "total": total, "page": query.Page, "pageSize": query.PageSize}
	if sess.IsServer() {
		// A server administrator can look at one directory, the whole server's own events, or everything.
		var ds []map[string]string
		for _, d := range s.store.Directories() {
			ds = append(ds, map[string]string{"id": d.ID, "name": d.Name})
		}
		res["directories"] = ds
	}
	writeJSON(w, res)
}

// auditDirectoryID is the directory an event belongs to: its own, or the first for one recorded before 3.0.
func (s *Server) auditDirectoryID(e auditrec.Event) string {
	if e.Directory == "" {
		if ds := s.store.Directories(); len(ds) > 0 {
			return ds[0].ID
		}
		return s.store.Get().Dir
	}
	return e.Directory
}

// auditDirectoryName is what the Activity page and its download call an event's directory.
func (s *Server) auditDirectoryName(e auditrec.Event) string {
	id := s.auditDirectoryID(e)
	if id == auditrec.ServerWide {
		return "(server)"
	}
	for _, d := range s.store.Directories() {
		if d.ID == id {
			return d.Name
		}
	}
	return id // a directory that has since been removed
}

// auditScope says which events the person asking may see: an administrator sees their own directory's, and a
// server administrator can also see the server's own and any other directory's (filter: "" all, "*" the server's
// own, or a directory id).
func (s *Server) auditScope(sess *session.Session, filter string) func(auditrec.Event) bool {
	if sess.IsServer() {
		switch filter {
		case "":
			return nil
		case auditrec.ServerWide:
			return func(e auditrec.Event) bool { return e.Directory == auditrec.ServerWide }
		}
		return func(e auditrec.Event) bool { return s.auditDirectoryID(e) == filter }
	}
	own := sess.Dir
	return func(e auditrec.Event) bool { return s.auditDirectoryID(e) == own }
}

// csvSafe stops a spreadsheet treating a cell as a formula (CSV injection): values that start with
// = + - @ get a leading apostrophe.
func csvSafe(v string) string {
	if v != "" && (v[0] == '=' || v[0] == '+' || v[0] == '-' || v[0] == '@') {
		return "'" + v
	}
	return v
}
