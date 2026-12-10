// Package api exposes the HTTP/JSON interface used by the web UI.
package api

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	auditrec "github.com/koreesmith/dapper/backend/internal/audit"
	"github.com/koreesmith/dapper/backend/internal/config"
	"github.com/koreesmith/dapper/backend/internal/ldapclient"
	"github.com/koreesmith/dapper/backend/internal/mail"
	"github.com/koreesmith/dapper/backend/internal/passkeys"
	"github.com/koreesmith/dapper/backend/internal/policy"
	"github.com/koreesmith/dapper/backend/internal/resets"
	"github.com/koreesmith/dapper/backend/internal/session"
)

// Version is the build's version, set from main.
var Version = "dev"

const cookieName = "dapper_session"

// core is the state every Server shares: the settings, the sessions, the rate limiter and so on.
type core struct {
	store    *config.Store
	policy   *policy.Policy
	sessions *session.Store
	limit    *limiter
	resets   *resets.Store
	ends     endRuns                  // the end date checks: what the last check of each directory did
	remind   remindRuns               // the expiry reminders: what the last check of each directory did
	sender   func(mail.Message) error // tests replace the real mail sender

	pkOnce   sync.Once
	pk       *passkeys.Store // registered passkeys (see passkeys.go)
	pkChal   *pkChallenges
	pkErr    error
	pkByDN   func(s *Server, dn string) (pkPerson, error) // tests replace the directory lookups
	pkByUUID func(s *Server, uuid string) (pkPerson, error)
	pwCheck  func(dn, password string) (bool, error)                         // tests replace the password check
	pkAccess func(sc *Server, dn string) (isAdmin, isServer bool, err error) // and the access check

	mig        migState    // a migration into a Dapper-run server, if one is under way
	imp        importState // an import into a new directory, if one is under way
	dirMu      sync.Mutex  // one directory is added or removed at a time
	setupMu    sync.Mutex
	setupToken string // required for the setup wizard while Dapper is unconfigured
}

// Server answers requests. The one made by New is not tied to a directory (sign-in, setup, health);
// for each signed-in request the middleware hands the handler a Server bound to the directory the
// person signed in to (see scope), so s.c(), s.svc() and s.withSvc() always mean that directory.
type Server struct {
	*core
	dir string // "" means the first directory
}

// scope returns a Server for one directory. It shares all state with s.
func (s *Server) scope(dir string) *Server { return &Server{core: s.core, dir: dir} }

// scopeOfDN returns a Server for the directory that holds dn, or nil if no directory does. It is how
// a one-time link (which only knows the account it is for) finds the right directory.
func (s *Server) scopeOfDN(dn string) *Server {
	id, ok := s.store.DirectoryOf(dn)
	if !ok {
		return nil
	}
	return s.scope(id)
}

// inDirectory reports whether dn belongs to this server's directory: it is the directory's suffix or below it.
func (s *Server) inDirectory(dn string) bool { return config.WithinOrEqual(s.c().Suffix(), dn) }

// outsideDirectory answers a request that names an entry outside the person's directory.
func outsideDirectory(w http.ResponseWriter) {
	fail(w, http.StatusForbidden, "That entry isn't in the directory you are signed in to.")
}

func New(store *config.Store, pol *policy.Policy) *Server {
	cfg := store.Get()
	s := &Server{core: &core{
		store:    store,
		policy:   pol,
		limit:    newLimiter(),
		resets:   resets.NewStore(),
		sessions: session.NewStore(cfg.Session.IdleTimeout, cfg.Session.MaxAge),
	}}
	if !store.Configured() {
		s.setupToken = newSetupToken()
	}
	go s.reminderLoop()
	go s.lifecycleLoop()
	if l, err := auditrec.Open(cfg.DataDir); err != nil {
		log.Printf("the activity record couldn't be opened (%v); actions are still written to this log", err)
	} else {
		auditLog = l
	}
	return s
}

// c returns the current configuration snapshot for this server's directory.
func (s *Server) c() *config.Config {
	if s.dir == "" {
		return s.store.Get()
	}
	if v, ok := s.store.View(s.dir); ok {
		return v
	}
	// The directory was removed while a request was running. Never fall back to another directory:
	// an empty configuration has no service account, so whatever was about to happen fails.
	return &config.Config{}
}

