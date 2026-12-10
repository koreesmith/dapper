package api

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/koreesmith/dapper/backend/internal/config"
	"github.com/koreesmith/dapper/backend/internal/ldapclient"
	"github.com/koreesmith/dapper/backend/internal/lifecycle"
	"github.com/koreesmith/dapper/backend/internal/mail"
	"github.com/koreesmith/dapper/backend/internal/reminders"
	"github.com/koreesmith/dapper/backend/internal/session"
)

// End dates. An account can have a last day, kept in the person's own entry as shadowExpire (the attribute Linux
// machines already read for this, in days since 1970), and a group membership can have one, kept on the group as
// dapperMemberEnd values such as "2027-01-31 ann". A check every few hours (and a Check now button) suspends accounts
// whose day has passed, the way the directory is set to suspend, and removes memberships whose day has passed. It never
// deletes anything. Days are counted in UTC. See package lifecycle.

const (
	endsActor     = "Scheduled end date check"
	endsAttr      = "shadowExpire"
	memberEndAttr = "dapperMemberEnd"
	endsClass     = "dapperTimedGroup"
)

const noMemberEnds = "This server doesn't know about member end dates yet. An administrator can add the support on the Server page (Schemas), or by updating the directory server."

// ---- account end dates ----

// endOf reads an account's end date from its entry.
func endOf(e *ldapclient.Entry) (time.Time, bool) {
	return lifecycle.FromShadow(first(e.Values(endsAttr)))
}

// setEnd gives an account an end date, or takes it away (end nil).
func (s *Server) setEnd(c *ldapclient.Client, dn string, end *time.Time) error {
	if end == nil {
		err := c.Modify(dn, []ldapclient.Change{{Op: "delete", Attr: endsAttr}})
		if ldapclient.IsCode(err, ldapclient.CodeNoSuchAttribute) || ldapclient.IsCode(err, ldapclient.CodeUndefinedAttribute) {
			return nil
		}
		return err
	}
	e, err := c.GetAttrs(dn, []string{"objectClass"})
	if err != nil {
		return err
	}
	var changes []ldapclient.Change
	has := false
	for _, oc := range e.Values("objectClass") {
		if strings.EqualFold(oc, "shadowAccount") {
			has = true
		}
	}
	if !has {
		changes = append(changes, ldapclient.Change{Op: "add", Attr: "objectClass", Values: []string{"shadowAccount"}})
	}
	changes = append(changes, ldapclient.Change{Op: "replace", Attr: endsAttr, Values: []string{lifecycle.ToShadow(*end)}})
	if err := c.Modify(dn, changes); err != nil {
		if ldapclient.IsCode(err, ldapclient.CodeUndefinedAttribute) || ldapclient.IsCode(err, ldapclient.CodeObjectClassViolation) {
			return validationError("This directory can't keep an end date on an account (it doesn't know the shadowAccount class).")
		}
		return err
	}
	return nil
}

// parseEnd reads an end date from a request: "" is none.
func parseEnd(text string) (*time.Time, error) {
	if strings.TrimSpace(text) == "" {
		return nil, nil
	}
	t, err := lifecycle.Date(text)
	if err != nil {
		return nil, validationError(err.Error())
	}
	if err := lifecycle.Check(t, time.Now()); err != nil {
		return nil, validationError(err.Error())
	}
	return &t, nil
}

func dateText(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.Format(lifecycle.Layout)
}

