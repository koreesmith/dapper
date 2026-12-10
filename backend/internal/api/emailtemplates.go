package api

import (
	"encoding/json"
	"net/http"
	"sort"
	"strings"

	"github.com/koreesmith/dapper/backend/internal/config"
	"github.com/koreesmith/dapper/backend/internal/mail"
	"github.com/koreesmith/dapper/backend/internal/session"
)

type placeholderView struct {
	Name string `json:"name"`
	Help string `json:"help"`
}

type kindView struct {
	ID           string            `json:"id"`
	Title        string            `json:"title"`
	When         string            `json:"when"`
	Placeholders []placeholderView `json:"placeholders"`
	Required     []string          `json:"required"`
	Subject      string            `json:"subject"`
	Body         string            `json:"body"`
	Custom       bool              `json:"custom"`
	DefaultSub   string            `json:"defaultSubject"`
	DefaultBody  string            `json:"defaultBody"`
}

// sampleVars are the made-up values a preview or test message is filled in with. The link points nowhere.
func (s *Server) sampleVars(k emailKind, site string) map[string]string {
	url := strings.TrimRight(s.c().Mail.PublicURL, "/")
	if url == "" {
		url = "https://dapper.example.org"
	}
	v := emailVars(site, hostOf(url), url, "Alex", "alex")
	v["link"] = url + "/#/reset/EXAMPLE-ONLY-NOT-A-REAL-LINK"
	v["when"], v["days"], v["date"] = "in 5 days", "5", "15 January 2027"
	v["list"] = "- Sam Rivera's account ends on 15 January 2027\n- Pat Lee leaves the group staff on 15 January 2027"
	v["time"], v["how"] = "10 December 2026 at 14:30 UTC", "An administrator set a new password for you."
	return v
}

func (s *Server) emailTemplatesGet(w http.ResponseWriter, _ *http.Request, _ *session.Session) {
	msgs := s.store.MessagesOf(s.c().Dir)
	var kinds []kindView
	for _, k := range emailKinds {
		sub, body := wording(k, msgs)
		_, custom := msgs.Templates[k.ID]
		kv := kindView{ID: k.ID, Title: k.Title, When: k.When, Required: append([]string{}, k.Required...), Subject: sub, Body: body,
			Custom: custom && (sub != k.Subject || body != k.Body), DefaultSub: k.Subject, DefaultBody: k.Body}
		ph := append([]string(nil), k.Placeholders...)
		sort.Strings(ph)
		for _, p := range ph {
			kv.Placeholders = append(kv.Placeholders, placeholderView{Name: p, Help: placeholderHelp[p]})
		}
		kinds = append(kinds, kv)
	}
	writeJSON(w, map[string]any{
		"directory": s.directoryNote(), "kinds": kinds,
		"fromName": msgs.FromName, "serverFromName": siteName(s.c().Mail),
		"enabled": s.c().Mail.Enabled,
	})
}

type templatesIn struct {
	FromName  string                     `json:"fromName"`
	Templates map[string]config.Template `json:"templates"`
}

// checkTemplates validates what was sent and returns the wording to keep: only kinds that differ from the built-in.
func checkTemplates(in templatesIn) (config.Messages, string) {
	name := strings.TrimSpace(in.FromName)
	if strings.ContainsAny(name, "\r\n") || len([]rune(name)) > 80 {
		return config.Messages{}, "The sender name must be one line of at most 80 characters."
	}
	out := config.Messages{FromName: name}
	for id, t := range in.Templates {
		k, ok := kindByID(id)
		if !ok {
			return config.Messages{}, "Unknown message."
		}
		if strings.TrimSpace(t.Subject) == "" && strings.TrimSpace(t.Body) == "" {
			continue // blank means the built-in wording
		}
		if msg := k.checkTemplate(t.Subject, t.Body); msg != "" {
			return config.Messages{}, k.Title + ": " + msg
		}
		if t.Subject == k.Subject && t.Body == k.Body {
			continue
		}
		if out.Templates == nil {
			out.Templates = map[string]config.Template{}
		}
		out.Templates[id] = config.Template{Subject: t.Subject, Body: t.Body}
	}
	return out, ""
}