// server returns how to reach the directory, from the current configuration.
func (s *Server) server() ldapclient.Server {
	c := s.c()
	return ldapclient.Server{URL: c.LDAP.URL, StartTLS: c.LDAP.StartTLS, SkipVerify: c.LDAP.SkipVerify, CAFile: c.LDAP.CAFile}
}

// SetupToken is the code needed to run the setup wizard, or "" once configured.
func (s *Server) SetupToken() string {
	s.setupMu.Lock()
	defer s.setupMu.Unlock()
	return s.setupToken
}

// handler is an API handler that needs a signed-in person. It receives a Server bound to that person's directory.
type handler func(*Server, http.ResponseWriter, *http.Request, *session.Session)

func (s *Server) Handler(static http.Handler) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/login", s.login)
	mux.HandleFunc("GET /api/passkeys/status", s.passkeyStatus)
	mux.HandleFunc("POST /api/passkeys/login/begin", s.passkeyLoginBegin)
	mux.HandleFunc("POST /api/passkeys/login/finish", s.passkeyLoginFinish)
	mux.HandleFunc("GET /api/me/passkeys", s.user((*Server).passkeysList))
	mux.HandleFunc("POST /api/me/passkeys/begin", s.user((*Server).passkeyAddBegin))
	mux.HandleFunc("POST /api/me/passkeys/finish", s.user((*Server).passkeyAddFinish))
	mux.HandleFunc("DELETE /api/me/passkeys", s.user((*Server).passkeyRemove))
	mux.HandleFunc("GET /api/admin/user/passkeys", s.admin((*Server).passkeysAdminGet))
	mux.HandleFunc("DELETE /api/admin/user/passkeys", s.admin((*Server).passkeysAdminRemoveAll))
	mux.HandleFunc("POST /api/logout", s.logout)
	mux.HandleFunc("GET /api/directories", s.directoriesList)
	mux.HandleFunc("GET /api/me", s.user((*Server).me))
	mux.HandleFunc("GET /api/password/forgot", s.forgotStatus)
	mux.HandleFunc("POST /api/password/forgot", s.forgot)
	mux.HandleFunc("POST /api/password/reset/check", s.resetCheck)
	mux.HandleFunc("POST /api/password/reset", s.resetPasswordByLink)

	mux.HandleFunc("GET /api/setup/status", s.setupStatus)
	mux.HandleFunc("POST /api/setup/discover", s.setupGate(s.setupDiscover))
	mux.HandleFunc("POST /api/setup/check", s.setupGate(s.setupCheck))
	mux.HandleFunc("GET /api/setup/bundled/status", s.setupGate(s.setupBundledStatus))
	mux.HandleFunc("POST /api/setup/bundled/preview", s.setupGate(s.setupBundledPreview))
	mux.HandleFunc("POST /api/setup/bundled/apply", s.setupGate(s.setupBundledApply))
	mux.HandleFunc("POST /api/setup/groups", s.setupGate(s.setupGroups))
	mux.HandleFunc("POST /api/setup/people", s.setupGate(s.setupPeople))
	mux.HandleFunc("POST /api/setup/complete", s.setupGate(s.setupComplete))
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, map[string]string{"status": "ok", "version": Version})
	})
	mux.HandleFunc("GET /api/version", func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, map[string]string{"version": Version}) })

	// Self-service: any signed-in user, limited to their own account and the field policy.
	mux.HandleFunc("GET /api/me/profile", s.user((*Server).getProfile))
	mux.HandleFunc("PATCH /api/me/profile", s.user((*Server).updateProfile))
	mux.HandleFunc("POST /api/me/password", s.user((*Server).changeOwnPassword))
	mux.HandleFunc("GET /api/me/password-policy", s.user((*Server).myPasswordPolicy))
	mux.HandleFunc("GET /api/photo", s.user((*Server).getPhoto))
	mux.HandleFunc("PUT /api/me/photo", s.user((*Server).putOwnPhoto))
	mux.HandleFunc("DELETE /api/me/photo", s.user((*Server).deleteOwnPhoto))
	mux.HandleFunc("PUT /api/admin/user/photo", s.admin((*Server).putUserPhoto))
	mux.HandleFunc("DELETE /api/admin/user/photo", s.admin((*Server).deleteUserPhoto))

	// Administration of people, groups and settings.
	mux.HandleFunc("GET /api/admin/users", s.admin((*Server).listUsers))
	mux.HandleFunc("POST /api/admin/users", s.admin((*Server).createUser))
	mux.HandleFunc("GET /api/admin/ous", s.admin((*Server).listOUs))
	mux.HandleFunc("POST /api/admin/ous", s.admin((*Server).createOU))
	mux.HandleFunc("POST /api/admin/ous/rename", s.admin((*Server).renameOU))
	mux.HandleFunc("DELETE /api/admin/ou", s.admin((*Server).deleteOU))
	mux.HandleFunc("POST /api/admin/user/move", s.admin((*Server).movePerson))
	mux.HandleFunc("POST /api/admin/users/import", s.admin((*Server).importUsers))
	mux.HandleFunc("POST /api/admin/users/bulk", s.admin((*Server).bulkUsers))
	mux.HandleFunc("GET /api/admin/user", s.admin((*Server).getUser))
	mux.HandleFunc("PATCH /api/admin/user", s.admin((*Server).updateUser))
	mux.HandleFunc("DELETE /api/admin/user", s.admin((*Server).deleteUser))
	mux.HandleFunc("POST /api/admin/user/suspend", s.admin(s.setSuspended(true)))
	mux.HandleFunc("POST /api/admin/user/restore", s.admin(s.setSuspended(false)))
	mux.HandleFunc("POST /api/admin/user/password", s.admin((*Server).resetPassword))
	mux.HandleFunc("GET /api/admin/groups", s.admin((*Server).listGroups))
	mux.HandleFunc("POST /api/admin/groups", s.admin((*Server).createGroup))
	mux.HandleFunc("GET /api/admin/group", s.admin((*Server).getGroup))
	mux.HandleFunc("DELETE /api/admin/group", s.admin((*Server).deleteGroup))
	mux.HandleFunc("GET /api/admin/audit", s.admin((*Server).listAudit))
	mux.HandleFunc("GET /api/admin/groups/check", s.admin((*Server).checkGroups))
	mux.HandleFunc("POST /api/admin/group/gid", s.admin((*Server).groupGID))
	mux.HandleFunc("POST /api/admin/user/gid", s.admin((*Server).personGID))
	mux.HandleFunc("POST /api/admin/group/members", s.admin(s.changeMember(true)))
	mux.HandleFunc("DELETE /api/admin/group/members", s.admin(s.changeMember(false)))
	mux.HandleFunc("GET /api/admin/settings", s.admin((*Server).getSettings))
	mux.HandleFunc("GET /api/admin/ca", s.serverAdmin((*Server).caGet))
	mux.HandleFunc("PUT /api/admin/ca", s.serverAdmin((*Server).caPut))
	mux.HandleFunc("GET /api/admin/connect", s.admin((*Server).connectGet))
	mux.HandleFunc("GET /api/admin/migration", s.serverAdmin((*Server).migrationStatus))
	mux.HandleFunc("POST /api/admin/migration/check", s.serverAdmin((*Server).migrationCheckHandler))
	mux.HandleFunc("POST /api/admin/migration/copy", s.serverAdmin((*Server).migrationCopy))
	mux.HandleFunc("POST /api/admin/migration/switch", s.serverAdmin((*Server).migrationSwitch))
	mux.HandleFunc("POST /api/admin/migration/rollback", s.serverAdmin((*Server).migrationRollback))
	mux.HandleFunc("POST /api/admin/migration/finish", s.serverAdmin((*Server).migrationFinish))
	mux.HandleFunc("GET /api/admin/service-accounts", s.admin((*Server).serviceAccountsList))
	mux.HandleFunc("POST /api/admin/service-accounts", s.admin((*Server).serviceAccountCreate))
	mux.HandleFunc("POST /api/admin/service-accounts/password", s.admin((*Server).serviceAccountPassword))
	mux.HandleFunc("POST /api/admin/service-accounts/test", s.admin((*Server).serviceAccountTestHandler))
	mux.HandleFunc("DELETE /api/admin/service-account", s.admin((*Server).serviceAccountDelete))
	mux.HandleFunc("GET /api/admin/server-admins", s.serverAdmin((*Server).serverAdminsGet))
	mux.HandleFunc("PUT /api/admin/server-admins", s.serverAdmin((*Server).serverAdminsPut))
	mux.HandleFunc("PUT /api/admin/directories/sign-in", s.serverAdmin((*Server).signInListPut))
	mux.HandleFunc("GET /api/admin/directories", s.serverAdmin((*Server).directoriesGet))
	mux.HandleFunc("POST /api/admin/directories/preview", s.serverAdmin((*Server).directoryPreview))
	mux.HandleFunc("POST /api/admin/directories", s.serverAdmin((*Server).directoryCreate))
	mux.HandleFunc("GET /api/admin/directories/remove", s.serverAdmin((*Server).directoryRemovePreview))
	mux.HandleFunc("DELETE /api/admin/directories", s.serverAdmin((*Server).directoryRemove))
	mux.HandleFunc("POST /api/admin/directories/import/check", s.serverAdmin((*Server).importCheckHandler))
	mux.HandleFunc("POST /api/admin/directories/import", s.serverAdmin((*Server).importStart))
	mux.HandleFunc("GET /api/admin/directories/import", s.serverAdmin((*Server).importStatus))
	mux.HandleFunc("DELETE /api/admin/directories/import", s.serverAdmin((*Server).importAck))
	mux.HandleFunc("GET /api/admin/backups", s.serverAdmin((*Server).backupsGet))
	mux.HandleFunc("POST /api/admin/backups", s.serverAdmin((*Server).backupsCreate))
	mux.HandleFunc("GET /api/admin/backups/download", s.serverAdmin((*Server).backupsDownload))
	mux.HandleFunc("GET /api/admin/backups/ldif", s.serverAdmin((*Server).backupsLDIF))
	mux.HandleFunc("GET /api/admin/mail", s.serverAdmin((*Server).mailGet))
	mux.HandleFunc("PUT /api/admin/mail", s.serverAdmin((*Server).mailPut))
	mux.HandleFunc("POST /api/admin/mail/test", s.serverAdmin((*Server).mailTest))
	mux.HandleFunc("GET /api/admin/mail/templates", s.serverAdminFor((*Server).emailTemplatesGet))
	mux.HandleFunc("PUT /api/admin/mail/templates", s.serverAdminFor((*Server).emailTemplatesPut))
	mux.HandleFunc("POST /api/admin/mail/templates/preview", s.serverAdminFor((*Server).emailTemplatePreview))
	mux.HandleFunc("POST /api/admin/mail/templates/test", s.serverAdminFor((*Server).emailTemplateTest))
	mux.HandleFunc("POST /api/admin/mail/reminders", s.admin((*Server).remindersRunNow))
	mux.HandleFunc("GET /api/admin/lifecycle", s.admin((*Server).lifecycleGet))
	mux.HandleFunc("PUT /api/admin/lifecycle", s.admin((*Server).lifecyclePut))
	mux.HandleFunc("POST /api/admin/lifecycle/run", s.admin((*Server).lifecycleRun))
	mux.HandleFunc("PUT /api/admin/user/end", s.admin((*Server).putUserEnd))
	mux.HandleFunc("PUT /api/admin/group/member/end", s.admin((*Server).putMemberEnd))
	mux.HandleFunc("POST /api/admin/settings/check", s.admin((*Server).checkSettings))
	mux.HandleFunc("POST /api/admin/settings/containers", s.admin((*Server).createContainer))
	mux.HandleFunc("GET /api/admin/server/config", s.serverAdminFor((*Server).serverGet))
	mux.HandleFunc("POST /api/admin/server/preview", s.serverAdminFor((*Server).serverPreview))
	mux.HandleFunc("POST /api/admin/server/apply", s.serverAdminFor((*Server).serverApply))
	mux.HandleFunc("GET /api/admin/overlays", s.serverAdminFor((*Server).overlaysGet))
	mux.HandleFunc("POST /api/admin/overlays/unlock", s.serverAdmin((*Server).overlaysUnlock))
	mux.HandleFunc("POST /api/admin/overlays/lock", s.serverAdmin((*Server).overlaysLock))
	mux.HandleFunc("POST /api/admin/overlays/preview", s.serverAdminFor((*Server).overlaysPreview))
	mux.HandleFunc("POST /api/admin/overlays/apply", s.serverAdminFor((*Server).overlaysApply))
	mux.HandleFunc("POST /api/admin/overlays/memberof/refresh", s.serverAdminFor((*Server).overlaysRefreshMemberOf))
	mux.HandleFunc("GET /api/admin/overlays/backup", s.serverAdminFor((*Server).overlaysBackup))
	mux.HandleFunc("PUT /api/admin/settings", s.admin((*Server).putSettings))
	mux.HandleFunc("PUT /api/admin/settings/fields", s.admin((*Server).putFieldPolicy))

	// Admin-only directory access. Enforced here, not just hidden in the UI.
	mux.HandleFunc("GET /api/admin/children", s.admin((*Server).children))
	mux.HandleFunc("GET /api/admin/entry", s.admin((*Server).getEntry))
	mux.HandleFunc("GET /api/admin/search", s.admin((*Server).search))
	mux.HandleFunc("POST /api/admin/entry", s.admin((*Server).addEntry))
	mux.HandleFunc("PATCH /api/admin/entry", s.admin((*Server).modifyEntry))
	mux.HandleFunc("DELETE /api/admin/entry", s.admin((*Server).deleteEntry))

	if static != nil {
		mux.Handle("/", static)
	}
	return secure(mux)
}