func (s *Server) putUserEnd(w http.ResponseWriter, r *http.Request, sess *session.Session) {
	dn, err := s.userDN(r.URL.Query().Get("dn"))
	if err != nil {
		failLDAP(w, err)
		return
	}
	var in struct {
		EndDate string `json:"endDate"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		fail(w, http.StatusBadRequest, "Invalid request.")
		return
	}
	end, err := parseEnd(in.EndDate)
	if err != nil {
		failLDAP(w, err)
		return
	}
	if end != nil && strings.EqualFold(dn, sess.DN) {
		fail(w, http.StatusBadRequest, "You can't give your own account an end date.")
		return
	}
	if !s.withSvc(w, func(c *ldapclient.Client) error { return s.setEnd(c, dn, end) }) {
		return
	}
	audit(sess, "user.end", dn, "date", dateText(end))
	writeJSON(w, map[string]string{"endDate": dateText(end)})
}

// ---- membership end dates ----

// memberEnds reads the end dates kept on groups: group DN (lower case) -> uid (lower case) -> day. A server that
// doesn't know the attribute has none.
func (s *Server) memberEnds(c *ldapclient.Client) map[string]map[string]time.Time {
	out := map[string]map[string]time.Time{}
	if !s.groupsEnabled() {
		return out
	}
	es, err := c.SearchAttrs(s.c().Groups.BaseDN, "("+memberEndAttr+"=*)", []string{memberEndAttr}, 0)
	if err != nil {
		return out
	}
	for _, e := range es {
		for _, v := range e.Values(memberEndAttr) {
			if end, uid, ok := lifecycle.ParseMember(v); ok {
				k := strings.ToLower(e.DN)
				if out[k] == nil {
					out[k] = map[string]time.Time{}
				}
				out[k][strings.ToLower(uid)] = end
			}
		}
	}
	return out
}

// setMemberEnd gives one member of a group an end date, or takes it away (end nil).
func (s *Server) setMemberEnd(c *ldapclient.Client, groupDN, personDN string, end *time.Time) error {
	uid, err := personUID(c, personDN)
	if err != nil {
		return err
	}
	cur, err := c.GetAttrs(groupDN, []string{memberEndAttr, "objectClass"})
	if err != nil {
		return err
	}
	var old []string
	for _, v := range cur.Values(memberEndAttr) {
		if _, u, ok := lifecycle.ParseMember(v); ok && strings.EqualFold(u, uid) {
			old = append(old, v)
		}
	}
	var changes []ldapclient.Change
	if len(old) > 0 {
		changes = append(changes, ldapclient.Change{Op: "delete", Attr: memberEndAttr, Values: old})
	}
	if end != nil {
		has := false
		for _, oc := range cur.Values("objectClass") {
			if strings.EqualFold(oc, endsClass) {
				has = true
			}
		}
		if !has {
			changes = append([]ldapclient.Change{{Op: "add", Attr: "objectClass", Values: []string{endsClass}}}, changes...)
		}
		changes = append(changes, ldapclient.Change{Op: "add", Attr: memberEndAttr, Values: []string{lifecycle.MemberValue(*end, uid)}})
	}
	if len(changes) == 0 {
		return nil
	}
	err = c.Modify(groupDN, changes)
	if ldapclient.IsCode(err, ldapclient.CodeUndefinedAttribute) || ldapclient.IsCode(err, ldapclient.CodeObjectClassViolation) {
		return validationError(noMemberEnds)
	}
	return err
}

func (s *Server) putMemberEnd(w http.ResponseWriter, r *http.Request, sess *session.Session) {
	gdn, err := s.groupDN(r.URL.Query().Get("dn"))
	if err != nil {
		failLDAP(w, err)
		return
	}
	member, err := s.userDN(r.URL.Query().Get("member"))
	if err != nil {
		failLDAP(w, err)
		return
	}
	var in struct {
		EndDate string `json:"endDate"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		fail(w, http.StatusBadRequest, "Invalid request.")
		return
	}
	end, err := parseEnd(in.EndDate)
	if err != nil {
		failLDAP(w, err)
		return
	}
	if !s.withSvc(w, func(c *ldapclient.Client) error { return s.setMemberEnd(c, gdn, member, end) }) {
		return
	}
	audit(sess, "group.member.end", gdn, "member", member, "date", dateText(end))
	writeJSON(w, map[string]string{"endDate": dateText(end)})
}

// ---- the check ----

type endRun struct {
	mu                           sync.Mutex
	at                           time.Time
	suspended, removed, reminded int
	skipped                      []string
	err                          string
	busy                         bool
}

type endRuns struct {
	mu    sync.Mutex
	byDir map[string]*endRun
	state *reminders.State
}

func (er *endRuns) run(dir string) *endRun {
	er.mu.Lock()
	defer er.mu.Unlock()
	if er.byDir == nil {
		er.byDir = map[string]*endRun{}
	}
	if er.byDir[dir] == nil {
		er.byDir[dir] = &endRun{}
	}
	return er.byDir[dir]
}

func (er *endRuns) store(dataDir string) *reminders.State {
	er.mu.Lock()
	defer er.mu.Unlock()
	if er.state == nil {
		er.state = reminders.OpenAs(dataDir, "end-reminders.json")
	}
	return er.state
}

