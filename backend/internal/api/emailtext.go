package api

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/koreesmith/dapper/backend/internal/config"
)

// The wording of the emails Dapper sends. Each kind has built-in wording, written with {placeholders}; a directory can
// replace the subject and body of any kind. The text is plain text and is only ever filled in from the values below,
// which Dapper works out itself: the link is built from Dapper's own web address, and no placeholder holds a password.

type emailKind struct {
	ID, Title, When string
	Placeholders    []string // the ones this kind can use
	Required        []string // the ones it can't do without
	Subject, Body   string   // the built-in wording
}

var placeholderHelp = map[string]string{
	"greeting": "“Hello Anna,” or just “Hello,” when there is no first name",
	"name":     "the person's first name (may be empty)",
	"username": "the account's username",
	"site":     "the sender name (your site's name)",
	"host":     "Dapper's web address without https://",
	"url":      "Dapper's web address, to sign in",
	"link":     "the one-time link",
	"when":     "“tomorrow” or “in 5 days”",
	"days":     "the number of days left",
	"date":     "the date the password expires",
	"list":     "what is ending soon, one line each",
	"time":     "when the password was changed",
	"how":      "how it was changed (a sentence)",
}

var emailKinds = []emailKind{
	{ID: "reset", Title: "Password reset link", When: "Sent when someone asks for a link on the “Forgot your password?” page.",
		Placeholders: []string{"greeting", "name", "username", "site", "host", "url", "link"}, Required: []string{"link"},
		Subject: "Reset your {site} password",
		Body: "{greeting}\n\nWe received a request to reset the password for the account \"{username}\" on {host}.\n\n" +
			"To choose a new password, open this link within the next hour. It can be used once:\n\n{link}\n\n" +
			"If you didn't ask for this, you can ignore this message. Your password stays the same until someone opens the link and chooses a new one.\n\n{site}\n"},
	{ID: "changed", Title: "Password changed notice", When: "Sent after any password change, so a change nobody expected is noticed. It never contains a password.",
		Placeholders: []string{"greeting", "name", "username", "site", "host", "url", "time", "how"},
		Subject:      "Your password was changed",
		Body: "{greeting}\n\nThe password for the account \"{username}\" on {host} was changed on {time}.\n\n{how}\n\n" +
			"If this was you, there is nothing more to do. If it wasn't, contact your administrator right away.\n\n{site}\n"},
	{ID: "welcome", Title: "Welcome message", When: "Sent to a new person, with a one-time link to choose their own password (valid 7 days).",
		Placeholders: []string{"greeting", "name", "username", "site", "host", "url", "link"}, Required: []string{"link"},
		Subject: "Welcome to {site}",
		Body: "{greeting}\n\nAn account has been created for you on {host}.\n\nYour username is: {username}\n\n" +
			"To choose your password, open this link within the next 7 days. It can be used once:\n\n{link}\n\n" +
			"After that you can sign in at {url}\n\n{site}\n"},
	{ID: "expiry", Title: "Password expiry reminder", When: "Sent before a password expires, when password rules make passwords expire.",
		Placeholders: []string{"greeting", "name", "username", "site", "host", "url", "when", "days", "date"},
		Subject:      "Your {site} password expires {when}",
		Body: "{greeting}\n\nThe password for the account \"{username}\" on {host} expires {when}, on {date}.\n\n" +
			"To choose a new one, sign in at {url} and use \"Change password\" on the My account page.\n\n" +
			"If it expires first, use \"Forgot your password?\" on the sign-in page, or ask an administrator to reset it.\n\n{site}\n"},
}

func init() {
	emailKinds = append(emailKinds,
		emailKind{ID: "ending", Title: "Account ending reminder", When: "Sent a week before an account's end date, when reminders for the person are turned on under Account end dates.",
			Placeholders: []string{"greeting", "name", "username", "site", "host", "url", "when", "days", "date"},
			Subject:      "Your {site} account ends {when}",
			Body: "{greeting}\n\nThe account \"{username}\" on {host} ends {when}, on {date}. After that you won't be able to sign in.\n\n" +
				"If you think this is a mistake, contact your administrator.\n\n{site}\n"},
		emailKind{ID: "ending-admin", Title: "Ending soon, for administrators", When: "Sent to the administrators when accounts or group memberships are about to end, when reminders for administrators are turned on.",
			Placeholders: []string{"greeting", "name", "username", "site", "host", "url", "days", "list"}, Required: []string{"list"},
			Subject: "Ending soon on {site}",
			Body: "{greeting}\n\nThese end within the next {days} days on {host}:\n\n{list}\n\n" +
				"An account whose day has passed is suspended, never deleted, and a group membership is removed. To change a date, open the person or the group at {url}\n\n{site}\n"},
	)
}