// secure adds security headers and a CSRF guard: state-changing requests must
// carry a custom header that a cross-site form cannot set.
func secure(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'")
		if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Header.Get("X-Requested-With") != "dapper" {
			fail(w, http.StatusForbidden, "forbidden")
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
		next.ServeHTTP(w, r)
	})
}

func (s *Server) user(h handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie(cookieName)
		if err != nil {
			failNotSignedIn(w)
			return
		}
		sess := s.sessions.Get(c.Value)
		if sess == nil {
			failNotSignedIn(w)
			return
		}
		// A directory that has been removed ends the sessions that were in it.
		if _, ok := s.store.View(sess.Dir); !ok {
			s.sessions.Delete(sess.ID)
			failNotSignedIn(w)
			return
		}
		h(s.scope(sess.Dir), w, r, sess)
	}
}

func (s *Server) admin(h handler) http.HandlerFunc {
	return s.user(func(s *Server, w http.ResponseWriter, r *http.Request, sess *session.Session) {
		if !sess.IsAdmin {
			fail(w, http.StatusForbidden, "administrator access required")
			return
		}
		h(s, w, r, sess)
	})
}

// serverAdmin is admin for the pages and calls that change the server itself rather than one directory: directories,
// backups, mail, certificates, the server's own configuration.
func (s *Server) serverAdmin(h handler) http.HandlerFunc {
	return s.admin(func(s *Server, w http.ResponseWriter, r *http.Request, sess *session.Session) {
		if !sess.IsServer() {
			fail(w, http.StatusForbidden, "server administrator access required")
			return
		}
		h(s, w, r, sess)
	})
}

