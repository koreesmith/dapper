package api

import (
	"strings"
	"time"

	"github.com/koreesmith/dapper/backend/internal/mail"
)

// welcomeTTL is how long a new person's set-password link works. It has to outlast a weekend.
const welcomeTTL = 7 * 24 * time.Hour

// sendWelcome emails a new person their username and a one-time link to choose their own password. No password is
// ever put in an email. It reports whether it was sent and, in plain words, why not; the account exists either way.
func (s *Server) sendWelcome(dn, username string, attrs map[string][]string) (bool, string) {
	cfg := s.c()
	if !s.resetEnabled() {
		return false, "Email isn't set up, so no welcome message was sent."
	}
	to := ""
	if v := attrs["mail"]; len(v) > 0 {
		to = strings.TrimSpace(v[0])
	}
	if to == "" {
		return false, "They have no email address, so no welcome message was sent."
	}
	tok, err := s.resets.IssueFor(dn, welcomeTTL)
	if err != nil {
		return false, "Couldn't prepare the welcome message."
	}
	given := ""
	if v := attrs["givenName"]; len(v) > 0 {
		given = strings.TrimSpace(v[0])
	}
	m := s.dirMail()
	vals := emailVars(siteName(m), hostOf(cfg.Mail.PublicURL), cfg.Mail.PublicURL, given, username)
	vals["link"] = cfg.Mail.PublicURL + "/#/reset/" + tok
	subject, body := s.renderEmail("welcome", vals)
	err = s.send(m, mail.Message{To: to, Subject: subject, Body: body})
	if err != nil {
		s.resets.Revoke(dn)
		return false, "The welcome message couldn't be sent: " + err.Error() + "."
	}
	return true, "A welcome message with a link to choose a password was sent to " + to + "."
}