func kindByID(id string) (emailKind, bool) {
	for _, k := range emailKinds {
		if k.ID == id {
			return k, true
		}
	}
	return emailKind{}, false
}

const (
	maxSubject = 150
	maxBody    = 5000
)

var placeholderRE = regexp.MustCompile(`\{([A-Za-z_]+)\}`)

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

func (k emailKind) allowedList() string {
	l := append([]string(nil), k.Placeholders...)
	sort.Strings(l)
	for i, p := range l {
		l[i] = "{" + p + "}"
	}
	return strings.Join(l, ", ")
}

// checkTemplate says, in plain words, what is wrong with a subject and body, or "" when they are fine.
func (k emailKind) checkTemplate(subject, body string) string {
	if strings.TrimSpace(subject) == "" || strings.TrimSpace(body) == "" {
		return "Both the subject and the message need some text. To go back to the built-in wording, use “Restore default”."
	}
	if strings.ContainsAny(subject, "\r\n") {
		return "The subject must be a single line."
	}
	if len([]rune(subject)) > maxSubject {
		return fmt.Sprintf("The subject is too long (at most %d characters).", maxSubject)
	}
	if len([]rune(body)) > maxBody {
		return fmt.Sprintf("The message is too long (at most %d characters).", maxBody)
	}
	for _, text := range []string{subject, body} {
		for _, m := range placeholderRE.FindAllStringSubmatch(text, -1) {
			if !contains(k.Placeholders, m[1]) {
				return fmt.Sprintf("“{%s}” isn't something Dapper can fill in for this message. You can use: %s.", m[1], k.allowedList())
			}
		}
	}
	for _, r := range k.Required {
		if !strings.Contains(body, "{"+r+"}") {
			return fmt.Sprintf("The message has to contain {%s}, or the person has no way to use it.", r)
		}
	}
	return ""
}

// oneLine keeps a value from adding lines to a header or splitting a sentence.
func oneLine(v string) string {
	return strings.TrimSpace(strings.NewReplacer("\r", " ", "\n", " ").Replace(v))
}

// fill replaces each {placeholder} with its value in a single pass, so a value that happens to contain braces is
// never filled in again. Anything in braces that isn't a known placeholder is left as typed.
func fill(text string, vals map[string]string) string {
	return placeholderRE.ReplaceAllStringFunc(text, func(m string) string {
		if v, ok := vals[m[1:len(m)-1]]; ok {
			return v
		}
		return m
	})
}

// wording is the subject and body to use for a kind in a directory: its own, if it has a valid one, else the built-in.
func wording(k emailKind, msgs config.Messages) (subject, body string) {
	if t, ok := msgs.Templates[k.ID]; ok && k.checkTemplate(t.Subject, t.Body) == "" {
		return t.Subject, t.Body
	}
	return k.Subject, k.Body
}

// emailVars are the values every kind may use. Names and usernames are cut to one line: they come from the directory.
func emailVars(site, host, url, given, username string) map[string]string {
	greeting := "Hello,"
	if g := oneLine(given); g != "" {
		greeting = "Hello " + g + ","
	}
	return map[string]string{
		"greeting": greeting, "name": oneLine(given), "username": oneLine(username),
		"site": site, "host": host, "url": url,
	}
}

// renderEmail makes the subject and body of one kind for a directory.
func (s *Server) renderEmail(kind string, vals map[string]string) (subject, body string) {
	k, _ := kindByID(kind)
	sub, bod := wording(k, s.store.MessagesOf(s.c().Dir))
	return oneLine(fill(sub, vals)), fill(bod, vals)
}

// dirMail is the mail settings for this directory's emails: the server's, with the directory's own sender name if it
// has one.
func (s *Server) dirMail() config.Mail {
	m := s.c().Mail
	if n := strings.TrimSpace(s.store.MessagesOf(s.c().Dir).FromName); n != "" {
		m.FromName = n
	}
	return m
}