// serverAdminFor is serverAdmin for the Server page's calls on a database: they work on the directory the person is
// signed in to, or on another one when they name it (?directory=<id>), so a server administrator can look after every
// directory's ACLs, indexes and features from one place.
func (s *Server) serverAdminFor(h handler) http.HandlerFunc {
	return s.serverAdmin(func(s *Server, w http.ResponseWriter, r *http.Request, sess *session.Session) {
		if id := strings.TrimSpace(r.URL.Query().Get("directory")); id != "" {
			if _, ok := s.store.View(id); !ok {
				fail(w, http.StatusBadRequest, "There is no such directory.")
				return
			}
			s = s.scope(id)
		}
		h(s, w, r, sess)
	})
}

// directoriesList is what the sign-in page needs to offer a choice. With one directory (every 2.x
// install) the list is empty and the page shows no picker. Only names are given, never suffixes.
func (s *Server) directoriesList(w http.ResponseWriter, _ *http.Request) {
	out := []map[string]string{}
	typed := false
	if list := s.store.Directories(); len(list) > 1 {
		if s.store.Get().HideDirectoryList {
			// Only that there is a choice is said; the page asks for the name to be typed.
			typed = true
		} else {
			for _, d := range list {
				out = append(out, map[string]string{"id": d.ID, "name": d.Name})
			}
		}
	}
	writeJSON(w, map[string]any{"directories": out, "typed": typed})
}