// lifecycleLoop checks every directory every six hours.
func (s *Server) lifecycleLoop() {
	time.Sleep(2 * time.Minute)
	for {
		for _, d := range s.store.Directories() {
			if _, err := s.scope(d.ID).checkEnds(time.Now()); err != nil {
				log.Printf("end dates (%s): %v", d.Name, err)
			}
		}
		time.Sleep(6 * time.Hour)
	}
}

// endItem is one thing that ends: an account or a membership.
type endItem struct {
	Kind     string `json:"kind"` // account or membership
	Name     string `json:"name"`
	DN       string `json:"dn"`
	Group    string `json:"group,omitempty"`
	GroupDN  string `json:"groupDn,omitempty"`
	Date     string `json:"date"`
	DaysLeft int    `json:"daysLeft"`
	uid      string
	mail     string
	given    string
}

func (it endItem) describe() string {
	d := it.Date
	if t, err := lifecycle.Date(it.Date); err == nil {
		d = t.Format("2 January 2006")
	}
	if it.Kind == "membership" {
		return fmt.Sprintf("- %s leaves the group %s on %s", it.Name, it.Group, d)
	}
	return fmt.Sprintf("- %s's account ends on %s", it.Name, d)
}

// scanEnds lists every account and membership that has an end date.
func (s *Server) scanEnds(c *ldapclient.Client, now time.Time) (accounts, members []endItem, err error) {
	cfg := s.c()
	es, err := c.SearchAttrs(cfg.Users.BaseDN, "("+endsAttr+"=*)", []string{"uid", "cn", "displayName", "givenName", "mail", endsAttr, "pwdAccountLockedTime"}, 0)
	if err != nil && !ldapclient.IsCode(err, ldapclient.CodeNoSuchObject) {
		return nil, nil, err
	}
	for _, e := range es {
		end, ok := endOf(&e)
		if !ok || len(e.Values("pwdAccountLockedTime")) > 0 {
			continue
		}
		name := first(e.Values("displayName"))
		if name == "" {
			name = first(e.Values("cn"))
		}
		accounts = append(accounts, endItem{Kind: "account", Name: name, DN: e.DN, Date: end.Format(lifecycle.Layout),
			DaysLeft: lifecycle.DaysLeft(end, now), uid: first(e.Values("uid")), mail: strings.TrimSpace(first(e.Values("mail"))), given: first(e.Values("givenName"))})
	}
	if s.groupsEnabled() {
		ges, gerr := c.SearchAttrs(cfg.Groups.BaseDN, "("+memberEndAttr+"=*)", []string{"cn", memberEndAttr}, 0)
		if gerr == nil {
			for _, g := range ges {
				for _, v := range g.Values(memberEndAttr) {
					end, uid, ok := lifecycle.ParseMember(v)
					if !ok {
						continue
					}
					members = append(members, endItem{Kind: "membership", Name: uid, Group: first(g.Values("cn")), GroupDN: g.DN,
						Date: end.Format(lifecycle.Layout), DaysLeft: lifecycle.DaysLeft(end, now), uid: uid})
				}
			}
		}
	}
	return accounts, members, nil
}

// nameMembers puts people's full names on the membership items (they are found by uid, which is all the group holds).
func (s *Server) nameMembers(c *ldapclient.Client, items []endItem) {
	for i := range items {
		if items[i].Kind == "membership" {
			if dn, name, ok := s.personByUID(c, items[i].uid); ok {
				items[i].Name, items[i].DN = name, dn
			}
		}
	}
}

// personByUID finds an account by uid, among those who can sign in and those who are suspended.
func (s *Server) personByUID(c *ldapclient.Client, uid string) (dn, name string, ok bool) {
	for _, base := range []string{s.c().Users.BaseDN, s.c().Users.SuspendedBaseDN} {
		if base == "" {
			continue
		}
		es, err := c.SearchAttrs(base, "(uid="+ldapEscape(uid)+")", []string{"cn", "displayName"}, 2)
		if err == nil && len(es) == 1 {
			n := first(es[0].Values("displayName"))
			if n == "" {
				n = first(es[0].Values("cn"))
			}
			return es[0].DN, n, true
		}
	}
	return "", "", false
}

type endResult struct {
	Suspended, Removed, Reminded int
	Skipped                      []string
}

