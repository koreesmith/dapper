package session

import (
	"testing"
	"time"

	"github.com/koreesmith/dapper/backend/internal/ldapclient"
)

func TestRevokeFor(t *testing.T) {
	st := NewStore(time.Hour, time.Hour)
	mk := func(dn string) *Session {
		return st.Create(dn, false, "default", &ldapclient.Client{}) // no connection: sessions only need something to close
	}
	a1, a2, b := mk("uid=a,ou=p"), mk("UID=A,OU=P"), mk("uid=b,ou=p")
	if n := st.RevokeFor("uid=a,ou=p", a1.ID); n != 1 {
		t.Fatalf("expected to end 1 other session, ended %d", n)
	}
	if st.Get(a1.ID) == nil || st.Get(a2.ID) != nil || st.Get(b.ID) == nil {
		t.Error("only the other session of the same account (any DN case) should end")
	}
	if n := st.RevokeFor("uid=a,ou=p", ""); n != 1 || st.Get(a1.ID) != nil || st.Get(b.ID) == nil {
		t.Errorf("ending all of one account's sessions: %d", n)
	}
}

func TestRevokeDirectoryEndsOnlyThatDirectorysSessions(t *testing.T) {
	st := NewStore(time.Hour, time.Hour)
	a := st.Create("uid=a", false, "one", &ldapclient.Client{})
	b := st.Create("uid=b", false, "two", &ldapclient.Client{})
	c := st.Create("uid=c", false, "two", &ldapclient.Client{})
	if n := st.RevokeDirectory("two"); n != 2 {
		t.Fatalf("ended %d, want 2", n)
	}
	if st.Get(a.ID) == nil || st.Get(b.ID) != nil || st.Get(c.ID) != nil {
		t.Fatal("only the sessions in directory two should have ended")
	}
}

func TestDemoteServerAdminsKeepsOnlyTheActor(t *testing.T) {
	st := NewStore(time.Hour, time.Hour)
	a := st.Create("uid=a", true, "one", &ldapclient.Client{})
	b := st.Create("uid=b", true, "one", &ldapclient.Client{})
	a.SetServer(true)
	b.SetServer(true)
	st.DemoteServerAdmins(a.ID)
	if !a.IsServer() || b.IsServer() {
		t.Fatalf("actor keeps access, others lose it: %v %v", a.IsServer(), b.IsServer())
	}
}