const loginFailed = "Incorrect username or password."

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	var in struct{ Username, Password, Directory string }
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.Username == "" || in.Password == "" {
		fail(w, http.StatusUnauthorized, loginFailed)
		return
	}
	in.Username = strings.TrimSpace(in.Username)

	if !s.store.Configured() {
		fail(w, http.StatusServiceUnavailable, "Dapper hasn't been set up yet. An administrator needs to finish setup first.")
		return
	}
	// Which directory? Nothing says (older clients, or only one directory) means the first. An unknown one
	// gets the same answer as a wrong password, so the sign-in page can't be used to probe for names.
	dirID, found := s.store.ResolveDirectory(in.Directory)
	if !found {
		audit(nil, "login.failed", in.Username, "ip", clientIP(r), "directory", "unknown")
		fail(w, http.StatusUnauthorized, loginFailed)
		return
	}
	sc := s.scope(dirID)
	// Failed attempts are counted per directory: the same name in another directory is another account.
	ipKey, userKey := "ip:"+clientIP(r), "user:"+dirID+":"+strings.ToLower(in.Username)
	if s.limit.blocked(ipKey, userKey) {
		auditIn(dirID, nil, "login.blocked", in.Username, "ip", clientIP(r))
		w.Header().Set("Retry-After", "600")
		fail(w, http.StatusTooManyRequests, "Too many failed sign-in attempts. Wait a few minutes and try again.")
		return
	}
	failed := func() {
		s.limit.fail(ipKey, userKey)
		auditIn(dirID, nil, "login.failed", in.Username, "ip", clientIP(r)) // the username typed, never the password
		fail(w, http.StatusUnauthorized, loginFailed)
	}

	// 1. Look up the user's DN and admin status with the service account.
	svc, err := ldapclient.Dial(s.server())
	if err != nil {
		log.Printf("login: %v", err)
		fail(w, http.StatusBadGateway, "The directory server is unavailable. Try again shortly.")
		return
	}
	defer svc.Close()
	if err := svc.Bind(sc.c().LDAP.BindDN, sc.c().LDAP.BindPassword); err != nil {
		log.Printf("login: service account bind failed: %v", err)
		fail(w, http.StatusBadGateway, "Dapper cannot reach the directory (service account problem). Contact your administrator.")
		return
	}
	dn, err := svc.FindUserDN(sc.c().Users.BaseDN, sc.c().Users.LoginAttributes, in.Username)
	if err != nil {
		if !errors.Is(err, ldapclient.ErrInvalidCredentials) {
			log.Printf("login: user lookup: %v", err)
		}
		failed()
		return
	}
	if sc.isSuspendedDN(dn) { // the suspended container may sit under the people container
		failed()
		return
	}
	isAdmin, isServer, err := s.accessOf(svc, sc, dirID, dn)
	if err != nil {
		log.Printf("login: admin group check: %v", err)
		fail(w, http.StatusBadGateway, "Could not determine your access level. Contact your administrator.")
		return
	}

	// 2. Verify the password by binding as the user on a fresh connection,
	// which is then kept for the session so the directory's ACLs apply.
	conn, err := ldapclient.Dial(s.server())
	if err != nil {
		fail(w, http.StatusBadGateway, "The directory server is unavailable. Try again shortly.")
		return
	}
	if err := conn.Bind(dn, in.Password); err != nil {
		conn.Close()
		if !errors.Is(err, ldapclient.ErrInvalidCredentials) {
			log.Printf("login: user bind: %v", err)
		}
		failed()
		return
	}

	s.limit.reset(ipKey, userKey)
	s.openSession(w, r, sc, dirID, dn, isAdmin, isServer, conn, "")
}