// checkEnds does what is due now: suspends accounts and removes memberships whose last day has passed, and sends the
// reminders that are due. It reports what it did.
func (s *Server) checkEnds(now time.Time) (endResult, error) {
	run := s.ends.run(s.c().Dir)
	run.mu.Lock()
	if run.busy {
		run.mu.Unlock()
		return endResult{}, fmt.Errorf("a check is already running")
	}
	run.busy = true
	run.mu.Unlock()

	res, err := s.doEnds(now)

	run.mu.Lock()
	run.busy, run.at = false, now
	run.suspended, run.removed, run.reminded, run.skipped, run.err = res.Suspended, res.Removed, res.Reminded, res.Skipped, ""
	if err != nil {
		run.err = err.Error()
	}
	run.mu.Unlock()
	return res, err
}

func (s *Server) doEnds(now time.Time) (res endResult, err error) {
	dir := s.c().Dir
	c, err := s.svc()
	if err != nil {
		return res, fmt.Errorf("couldn't reach the directory")
	}
	defer c.Close()
	accounts, members, err := s.scanEnds(c, now)
	if err != nil {
		return res, err
	}
	system := &session.Session{DN: endsActor, Dir: dir}

	var upcoming []endItem
	for _, a := range accounts {
		t, _ := lifecycle.Date(a.Date)
		switch {
		case lifecycle.Ended(t, now):
			if s.isSuspendedDN(a.DN) {
				continue
			}
			if n, err := s.otherAdmins(c, a.DN); err == nil && n == 0 && s.isAdminDN(c, a.DN) {
				res.Skipped = append(res.Skipped, a.Name+": not suspended, because nobody else could administer the directory")
				continue
			}
			if _, err := s.suspendPerson(c, system, a.DN, true); err != nil {
				res.Skipped = append(res.Skipped, a.Name+": "+importMessage(err))
				continue
			}
			res.Suspended++
		case lifecycle.Due(t, now):
			upcoming = append(upcoming, a)
		}
	}
	endedMembers := 0
	for _, m := range members {
		t, _ := lifecycle.Date(m.Date)
		switch {
		case lifecycle.Ended(t, now):
			if msg := s.endMembership(c, m); msg != "" {
				res.Skipped = append(res.Skipped, msg)
				continue
			}
			res.Removed++
			endedMembers++
		case lifecycle.Due(t, now):
			upcoming = append(upcoming, m)
		}
	}
	s.nameMembers(c, upcoming)
	res.Reminded = s.sendEndReminders(c, upcoming, now)
	if res.Suspended+res.Removed+res.Reminded > 0 || len(res.Skipped) > 0 {
		auditIn(dir, nil, "lifecycle.check", "end dates", "suspended", fmt.Sprint(res.Suspended), "removed", fmt.Sprint(res.Removed),
			"reminded", fmt.Sprint(res.Reminded), "skipped", fmt.Sprint(len(res.Skipped)))
	}
	s.ends.store(s.c().DataDir).Forget(now)
	return res, nil
}

// otherAdmins counts the people in the administrators group, apart from one person, who aren't suspended.
func (s *Server) otherAdmins(c *ldapclient.Client, except string) (int, error) {
	g, err := c.GetGroup(s.c().Admin.GroupDN)
	if err != nil {
		return 0, err
	}
	n := len(g.MemberUIDs)
	for _, m := range s.realMembers(g.Members) {
		if !eqFold(m, except) && !s.isSuspendedDN(m) {
			n++
		}
	}
	return n, nil
}

// isAdminDN says whether a person is in the administrators group.
func (s *Server) isAdminDN(c *ldapclient.Client, dn string) bool {
	g, err := c.GetGroup(s.c().Admin.GroupDN)
	if err != nil {
		return true // when unsure, be careful
	}
	for _, m := range s.realMembers(g.Members) {
		if eqFold(m, dn) {
			return true
		}
	}
	return false
}

// endMembership removes one membership whose last day has passed. It returns why not, or "".
func (s *Server) endMembership(c *ldapclient.Client, m endItem) string {
	dn, name, found := s.personByUID(c, m.uid)
	if found {
		if eqFold(m.GroupDN, s.c().Admin.GroupDN) {
			// never take the last administrator out of the administrators group
			if n, err := s.otherAdmins(c, dn); err != nil {
				return name + ": " + importMessage(err)
			} else if n == 0 {
				return name + ": not removed from " + m.Group + ", because nobody else could administer the directory"
			}
		}
		if err := s.removeMember(c, m.GroupDN, dn); err != nil {
			return name + ": " + importMessage(err)
		}
		if eqFold(m.GroupDN, s.c().Admin.GroupDN) {
			s.sessions.RevokeFor(dn, "")
		}
		auditIn(s.c().Dir, &session.Session{DN: endsActor, Dir: s.c().Dir}, "group.member.remove", m.GroupDN, "member", dn, "why", "end date "+m.Date)
	}
	// the date goes either way: a person who no longer exists has nothing left to end
	if err := s.setMemberEnd2(c, m.GroupDN, m.uid); err != nil {
		return m.Name + ": " + importMessage(err)
	}
	return ""
}

