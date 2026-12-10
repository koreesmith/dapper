package api

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/koreesmith/dapper/backend/internal/config"
	"github.com/koreesmith/dapper/backend/internal/mail"
)

func TestBuiltInWordingMatchesWhatWasAlwaysSent(t *testing.T) {
	s := mailServer(t)
	vals := emailVars("Acme Dapper", "dapper.example.org", "https://dapper.example.org", "Ann", "ann")
	vals["link"] = "https://dapper.example.org/#/reset/TOK"
	sub, body := s.renderEmail("reset", vals)
	want := "Hello Ann,\n\nWe received a request to reset the password for the account \"ann\" on dapper.example.org.\n\n" +
		"To choose a new password, open this link within the next hour. It can be used once:\n\nhttps://dapper.example.org/#/reset/TOK\n\n" +
		"If you didn't ask for this, you can ignore this message. Your password stays the same until someone opens the link and chooses a new one.\n\nAcme Dapper\n"
	if sub != "Reset your Acme Dapper password" || body != want {
		t.Errorf("reset wording changed:\n%q\n%q", sub, body)
	}
}

func TestEveryBuiltInPassesItsOwnChecks(t *testing.T) {
	for _, k := range emailKinds {
		if msg := k.checkTemplate(k.Subject, k.Body); msg != "" {
			t.Errorf("%s: %s", k.ID, msg)
		}
	}
}

func TestTemplateChecks(t *testing.T) {
	reset, _ := kindByID("reset")
	cases := []struct{ name, sub, body, want string }{
		{"blank", "", "x {link}", "need some text"},
		{"multi-line subject", "a\nb", "x {link}", "single line"},
		{"unknown placeholder", "Hi", "x {link} {password}", "{password}"},
		{"placeholder of another kind", "Hi", "x {link} {days}", "{days}"},
		{"missing link", "Hi", "no link here", "{link}"},
		{"too long", strings.Repeat("a", maxSubject+1), "{link}", "too long"},
		{"fine", "Hi {name}", "Open {link}", ""},
	}
	for _, c := range cases {
		got := reset.checkTemplate(c.sub, c.body)
		if c.want == "" && got != "" || c.want != "" && !strings.Contains(got, c.want) {
			t.Errorf("%s: got %q, want it to mention %q", c.name, got, c.want)
		}
	}
	changed, _ := kindByID("changed")
	if msg := changed.checkTemplate("Changed", "No link needed here."); msg != "" {
		t.Errorf("the changed notice needs no link: %s", msg)
	}
}

func TestFillIsSinglePassAndOneLine(t *testing.T) {
	// A first name that looks like a placeholder, or contains a line break, must not be expanded or split a header.
	vals := emailVars("S", "h", "https://h", "{link}\r\nBcc: x@evil.example", "u")
	vals["link"] = "https://h/#/reset/SECRET"
	out := fill("{greeting}|{name}", vals)
	if strings.Contains(out, "SECRET") {
		t.Errorf("a value was filled in again: %q", out)
	}
	if strings.ContainsAny(out, "\r\n") {
		t.Errorf("a line break got through: %q", out)
	}
	if got := fill("{unknown} {site}", vals); got != "{unknown} S" {
		t.Errorf("unknown placeholders stay as typed: %q", got)
	}
}

func TestCustomWordingIsPerDirectoryAndAnInvalidOneFallsBack(t *testing.T) {
	s := twoDirectories(t)
	if err := s.store.SetMessages("b", config.Messages{FromName: "Beta IT", Templates: map[string]config.Template{
		"welcome": {Subject: "Hi {name}, welcome to Beta", Body: "{greeting}\nUse {link}\nSigned, Beta IT"},
	}}); err != nil {
		t.Fatal(err)
	}
	a, b := s.scope("a"), s.scope("b")
	vals := emailVars("X", "h", "https://h", "Zed", "zed")
	vals["link"] = "https://h/#/reset/T"
	subA, _ := a.renderEmail("welcome", vals)
	subB, bodyB := b.renderEmail("welcome", vals)
	if subA != "Welcome to X" {
		t.Errorf("the other directory keeps the built-in wording: %q", subA)
	}
	if subB != "Hi Zed, welcome to Beta" || !strings.Contains(bodyB, "Signed, Beta IT") || !strings.Contains(bodyB, "https://h/#/reset/T") {
		t.Errorf("custom wording not used: %q %q", subB, bodyB)
	}
	if a.dirMail().FromName == "Beta IT" || b.dirMail().FromName != "Beta IT" {
		t.Errorf("sender name: %q / %q", a.dirMail().FromName, b.dirMail().FromName)
	}
	// A saved template that can no longer be used (no link) must never produce a message nobody can act on.
	_ = s.store.SetMessages("b", config.Messages{Templates: map[string]config.Template{"welcome": {Subject: "s", Body: "no link"}}})
	if sub, _ := s.scope("b").renderEmail("welcome", vals); sub != "Welcome to X" {
		t.Errorf("should fall back to the built-in: %q", sub)
	}
}