// accessOf says whether a person is an administrator of their directory and whether they are a server administrator:
// a directory administrator who is also in the designated group, in the directory that group belongs to. Only a
// failure to find out whether they are a directory administrator is an error.
func (s *Server) accessOf(svc *ldapclient.Client, sc *Server, dirID, dn string) (isAdmin, isServer bool, err error) {
	isAdmin, err = svc.IsMember(sc.c().Admin.GroupDN, dn)
	if err != nil || !isAdmin {
		return false, false, err
	}
	srvDir, srvGroup := s.store.ServerAdminGroup()
	if srvDir == dirID && srvGroup != "" {
		if strings.EqualFold(srvGroup, sc.c().Admin.GroupDN) {
			isServer = true
		} else if isServer, err = svc.IsMember(srvGroup, dn); err != nil {
			log.Printf("login: server administrators check: %v", err)
			isServer = false
		}
	}
	return isAdmin, isServer, nil
}

// openSession starts a session for a person who has proved who they are, sets the cookie and answers with who they
// are. conn is the connection bound as them, or nil when they signed in without a password (a passkey); nothing
// depends on it, because every action runs as the service account after Dapper's own checks. via names the way they
// signed in, for the activity record ("" for a password).
func (s *Server) openSession(w http.ResponseWriter, r *http.Request, sc *Server, dirID, dn string, isAdmin, isServer bool, conn *ldapclient.Client, via string) {
	sess := s.sessions.Create(dn, isAdmin, dirID, conn)
	sess.SetServer(isServer)
	if via == "" {
		audit(sess, "login", dn)
	} else {
		audit(sess, "login", dn, "via", via)
	}
	http.SetCookie(w, &http.Cookie{
		Name: cookieName, Value: sess.ID, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode,
		Secure:  s.secureCookie(r),
		Expires: time.Now().Add(sc.c().Session.MaxAge),
	})
	sc.me(w, r, sess)
}