// setMemberEnd2 removes the stored end date for a uid from a group.
func (s *Server) setMemberEnd2(c *ldapclient.Client, groupDN, uid string) error {
	cur, err := c.GetAttrs(groupDN, []string{memberEndAttr})
	if err != nil {
		return err
	}
	var old []string
	for _, v := range cur.Values(memberEndAttr) {
		if _, u, ok := lifecycle.ParseMember(v); ok && strings.EqualFold(u, uid) {
			old = append(old, v)
		}
	}
	if len(old) == 0 {
		return nil
	}
	return c.Modify(groupDN, []ldapclient.Change{{Op: "delete", Attr: memberEndAttr, Values: old}})
}

// sendEndReminders emails what is coming up: each person whose account is ending, once, and the administrators a list
// of what they have not been told yet. It returns how many messages it sent.
func (s *Server) sendEndReminders(c *ldapclient.Client, upcoming []endItem, now time.Time) int {
	cfg := s.c()
	lc := s.store.LifecycleOf(cfg.Dir)
	if len(upcoming) == 0 || !cfg.Mail.Enabled || cfg.Mail.PublicURL == "" || (!lc.RemindPerson && !lc.RemindAdmins) {
		return 0
	}
	st := s.ends.store(cfg.DataDir)
	sent := 0
	var forAdmins []endItem
	for _, it := range upcoming {
		t, _ := lifecycle.Date(it.Date)
		if lc.RemindPerson && it.Kind == "account" && it.mail != "" && st.Sent("person:"+it.DN, t) == 0 {
			if s.sendEnding(it, t, now) {
				_ = st.Mark("person:"+it.DN, t, 1)
				sent++
			}
		}
		key := adminKey(it)
		if lc.RemindAdmins && st.Sent(key, t) == 0 {
			forAdmins = append(forAdmins, it)
		}
	}
	if len(forAdmins) > 0 {
		sort.SliceStable(forAdmins, func(i, j int) bool { return forAdmins[i].Date < forAdmins[j].Date })
		if n := s.sendEndDigest(c, forAdmins); n > 0 {
			for _, it := range forAdmins {
				t, _ := lifecycle.Date(it.Date)
				_ = st.Mark(adminKey(it), t, 1)
			}
			sent += n
		}
	}
	return sent
}

// adminKey identifies one thing for the record of which administrator digests have mentioned it.
func adminKey(it endItem) string {
	return "admin:" + it.Kind + ":" + strings.ToLower(it.GroupDN) + ":" + strings.ToLower(it.uid) + ":" + strings.ToLower(it.DN)
}

func (s *Server) sendEnding(it endItem, end, now time.Time) bool {
	cfg := s.c()
	days := lifecycle.DaysLeft(end, now)
	when := "in " + fmt.Sprint(days) + " days"
	switch days {
	case 0:
		when = "today"
	case 1:
		when = "tomorrow"
	}
	m := s.dirMail()
	vals := emailVars(siteName(m), hostOf(cfg.Mail.PublicURL), cfg.Mail.PublicURL, it.given, it.uid)
	vals["when"], vals["days"], vals["date"] = when, fmt.Sprint(days), end.Format("2 January 2006")
	subject, body := s.renderEmail("ending", vals)
	if err := s.send(m, mail.Message{To: it.mail, Subject: subject, Body: body}); err != nil {
		log.Printf("end date reminder to %s failed: %v", it.mail, err)
		return false
	}
	return true
}