func TestWordingSurvivesASettingsSave(t *testing.T) {
	s := twoDirectories(t)
	if err := s.store.SetMessages("a", config.Messages{FromName: "Alpha IT"}); err != nil {
		t.Fatal(err)
	}
	if err := s.store.SetMessages("b", config.Messages{FromName: "Beta IT"}); err != nil {
		t.Fatal(err)
	}
	// Saving the first directory's ordinary settings rebuilds its entry in the list from the flat fields.
	c := *s.store.Get()
	if err := s.store.Save(&c); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]string{"a": "Alpha IT", "b": "Beta IT"} {
		if got := s.store.MessagesOf(id).FromName; got != want {
			t.Errorf("wording of %s lost by a save: %q", id, got)
		}
	}
}

func TestCheckTemplatesKeepsOnlyWhatDiffers(t *testing.T) {
	reset, _ := kindByID("reset")
	out, msg := checkTemplates(templatesIn{FromName: " IT ", Templates: map[string]config.Template{
		"reset":   {Subject: reset.Subject, Body: reset.Body}, // same as built-in
		"welcome": {},                                         // blank
		"changed": {Subject: "Changed!", Body: "Your password changed on {time}."},
	}})
	if msg != "" || out.FromName != "IT" || len(out.Templates) != 1 || out.Templates["changed"].Subject != "Changed!" {
		t.Errorf("%q %+v", msg, out)
	}
	if _, msg := checkTemplates(templatesIn{Templates: map[string]config.Template{"nope": {Subject: "a", Body: "b"}}}); msg == "" {
		t.Error("an unknown message should be refused")
	}
	if _, msg := checkTemplates(templatesIn{Templates: map[string]config.Template{"welcome": {Subject: "a", Body: "b"}}}); msg == "" {
		t.Error("a welcome without its link should be refused")
	}
	if _, msg := checkTemplates(templatesIn{FromName: "a\nb"}); msg == "" {
		t.Error("a multi-line sender name should be refused")
	}
}

func TestWelcomeUsesTheDirectorysWording(t *testing.T) {
	var sent []mail.Message
	s := welcomeServer(t, &sent, nil)
	_ = s.store.SetMessages("", config.Messages{})
	// mailServer has a single default directory
	id := s.c().Dir
	if err := s.store.SetMessages(id, config.Messages{FromName: "Ops", Templates: map[string]config.Template{
		"welcome": {Subject: "Hello from {site}", Body: "{greeting} user {username} link {link}"},
	}}); err != nil {
		t.Fatal(err)
	}
	ok, msg := s.sendWelcome("uid=ann,ou=p,dc=x", "ann", map[string][]string{"mail": {"ann@example.org"}, "givenName": {"Ann"}})
	if !ok {
		t.Fatal(msg)
	}
	if sent[0].Subject != "Hello from Ops" || !strings.HasPrefix(sent[0].Body, "Hello Ann, user ann link https://dapper.example.org/#/reset/") {
		t.Errorf("%q / %q", sent[0].Subject, sent[0].Body)
	}
}

func TestKindListNeverHasNullArrays(t *testing.T) {
	s := mailServer(t)
	w := httptest.NewRecorder()
	s.emailTemplatesGet(w, httptest.NewRequest("GET", "/api/admin/mail/templates", nil), nil)
	if strings.Contains(w.Body.String(), "null") {
		t.Errorf("a null would break the page: %s", w.Body.String())
	}
}