func (s *Server) secureCookie(r *http.Request) bool {
	if s.c().Session.SecureCookie != nil {
		return *s.c().Session.SecureCookie
	}
	return r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https"
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(cookieName); err == nil {
		s.sessions.Delete(c.Value)
	}
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: "", Path: "/", MaxAge: -1, HttpOnly: true})
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) me(w http.ResponseWriter, _ *http.Request, sess *session.Session) {
	dir := map[string]string{"id": sess.Dir}
	for _, d := range s.store.Directories() {
		if d.ID == sess.Dir {
			dir["name"], dir["suffix"] = d.Name, d.Suffix
		}
	}
	out := map[string]any{
		"dn": sess.DN, "isAdmin": sess.IsAdmin, "serverAdmin": sess.IsServer(), "name": sess.DN, "directory": dir,
		"features": map[string]any{
			"directories":       len(s.store.Directories()),
			"groups":            s.groupsEnabled(),
			"suspendByMove":     s.c().Users.SuspendedBaseDN != "",
			"passwordMinLength": s.c().Password.MinLength,
			"unix":              s.c().Unix.Enabled,
			"email":             s.resetEnabled(),
			"sshKeys":           s.c().Unix.Enabled && s.c().Unix.SSHKeys,
			"homePattern":       s.c().Unix.HomePattern,
			"defaultShell":      s.c().Unix.DefaultShell,
		},
	}
	if e := s.ownEntry(sess); e != nil {
		for _, a := range []string{"displayName", "cn", "uid"} {
			if v := e.Attrs[a]; len(v) > 0 {
				out["name"] = v[0]
				break
			}
		}
	}
	writeJSON(w, out)
}

// ownEntry reads the signed-in person's own entry: as them when the session has a connection bound as them, else with
// the service account (a passkey sign-in has no password to bind with).
func (s *Server) ownEntry(sess *session.Session) *ldapclient.Entry {
	if sess.Conn != nil {
		if e, err := sess.Conn.Get(sess.DN); err == nil {
			return e
		}
		return nil
	}
	svc, err := s.svc()
	if err != nil {
		return nil
	}
	defer svc.Close()
	if e, err := svc.Get(sess.DN); err == nil {
		return e
	}
	return nil
}