func (s *Server) emailTemplatesPut(w http.ResponseWriter, r *http.Request, sess *session.Session) {
	var in templatesIn
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		fail(w, http.StatusBadRequest, "Invalid request.")
		return
	}
	msgs, msg := checkTemplates(in)
	if msg != "" {
		fail(w, http.StatusBadRequest, msg)
		return
	}
	if err := s.store.SetMessages(s.c().Dir, msgs); err != nil {
		fail(w, http.StatusInternalServerError, "Couldn't save that: "+err.Error()+".")
		return
	}
	auditIn(s.c().Dir, sess, "mail.templates", s.directoryNote()["name"])
	writeJSON(w, map[string]any{"ok": true})
}

type previewIn struct {
	Kind, Subject, Body, FromName string
}

func (s *Server) renderPreview(in previewIn) (subject, body, site, problem string) {
	k, ok := kindByID(in.Kind)
	if !ok {
		return "", "", "", "Unknown message."
	}
	if msg := k.checkTemplate(in.Subject, in.Body); msg != "" {
		return "", "", "", msg
	}
	site = strings.TrimSpace(in.FromName)
	if site == "" {
		site = siteName(s.c().Mail)
	}
	vals := s.sampleVars(k, site)
	return oneLine(fill(in.Subject, vals)), fill(in.Body, vals), site, ""
}

// emailTemplatePreview shows what a message would look like, with made-up values, without saving anything.
func (s *Server) emailTemplatePreview(w http.ResponseWriter, r *http.Request, _ *session.Session) {
	var in previewIn
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		fail(w, http.StatusBadRequest, "Invalid request.")
		return
	}
	sub, body, site, problem := s.renderPreview(in)
	if problem != "" {
		fail(w, http.StatusBadRequest, problem)
		return
	}
	writeJSON(w, map[string]string{"subject": sub, "body": body, "from": site})
}

// emailTemplateTest sends the message, filled in with made-up values and marked as a test, to the administrator's own
// address in the directory they are signed in to.
func (s *Server) emailTemplateTest(w http.ResponseWriter, r *http.Request, sess *session.Session) {
	var in previewIn
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		fail(w, http.StatusBadRequest, "Invalid request.")
		return
	}
	sub, body, site, problem := s.renderPreview(in)
	if problem != "" {
		fail(w, http.StatusBadRequest, problem)
		return
	}
	if !s.c().Mail.Enabled {
		fail(w, http.StatusConflict, "Email is turned off, so nothing can be sent. Turn it on and set up the mail server first.")
		return
	}
	own := s.scope(sess.Dir) // the administrator's own account lives in the directory they signed in to
	svc, err := own.svc()
	if err != nil {
		failLDAP(w, err)
		return
	}
	defer svc.Close()
	e, err := svc.GetAttrs(sess.DN, []string{"mail"})
	to := ""
	if err == nil {
		to = strings.TrimSpace(first(e.Values("mail")))
	}
	if to == "" {
		fail(w, http.StatusBadRequest, "Your own account has no email address, so there is nowhere to send the test. Add one to your account first.")
		return
	}
	m := s.dirMail()
	m.FromName = site
	if err := s.send(m, mail.Message{To: to, Subject: "[Test] " + sub, Body: "This is a test. The values below are made up, and the link goes nowhere.\n\n" + body}); err != nil {
		fail(w, http.StatusBadGateway, "The test message couldn't be sent: "+err.Error()+".")
		return
	}
	auditIn(s.c().Dir, sess, "mail.templates.test", in.Kind)
	writeJSON(w, map[string]string{"sentTo": to})
}
