package api

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/koreesmith/dapper/backend/internal/config"
	"github.com/koreesmith/dapper/backend/internal/lifecycle"
)

func TestEndDatesAreCheckedBeforeTheDirectoryIsTouched(t *testing.T) {
	if e, err := parseEnd(""); e != nil || err != nil {
		t.Errorf("no date means none: %v %v", e, err)
	}
	soon := time.Now().UTC().AddDate(0, 0, 3).Format(lifecycle.Layout)
	if e, err := parseEnd(soon); err != nil || dateText(e) != soon {
		t.Errorf("%s: %v %v", soon, e, err)
	}
	for _, bad := range []string{"2020-01-01", "31/01/2030", "tomorrow", "2999-01-01"} {
		if _, err := parseEnd(bad); err == nil {
			t.Errorf("%q should be refused", bad)
		}
	}
}

func TestEndingEmailsFillInAndPreview(t *testing.T) {
	s := twoDirectories(t)
	for _, id := range []string{"ending", "ending-admin"} {
		k, ok := kindByID(id)
		if !ok {
			t.Fatalf("%s is not an email kind", id)
		}
		if msg := k.checkTemplate(k.Subject, k.Body); msg != "" {
			t.Errorf("%s built-in wording: %s", id, msg)
		}
		v := s.scope("a").sampleVars(k, "Acme")
		body := fill(k.Body, v)
		if strings.Contains(body, "{") {
			t.Errorf("%s leaves a placeholder unfilled: %s", id, body)
		}
	}
	// the list is required in the administrator wording, so it can't be edited away
	k, _ := kindByID("ending-admin")
	if k.checkTemplate("x", "nothing here") == "" {
		t.Error("the administrator message needs {list}")
	}
}

func TestEndDateRequestsRefuseBadDates(t *testing.T) {
	s := twoDirectories(t)
	for _, c := range []struct{ target, body string }{
		{"/api/admin/user/end?dn=uid=x," + aPeople, `{"endDate":"2001-01-01"}`},
		{"/api/admin/user/end?dn=uid=x," + aPeople, `{"endDate":"soon"}`},
		{"/api/admin/group/member/end?dn=cn=g,ou=Group,dc=a,dc=com&member=uid=x," + aPeople, `{"endDate":"2001-01-01"}`},
	} {
		if w := call(t, s, "a", "PUT", c.target, c.body); w.Code != http.StatusBadRequest {
			t.Errorf("%s %s: %d %s", c.target, c.body, w.Code, w.Body)
		}
	}
}

func TestLifecycleSettingsSurviveASaveOfOtherSettings(t *testing.T) {
	s := twoDirectories(t)
	if err := s.store.SetLifecycle("a", config.Lifecycle{RemindPerson: true, RemindAdmins: true}); err != nil {
		t.Fatal(err)
	}
	if err := s.store.SetLifecycle("b", config.Lifecycle{RemindPerson: true}); err != nil {
		t.Fatal(err)
	}
	cfg := *s.store.Get()
	cfg.Session.IdleTimeout = cfg.Session.IdleTimeout + 1
	if err := s.store.Save(&cfg); err != nil {
		t.Fatal(err)
	}
	if got := s.store.LifecycleOf("a"); !got.RemindPerson || !got.RemindAdmins {
		t.Errorf("a lost its choices: %+v", got)
	}
	if got := s.store.LifecycleOf("b"); !got.RemindPerson || got.RemindAdmins {
		t.Errorf("b lost its choices: %+v", got)
	}
}