// rootDN is the top of the directory tree shown in the Advanced browser: the
// users container's domain suffix (from its first dc= component), if any.
func (s *Server) rootDN() string { return suffixOf(s.c().Users.BaseDN) }

// The Advanced (raw LDAP) handlers run as the service account after the
// admin check, and every change is audited.

func (s *Server) children(w http.ResponseWriter, r *http.Request, _ *session.Session) {
	dn := r.URL.Query().Get("dn")
	if dn == "" {
		dn = s.rootDN()
	}
	if !s.inDirectory(dn) {
		outsideDirectory(w)
		return
	}
	var res []ldapclient.Entry
	if s.withSvc(w, func(c *ldapclient.Client) (err error) { res, err = c.Children(dn); return }) {
		writeJSON(w, res)
	}
}

func (s *Server) getEntry(w http.ResponseWriter, r *http.Request, _ *session.Session) {
	dn := r.URL.Query().Get("dn")
	if !s.inDirectory(dn) {
		outsideDirectory(w)
		return
	}
	var res *ldapclient.Entry
	if s.withSvc(w, func(c *ldapclient.Client) (err error) { res, err = c.Get(dn); return }) {
		writeJSON(w, res)
	}
}

func (s *Server) search(w http.ResponseWriter, r *http.Request, _ *session.Session) {
	q := r.URL.Query()
	base := q.Get("base")
	if base == "" {
		base = s.rootDN()
	}
	if !s.inDirectory(base) {
		outsideDirectory(w)
		return
	}
	var res []ldapclient.Entry
	if s.withSvc(w, func(c *ldapclient.Client) (err error) { res, err = c.Search(base, q.Get("filter"), 200); return }) {
		writeJSON(w, res)
	}
}

func (s *Server) addEntry(w http.ResponseWriter, r *http.Request, sess *session.Session) {
	var e ldapclient.Entry
	if err := json.NewDecoder(r.Body).Decode(&e); err != nil {
		fail(w, http.StatusBadRequest, "Invalid request.")
		return
	}
	if !s.inDirectory(e.DN) {
		outsideDirectory(w)
		return
	}
	if s.withSvc(w, func(c *ldapclient.Client) error { return c.Add(e) }) {
		audit(sess, "raw.add", e.DN)
		writeJSON(w, map[string]string{"dn": e.DN})
	}
}

func (s *Server) modifyEntry(w http.ResponseWriter, r *http.Request, sess *session.Session) {
	var ch []ldapclient.Change
	if err := json.NewDecoder(r.Body).Decode(&ch); err != nil {
		fail(w, http.StatusBadRequest, "Invalid request.")
		return
	}
	dn := r.URL.Query().Get("dn")
	if !s.inDirectory(dn) {
		outsideDirectory(w)
		return
	}
	if s.withSvc(w, func(c *ldapclient.Client) error { return c.Modify(dn, ch) }) {
		audit(sess, "raw.modify", dn)
		writeJSON(w, map[string]string{"status": "ok"})
	}
}

func (s *Server) deleteEntry(w http.ResponseWriter, r *http.Request, sess *session.Session) {
	dn := r.URL.Query().Get("dn")
	if !s.inDirectory(dn) {
		outsideDirectory(w)
		return
	}
	if s.withSvc(w, func(c *ldapclient.Client) error { return c.Delete(dn) }) {
		audit(sess, "raw.delete", dn)
		writeJSON(w, map[string]string{"status": "ok"})
	}
}

func reply(w http.ResponseWriter, v any, err error) {
	if err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, v)
}

func fail(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
}

// failNotSignedIn answers a request that has no live session. The "code" lets the web page tell this
// apart from other 401s (a wrong password, a wrong setup code) and send the person to the sign-in screen.
func failNotSignedIn(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusUnauthorized)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": "not signed in", "code": "session_ended"})
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func writeJSONStatus(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}