// sendEndDigest tells each administrator what is ending soon. It returns how many messages went out.
func (s *Server) sendEndDigest(c *ldapclient.Client, items []endItem) int {
	cfg := s.c()
	g, err := c.GetGroup(cfg.Admin.GroupDN)
	if err != nil {
		return 0
	}
	var lines []string
	for _, it := range items {
		lines = append(lines, it.describe())
	}
	sent := 0
	m := s.dirMail()
	for _, adm := range s.adminMembers(c, g) {
		if adm.mail == "" {
			continue
		}
		vals := emailVars(siteName(m), hostOf(cfg.Mail.PublicURL), cfg.Mail.PublicURL, adm.given, adm.uid)
		vals["list"], vals["days"] = strings.Join(lines, "\n"), fmt.Sprint(lifecycle.ReminderDays)
		subject, body := s.renderEmail("ending-admin", vals)
		if err := s.send(m, mail.Message{To: adm.mail, Subject: subject, Body: body}); err != nil {
			log.Printf("end date digest to %s failed: %v", adm.mail, err)
			continue
		}
		sent++
	}
	return sent
}

type adminPerson struct{ uid, mail, given string }

// adminMembers are the people in the administrators group who have an email address.
func (s *Server) adminMembers(c *ldapclient.Client, g *ldapclient.GroupEntry) []adminPerson {
	var out []adminPerson
	for _, dn := range s.realMembers(g.Members) {
		if e, err := c.GetAttrs(dn, []string{"uid", "mail", "givenName"}); err == nil {
			out = append(out, adminPerson{uid: first(e.Values("uid")), mail: strings.TrimSpace(first(e.Values("mail"))), given: first(e.Values("givenName"))})
		}
	}
	return out
}

// ---- the page ----

func (s *Server) lifecycleGet(w http.ResponseWriter, _ *http.Request, _ *session.Session) {
	cfg := s.c()
	lc := s.store.LifecycleOf(cfg.Dir)
	run := s.ends.run(cfg.Dir)
	run.mu.Lock()
	last := map[string]any{}
	if !run.at.IsZero() {
		last = map[string]any{"at": run.at.UTC().Format(time.RFC3339), "suspended": run.suspended, "removed": run.removed,
			"reminded": run.reminded, "skipped": run.skipped, "error": run.err}
	}
	run.mu.Unlock()
	out := map[string]any{"remindPerson": lc.RemindPerson, "remindAdmins": lc.RemindAdmins, "mailOn": cfg.Mail.Enabled && cfg.Mail.PublicURL != "",
		"reminderDays": lifecycle.ReminderDays, "last": last, "upcoming": []endItem{}, "memberEnds": false}
	if c, err := s.svc(); err == nil {
		defer c.Close()
		now := time.Now()
		if classes, err := c.ObjectClassNames(); err == nil {
			out["memberEnds"] = classes[strings.ToLower(endsClass)]
		}
		if a, m, err := s.scanEnds(c, now); err == nil {
			s.nameMembers(c, m)
			all := append(a, m...)
			sort.SliceStable(all, func(i, j int) bool { return all[i].Date < all[j].Date })
			if len(all) > 200 {
				all = all[:200]
			}
			if all != nil {
				out["upcoming"] = all
			}
		}
	}
	writeJSON(w, out)
}

func (s *Server) lifecyclePut(w http.ResponseWriter, r *http.Request, sess *session.Session) {
	var in config.Lifecycle
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		fail(w, http.StatusBadRequest, "Invalid request.")
		return
	}
	if err := s.store.SetLifecycle(s.c().Dir, in); err != nil {
		fail(w, http.StatusInternalServerError, "Couldn't save that: "+err.Error()+".")
		return
	}
	audit(sess, "lifecycle.settings", "end dates", "remindPerson", fmt.Sprint(in.RemindPerson), "remindAdmins", fmt.Sprint(in.RemindAdmins))
	writeJSON(w, map[string]bool{"ok": true})
}

func (s *Server) lifecycleRun(w http.ResponseWriter, _ *http.Request, sess *session.Session) {
	res, err := s.checkEnds(time.Now())
	if err != nil {
		fail(w, http.StatusBadGateway, "The check couldn't finish: "+err.Error()+".")
		return
	}
	audit(sess, "lifecycle.run", "end dates", "suspended", fmt.Sprint(res.Suspended), "removed", fmt.Sprint(res.Removed), "reminded", fmt.Sprint(res.Reminded))
	skipped := res.Skipped
	if skipped == nil {
		skipped = []string{}
	}
	writeJSON(w, map[string]any{"suspended": res.Suspended, "removed": res.Removed, "reminded": res.Reminded, "skipped": skipped})
}
