package e2e

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/go-cmp/cmp"
	"github.com/impulseframework/impulse"
	"github.com/impulseframework/impulse/accesstypes"
	"github.com/impulseframework/impulse/auditlog"
	"github.com/impulseframework/impulse/httpio"
	"github.com/impulseframework/impulse/session"
	"github.com/impulseframework/impulse/session/azure"
	"github.com/impulseframework/impulse/session/google"
	"github.com/impulseframework/impulse/session/internal/workos"
	"github.com/impulseframework/impulse/session/mail"
	"github.com/impulseframework/impulse/session/sessioninfo"
	"github.com/impulseframework/impulse/session/sessionstorage"
	"github.com/impulseframework/impulse/session/signin"
)

// The password every seeded user has.
const seedPassword = "correct horse battery staple"

// The WorkOS client the fake accepts, and the connection its sign-ins come through.
const (
	workosClientID     = "client_test"
	lakesideConnection = "conn_lakeside"
	// lakesideOrganization is the WorkOS organization every login in these scenarios asks for.
	lakesideOrganization = "org_lakeside"
)

// hooks are an Auth app's account rules, sign-in policy, IdentityLinked hook and
// PendingHook, set per scenario. The resolvers and the policy run inside the sign-in's
// transactions, typed to the backend's transaction; resolveTx and policyTx, when set,
// receive it to write and read the application's own rows.
type hooks[Tx any] struct {
	mu sync.Mutex
	// rows reaches the application's own tables in a sign-in's transaction.
	rows appRows[Tx]
	// resolve decides a WorkOS identity that is not linked yet; resolveTx the same,
	// with the sign-in's transaction. Unset, every unlinked identity is rejected.
	resolve   func(identity *workos.Identity) *signin.Resolution
	resolveTx func(ctx context.Context, tx Tx, identity *workos.Identity) (*signin.Resolution, error)
	// resolveAzure and resolveGoogle decide those methods' unlinked identities.
	resolveAzure  func(identity *azure.Identity) *signin.Resolution
	resolveGoogle func(identity *google.Identity) *signin.Resolution
	// policy decides every sign-in; policyTx the same, with the sign-in's transaction.
	// Unset, every sign-in is allowed.
	policy   func(req *sessioninfo.NewSessionRequest) *signin.Decision
	policyTx func(ctx context.Context, tx Tx, req *sessioninfo.NewSessionRequest) (*signin.Decision, error)
	// pendingURL is where the PendingHook sends a pending sign-in; "" keeps the default.
	pendingURL string
	resolved   int
	linked     []impulse.UUID
	pendings   []*sessioninfo.PendingIdentity
	// established are the sessions the SignedInHook was told of.
	established []*session.SignedIn
}

func (h *hooks[Tx]) workOSResolver(ctx context.Context, tx Tx, identity *workos.Identity) (*signin.Resolution, error) {
	h.mu.Lock()
	defer h.mu.Unlock()

	h.resolved++
	switch {
	case h.resolveTx != nil:
		return h.resolveTx(ctx, tx, identity)
	case h.resolve == nil:
		return signin.Reject(""), nil
	}

	return h.resolve(identity), nil
}

func (h *hooks[Tx]) azureResolver(_ context.Context, _ Tx, identity *azure.Identity) (*signin.Resolution, error) {
	h.mu.Lock()
	defer h.mu.Unlock()

	h.resolved++
	if h.resolveAzure == nil {
		return signin.Reject(""), nil
	}

	return h.resolveAzure(identity), nil
}

func (h *hooks[Tx]) googleResolver(_ context.Context, _ Tx, identity *google.Identity) (*signin.Resolution, error) {
	h.mu.Lock()
	defer h.mu.Unlock()

	h.resolved++
	if h.resolveGoogle == nil {
		return signin.Reject(""), nil
	}

	return h.resolveGoogle(identity), nil
}

func (h *hooks[Tx]) signInPolicy(ctx context.Context, tx Tx, req *sessioninfo.NewSessionRequest) (*signin.Decision, error) {
	h.mu.Lock()
	defer h.mu.Unlock()

	switch {
	case h.policyTx != nil:
		return h.policyTx(ctx, tx, req)
	case h.policy == nil:
		return signin.Allow(), nil
	}

	return h.policy(req), nil
}

// sessionData resolves a new session's custom data in the transaction that inserts the
// session: the partner its user is a member of, "" when none.
func (h *hooks[Tx]) sessionData(ctx context.Context, tx Tx, req *sessioninfo.NewSessionRequest) (*appSessionData, error) {
	partner, _, err := h.rows.partnerOf(ctx, tx, req.UserID)
	if err != nil {
		return nil, err
	}

	return &appSessionData{Partner: partner}, nil
}

func (h *hooks[Tx]) pendingHook(_ context.Context, _ http.ResponseWriter, _ *http.Request, pending *sessioninfo.PendingIdentity) (string, error) {
	h.mu.Lock()
	defer h.mu.Unlock()

	h.pendings = append(h.pendings, pending)

	return h.pendingURL, nil
}

func (h *hooks[Tx]) identityLinked(_ context.Context, userID impulse.UUID, _ *sessioninfo.Identity) error {
	h.mu.Lock()
	defer h.mu.Unlock()

	h.linked = append(h.linked, userID)

	return nil
}

func (h *hooks[Tx]) signedIn(_ context.Context, signedIn *session.SignedIn) error {
	h.mu.Lock()
	defer h.mu.Unlock()

	h.established = append(h.established, signedIn)

	return nil
}

// signedInSessions are the session IDs the SignedInHook was told of so far.
func (h *hooks[Tx]) signedInSessions() []string {
	h.mu.Lock()
	defer h.mu.Unlock()

	ids := make([]string, 0, len(h.established))
	for _, s := range h.established {
		ids = append(ids, s.SessionID.String())
	}

	return ids
}

func (h *hooks[Tx]) set(fn func(h *hooks[Tx])) {
	h.mu.Lock()
	defer h.mu.Unlock()

	fn(h)
}

func (h *hooks[Tx]) counts() (resolved int, linked []impulse.UUID) {
	h.mu.Lock()
	defer h.mu.Unlock()

	return h.resolved, append([]impulse.UUID(nil), h.linked...)
}

// appSessionData is the application's custom session data: the partner the session's
// user is a member of, resolved in the sign-in's transaction. One struct serves both
// backends through its tags.
type appSessionData struct {
	Partner string `db:"Partner" spanner:"Partner"`
}

// appUserData is the application's custom user data, written with the user.
type appUserData struct {
	Locale string `db:"Locale" spanner:"Locale"`
}

// authApp is an application on one Auth session over a backend with the users, auth
// events, impersonation and custom data schema.
type authApp[Tx any] struct {
	db     appDB
	rows   appRows[Tx]
	server *httptest.Server
	api    *session.AuthAPI[appSessionData, appUserData, Tx]
	hooks  *hooks[Tx]
	// mail keeps what the Auth sent, for the scenarios that read a code out of it.
	mail *mail.Recorder
	// verified writes an address as a person's confirmed one, the store's own write.
	verified func(ctx context.Context, userID impulse.UUID, email string) error
	// setEmail writes a person's address as an administrator does, the store's own
	// write; nil takes the address off the account.
	setEmail func(ctx context.Context, userID impulse.UUID, email *string, record *auditlog.Record) error
	// signInAttempts reads a count the sign-in attempts table keeps, and
	// clearSignInAttempts clears one, the store's own calls.
	signInAttempts      func(ctx context.Context, name string) (*sessionstorage.SignInAttempts, error)
	clearSignInAttempts func(ctx context.Context, name string) error
}

// confirmedAddress writes email as the confirmed address of a seeded person. A person
// who comes through a directory that does not vouch for an address is held for a mailed
// code until their account holds a confirmed one, and the scenarios that are not about
// that start from a person who has confirmed theirs.
func (a *authApp[Tx]) confirmedAddress(ctx context.Context, t *testing.T, userID impulse.UUID, email string) {
	t.Helper()

	if err := a.verified(ctx, userID, email); err != nil {
		t.Fatalf("VerifyUserEmail(%q) error = %v", email, err)
	}
}

// confirmAddress answers the hold a person's first sign-in through a directory that
// does not vouch for an address meets: held is where the callback sent the browser,
// which must be the login page's step for the code, and the person answers the code
// mailed to address. It returns the page the completed sign-in goes on to.
func (a *authApp[Tx]) confirmAddress(ctx context.Context, b *browser, held *url.URL, address string) *url.URL {
	b.t.Helper()

	returnURL := held.Query().Get("returnUrl")
	assertRedirect(b.t, held, "/login", url.Values{"pending": {"mfa"}, "returnUrl": {returnURL}})
	b.expect(ctx, http.StatusUnauthorized, http.MethodGet, "/whoami", nil)
	a.answerAddressCode(ctx, b, address)

	return &url.URL{Path: returnURL}
}

// throughAddressHold answers the hold a directory's sign-in met, when to, where the
// callback sent the browser, is the login page's step for the code that confirms the
// person's address: the person answers the code mailed to the address in claims. It
// returns where the completed sign-in sent the browser, and to itself when the sign-in
// was not held, which is a refusal or a person whose address is confirmed already.
func (a *authApp[Tx]) throughAddressHold(ctx context.Context, b *browser, to *url.URL, claims map[string]any) *url.URL {
	b.t.Helper()

	if to.Path != "/login" || to.Query().Get("pending") != "mfa" {
		return to
	}
	address, _ := claims["email"].(string)

	return a.confirmAddress(ctx, b, to, address)
}

// answerAddressCode has the person held in b give address where their account holds
// none, and answer the code mailed to it.
func (a *authApp[Tx]) answerAddressCode(ctx context.Context, b *browser, address string) {
	b.t.Helper()

	if body := b.expect(ctx, http.StatusOK, http.MethodGet, "/pending", nil); !strings.Contains(string(body), `"factors":["email-code"]`) {
		b.t.Fatalf("pending status = %s, want the email code as the one factor the address is confirmed by", body)
	}
	if status, _ := b.do(ctx, http.MethodPost, "/pending/code/send", nil); status != http.StatusOK {
		b.expect(ctx, http.StatusOK, http.MethodPost, "/pending/email", map[string]string{"email": address})
	}
	if body := b.expect(ctx, http.StatusOK, http.MethodPost, "/pending/code/verify", map[string]any{"code": a.lastCode(b.t, address)}); !strings.Contains(string(body), `"mfaIsRequired":false`) {
		b.t.Fatalf("code verification = %s, want the sign-in completed", body)
	}
}

// withCustomData attaches the application's custom session and user data to store
// through the store's one configuration of each, typed to its transaction, the way an
// application does.
func withCustomData[Tx any](t *testing.T, store *sessionstorage.Auth[Tx], h *hooks[Tx]) *sessionstorage.Auth[Tx] {
	t.Helper()

	sessionData, err := sessionstorage.NewCustomSessionData("SessionCustomData", h.sessionData)
	if err != nil {
		t.Fatalf("sessionstorage.NewCustomSessionData() error = %v", err)
	}
	userData, err := sessionstorage.NewCustomUserData[appUserData]("UserCustomData")
	if err != nil {
		t.Fatalf("sessionstorage.NewCustomUserData() error = %v", err)
	}

	return store.WithCustomSessionData(sessionData).WithCustomUserData(userData)
}

// mountAuth mounts auth's shared routes, the way the README prescribes, plus the
// application's own MFA step, a /whoami that reports the validated session and a
// /session-data that reports its custom data.
func mountAuth[Tx any](r chi.Router, auth *session.Auth[appSessionData, appUserData, Tx], routes func(r chi.Router)) {
	api := auth.API()
	impersonations := declaredForAnyone()

	r.Use(auth.StartSession, auth.SetXSRFToken)
	r.Get("/authenticated", auth.Authenticated())
	r.Get("/sid", func(w http.ResponseWriter, r *http.Request) {
		_ = httpio.NewEncoder(w).Ok(map[string]string{"sessionId": sessioninfo.IDFromRequest(r).String()})
	})
	r.Get("/pending", auth.Pending().Status())
	routes(r)

	r.Group(func(r chi.Router) {
		r.Use(auth.ValidateXSRFToken)
		r.Post("/pending/confirm", auth.Pending().ConfirmWithPassword())
		r.Post("/pending/cancel", auth.Pending().Cancel())
		// The invitation a mailed link carries is opened here, so the sign-in that
		// follows carries it.
		r.Post("/invitation", auth.Invitation().Open())
		r.Post("/invitation/accept", auth.Invitation().Accept())
		// The pending handlers that send mail: the library's second factor, and the
		// code that confirms a person's address.
		r.Post("/pending/code/send", auth.Pending().SendCode())
		r.Post("/pending/code/verify", auth.Pending().VerifyCode())
		r.Post("/pending/email", auth.Pending().EnrollEmail())
		// The application's MFA step: here it accepts anything, which is what the
		// scenarios need; a real one checks a code first.
		r.Post("/mfa", func(w http.ResponseWriter, r *http.Request) {
			_, err := api.CompletePending(r.Context(), w, sessioninfo.AuthEvent{Method: "email-otp"})
			if waits := (*signin.PendingSignInError)(nil); errors.As(err, &waits) {
				// The sign-in waits again, for a step the login page takes.
				w.WriteHeader(http.StatusAccepted)

				return
			}
			if err != nil {
				_ = httpio.NewEncoder(w).ClientMessage(r.Context(), err)

				return
			}
			w.WriteHeader(http.StatusNoContent)
		})

		// The logout is reached by a user who must change their password, so it sits
		// outside ValidateSession, as the README prescribes.
		r.Post("/logout", auth.Logout())
		// A signed-in person forgets this browser as a trusted device of theirs; the
		// handler validates the session itself, as the password change does.
		r.Post("/forget-browser", auth.ForgetBrowser())
		// A signed-in person writes their own name; the handler validates the session
		// itself, as the password change does.
		r.Post("/name", auth.ChangeName())
		// A signed-in person's pages keep the look the person chose; the handler
		// validates the session itself, as the password change does.
		r.Post("/look", auth.ChangeLook())

		r.Group(func(r chi.Router) {
			r.Use(auth.ValidateSession)
			r.Get("/whoami", whoami)
			r.Get("/session-data", func(w http.ResponseWriter, r *http.Request) {
				data, err := api.CustomData(r.Context())
				if err != nil {
					_ = httpio.NewEncoder(w).ClientMessage(r.Context(), err)

					return
				}
				_ = httpio.NewEncoder(w).Ok(data)
			})
			r.Post("/impersonate", func(w http.ResponseWriter, r *http.Request) {
				var body struct {
					User string `json:"user"`
				}
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					http.Error(w, err.Error(), http.StatusBadRequest)

					return
				}
				// The body names the person as a page does, by username; a user principal
				// names them as the permission store does, by the id of their account.
				user, err := api.UserByUsername(r.Context(), body.User)
				if err != nil {
					_ = httpio.NewEncoder(w).ClientMessage(r.Context(), err)

					return
				}
				// The declaration makes the request: the actor is the validated session's
				// user, acting from that session.
				req, err := impersonations.Request(r.Context(), &session.ImpersonationAsk{Kind: kindFull, Principal: user.ID.String()}, anyoneMay)
				if err != nil {
					_ = httpio.NewEncoder(w).ClientMessage(r.Context(), err)

					return
				}
				_, err = api.StartImpersonatedSession(r.Context(), w, req)
				if err != nil {
					_ = httpio.NewEncoder(w).ClientMessage(r.Context(), err)

					return
				}
				w.WriteHeader(http.StatusNoContent)
			})
		})
	})
}

// sessionView is GET /whoami's answer: the validated session as the application sees
// it.
type sessionView struct {
	SessionID string   `json:"sessionId"`
	UserID    string   `json:"userId"`
	Username  string   `json:"username"`
	User      string   `json:"user"`
	Events    []string `json:"events"`
}

func whoami(w http.ResponseWriter, r *http.Request) {
	data, _ := r.Context().Value(sessioninfo.CtxSessionInfo).(*sessioninfo.SessionData)
	view := sessionView{
		SessionID: data.ID.String(),
		Username:  data.Username,
		User:      sessioninfo.UserFromRequest(r).ID.String(),
	}
	if data.UserID.Valid {
		view.UserID = data.UserID.String()
	}
	for _, e := range data.AuthEvents {
		view.Events = append(view.Events, strings.TrimSuffix(string(e.Method)+":"+e.Connection, ":"))
	}
	_ = httpio.NewEncoder(w).Ok(view)
}

// newPasswordWorkOSApp is an application with password and WorkOS sign-in on one Auth
// over be, the password method registered with passwordOptions.
func newPasswordWorkOSApp[Tx any](ctx context.Context, t *testing.T, be backend[Tx], fake *fakeWorkOS, passwordOptions ...session.PasswordOption) *authApp[Tx] {
	t.Helper()

	h := &hooks[Tx]{rows: be.rows}
	db, store := be.newStore(ctx, t)
	recorder := &mail.Recorder{}
	auth, err := session.NewAuth[appSessionData, appUserData](withCustomData(t, store, h), cookieKey, session.NoSuperAdministrators(),
		session.MailSettings{Sender: recorder, Application: "Lakeside", LoginURL: "https://app.example/login"},
		session.WithIdentityLinked(h.identityLinked), session.WithPendingHook(h.pendingHook))
	if err != nil {
		t.Fatalf("session.NewAuth() error = %v", err)
	}
	auth.SetSignInPolicy(h.signInPolicy)
	auth.SetSignedInHook(h.signedIn)
	password := session.PasswordSignIn(auth, passwordOptions...)
	sso := workos.SignIn(auth, "workos", h.workOSResolver, &workos.Config{APIKey: "sk_test", ClientID: workosClientID, RedirectURL: "https://app.example/sso/callback", BaseURL: fake.server.URL})

	r := chi.NewRouter()
	mountAuth(r, auth, func(r chi.Router) {
		r.Get("/sso/login", sso.Login())
		r.Get("/sso/callback", sso.Callback())
		r.With(auth.ValidateXSRFToken).Post("/login", password.Login())
		// The password change validates the session itself: outside ValidateSession,
		// behind the XSRF token, as the README prescribes.
		r.With(auth.ValidateXSRFToken).Post("/password", password.ChangeUserPassword())
		// The removal of a person's own password validates the session itself too, and
		// sits beside the change.
		r.With(auth.ValidateXSRFToken).Post("/password/remove", password.RemoveUserPassword())
		// The login page's list: the two methods at the paths above, the pending
		// routes mountAuth mounts and the password change route.
		r.Get("/methods", auth.Methods(&session.MethodList{
			Methods: []session.AdvertisedMethod{
				{Name: "password", Label: "Password", Path: "/login"},
				{Name: "workos", Label: "Single sign-on", Path: "/sso/login"},
			},
			Pending: session.PendingRoutes{
				Status: "/pending", Confirm: "/pending/confirm", Cancel: "/pending/cancel",
				SendCode: "/pending/code/send", VerifyCode: "/pending/code/verify", EnrollEmail: "/pending/email",
			},
			ChangePassword:   "/password",
			PasswordStrength: "/password/strength",
			RemovePassword:   "/password/remove",
		}))
	})

	server := httptest.NewTLSServer(r)
	t.Cleanup(server.Close)

	return &authApp[Tx]{
		db: db, rows: be.rows, server: server, api: auth.API(), hooks: h, mail: recorder, verified: store.VerifyUserEmail, setEmail: store.SetUserEmail,
		signInAttempts: store.SignInAttempts, clearSignInAttempts: store.ClearSignInAttempts,
	}
}

// browser is a user agent of an Auth app.
func (a *authApp[Tx]) browser(t *testing.T) *browser {
	t.Helper()

	return newBrowser(t, a.server)
}

// seed creates a user with seedPassword.
func (a *authApp[Tx]) seed(ctx context.Context, t *testing.T, username string) impulse.UUID {
	t.Helper()

	pw := seedPassword
	id, err := a.api.CreateSessionUser(ctx, &session.CreateUserRequest{Username: username, Password: &pw})
	if err != nil {
		t.Fatalf("CreateSessionUser(%q) error = %v", username, err)
	}

	return id
}

// provisionMember is a account rule that provisions every unlinked identity under its
// email for the lakeside partner, and records the membership in the application's own
// table in OnProvisioned, in the sign-in's transaction.
func (a *authApp[Tx]) provisionMember(_ context.Context, tx Tx, identity *workos.Identity) (*signin.Resolution, error) {
	return signin.Provision(&signin.NewUser{Username: identity.Email}, func(ctx context.Context, userID impulse.UUID) error {
		return a.rows.addMember(ctx, tx, userID, "lakeside")
	}, signin.Tenant("lakeside")), nil
}

// fakeWorkOS is the WorkOS code exchange: POST /sso/token answers the profile issued for
// the code, once, to the configured client.
type fakeWorkOS struct {
	server   *httptest.Server
	mu       sync.Mutex
	profiles map[string]map[string]any
}

func newFakeWorkOS(t *testing.T) *fakeWorkOS {
	t.Helper()

	f := &fakeWorkOS{profiles: map[string]map[string]any{}}
	f.server = httptest.NewServer(http.HandlerFunc(f.token))
	t.Cleanup(f.server.Close)

	return f
}

func (f *fakeWorkOS) token(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ClientID     string `json:"client_id"`
		ClientSecret string `json:"client_secret"`
		GrantType    string `json:"grant_type"`
		Code         string `json:"code"`
	}
	if r.Method != http.MethodPost || r.URL.Path != "/sso/token" || r.Header.Get("Content-Type") != "application/json" {
		http.Error(w, "not found", http.StatusNotFound)

		return
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.ClientID != workosClientID || body.ClientSecret != "sk_test" || body.GrantType != "authorization_code" {
		http.Error(w, `{"error":"invalid_client"}`, http.StatusUnauthorized)

		return
	}

	f.mu.Lock()
	profile, ok := f.profiles[body.Code]
	delete(f.profiles, body.Code)
	f.mu.Unlock()
	if !ok {
		http.Error(w, `{"error":"invalid_grant"}`, http.StatusBadRequest)

		return
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "at", "profile": profile})
}

// issue registers a profile of the Lakeside connection for a new code and returns the
// code.
func (f *fakeWorkOS) issue(idpID, email string) string {
	return f.issueFrom(lakesideConnection, idpID, email)
}

// issueFrom registers a profile of connection, in the Lakeside organization, for a new
// code and returns the code: what another organisation's identity provider would
// assert, email included.
func (f *fakeWorkOS) issueFrom(connection, idpID, email string) string {
	return f.issueAt(connection, lakesideOrganization, idpID, email)
}

// issueAt registers a profile of connection in organization for a new code and returns
// the code.
func (f *fakeWorkOS) issueAt(connection, organization, idpID, email string) string {
	f.mu.Lock()
	defer f.mu.Unlock()

	code := "code_" + impulse.Must(impulse.NewUUID()).String()
	f.profiles[code] = map[string]any{
		"id": "prof_" + idpID, "idp_id": idpID, "connection_id": connection, "connection_type": "GenericSAML",
		"organization_id": organization, "email": email, "first_name": "Pat", "last_name": "Lee",
		"raw_attributes": map[string]any{"eduPersonPrincipalName": email},
	}

	return code
}

// prime gets the browser its anonymous session and XSRF token, as a page load would.
func (b *browser) prime(ctx context.Context) {
	b.t.Helper()
	b.expect(ctx, http.StatusOK, http.MethodGet, "/authenticated", nil)
}

// location sends GET path and returns the redirect target, failing unless it is a 302.
func (b *browser) location(ctx context.Context, path string) *url.URL {
	b.t.Helper()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, b.base.String()+path, http.NoBody)
	if err != nil {
		b.t.Fatalf("http.NewRequestWithContext() error = %v", err)
	}
	resp, err := b.client.Do(req)
	if err != nil {
		b.t.Fatalf("GET %s error = %v", path, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		b.t.Fatalf("GET %s = %d, want 302", path, resp.StatusCode)
	}
	loc, err := resp.Location()
	if err != nil {
		b.t.Fatalf("resp.Location() error = %v", err)
	}

	return loc
}

// cookieNames are the names of the cookies b holds for path.
func (b *browser) cookieNames(path string) []string {
	var names []string
	for _, c := range b.client.Jar.Cookies(b.base.ResolveReference(&url.URL{Path: path})) {
		names = append(names, c.Name)
	}

	return names
}

// workOSSignIn runs a WorkOS round trip for the upstream identity idpID of the Lakeside
// connection and returns where the callback sent the browser.
func (b *browser) workOSSignIn(ctx context.Context, idp *fakeWorkOS, returnURL, idpID, email string) *url.URL {
	b.t.Helper()

	return b.workOSSignInFrom(ctx, idp, returnURL, lakesideConnection, idpID, email)
}

// workOSSignInFrom runs a WorkOS round trip for the upstream identity idpID that
// connection asserts, and returns where the callback sent the browser.
func (b *browser) workOSSignInFrom(ctx context.Context, idp *fakeWorkOS, returnURL, connection, idpID, email string) *url.URL {
	b.t.Helper()

	return b.workOSSignInAt(ctx, idp, returnURL, connection, lakesideOrganization, idpID, email)
}

// workOSSignInAt runs a WorkOS round trip that asks for the Lakeside organization and
// gets back a profile of connection in organization, and returns where the callback
// sent the browser.
func (b *browser) workOSSignInAt(ctx context.Context, idp *fakeWorkOS, returnURL, connection, organization, idpID, email string) *url.URL {
	b.t.Helper()

	authorize := b.location(ctx, "/sso/login?organization="+lakesideOrganization+"&returnUrl="+url.QueryEscape(returnURL))
	q := authorize.Query()
	if authorize.Path != "/sso/authorize" || q.Get("organization") != lakesideOrganization || q.Get("client_id") != workosClientID || q.Get("state") == "" {
		b.t.Fatalf("authorization URL = %s, want /sso/authorize for %s with a state", authorize, lakesideOrganization)
	}

	code := idp.issueAt(connection, organization, idpID, email)

	return b.location(ctx, "/sso/callback?code="+url.QueryEscape(code)+"&state="+url.QueryEscape(q.Get("state")))
}

func (b *browser) view(ctx context.Context) *sessionView {
	b.t.Helper()

	v := &sessionView{}
	if err := json.Unmarshal(b.expect(ctx, http.StatusOK, http.MethodGet, "/whoami", nil), v); err != nil {
		b.t.Fatalf("json.Unmarshal() error = %v", err)
	}

	return v
}

// sessionData reads the validated session's custom data.
func (b *browser) sessionData(ctx context.Context) *appSessionData {
	b.t.Helper()

	data := &appSessionData{}
	if err := json.Unmarshal(b.expect(ctx, http.StatusOK, http.MethodGet, "/session-data", nil), data); err != nil {
		b.t.Fatalf("json.Unmarshal() error = %v", err)
	}

	return data
}

func (b *browser) sessionID(ctx context.Context) string {
	b.t.Helper()

	var body struct {
		SessionID string `json:"sessionId"`
	}
	if err := json.Unmarshal(b.expect(ctx, http.StatusOK, http.MethodGet, "/sid", nil), &body); err != nil {
		b.t.Fatalf("json.Unmarshal() error = %v", err)
	}

	return body.SessionID
}

// passwordChangeRequired decodes GET /authenticated: whether a session is reported and
// whether its user must change their password.
func (b *browser) passwordChangeRequired(ctx context.Context) (authenticated, required bool) {
	b.t.Helper()

	var body struct {
		Authenticated          bool `json:"authenticated"`
		PasswordChangeRequired bool `json:"passwordChangeRequired"`
	}
	if err := json.Unmarshal(b.expect(ctx, http.StatusOK, http.MethodGet, "/authenticated", nil), &body); err != nil {
		b.t.Fatalf("json.Unmarshal() error = %v", err)
	}

	return body.Authenticated, body.PasswordChangeRequired
}

// passwordLogin signs pat@lakeside.edu in with password.
func (b *browser) passwordLogin(ctx context.Context, password string) (status int, mfaIsRequired bool) {
	b.t.Helper()

	status, body := b.do(ctx, http.MethodPost, "/login", map[string]string{"username": "pat@lakeside.edu", "password": password})
	var answer struct {
		MFAIsRequired bool `json:"mfaIsRequired"`
	}
	_ = json.Unmarshal(body, &answer)

	return status, answer.MFAIsRequired
}

func assertEventsSeen(t *testing.T, v *sessionView, want ...string) {
	t.Helper()

	if strings.Join(v.Events, ",") != strings.Join(want, ",") {
		t.Errorf("session auth events = %v, want %v", v.Events, want)
	}
}

func assertRedirect(t *testing.T, got *url.URL, wantPath string, wantQuery url.Values) {
	t.Helper()

	if got.Path != wantPath || got.Query().Encode() != wantQuery.Encode() {
		t.Errorf("redirect = %s, want %s?%s", got, wantPath, wantQuery.Encode())
	}
}

// TestAuthSeams_PasswordAndWorkOS runs the password and WorkOS scenarios on each
// backend: the hooks an application gives the Auth are typed to that backend's
// transaction, and run inside the sign-in's.
func TestAuthSeams_PasswordAndWorkOS(t *testing.T) {
	t.Parallel()

	t.Run(postgresBackend.name, func(t *testing.T) {
		t.Parallel()
		runPasswordWorkOSSeams(t, postgresBackend)
	})
	t.Run(spannerBackend.name, func(t *testing.T) {
		t.Parallel()
		runPasswordWorkOSSeams(t, spannerBackend)
	})
}

func runPasswordWorkOSSeams[Tx any](t *testing.T, be backend[Tx]) {
	tests := []struct {
		name string
		run  func(ctx context.Context, t *testing.T, a *authApp[Tx], idp *fakeWorkOS)
		// password are the options the scenario's password method is registered with.
		password []session.PasswordOption
	}{
		{
			name: "a password sign-in establishes a session under a new ID that belongs to the user and records the password method",
			run:  seamPasswordSignIn[Tx],
		},
		{
			name: "the login page is told the registered methods it offers and the pending routes, with no session and no token",
			run:  seamMethodsList[Tx],
		},
		{
			name: "a first WorkOS sign-in provisions the user the resolver names; the next signs in through the link without the resolver",
			run:  seamWorkOSProvisionThenLink[Tx],
		},
		{
			name: "a first WorkOS sign-in provisions the user, and a policy that reads the rows OnProvisioned wrote in the same transaction signs it in",
			run:  seamWorkOSProvisionPolicyReadsRows[Tx],
		},
		{
			name: "a WorkOS sign-in the resolver rejects keeps the resolver's record of the attempt",
			run:  seamWorkOSRejectedKeepsAttempt[Tx],
		},
		{
			name: "a provisioning sign-in held for MFA names the new user to the pending hook, which sends the browser to the application's MFA page",
			run:  seamWorkOSProvisionHeldForMFA[Tx],
		},
		{
			name: "a WorkOS identity for a user with a password waits for that password, then links, reports the link and signs in",
			run:  seamWorkOSConfirmWithPassword[Tx],
		},
		{
			name: "an untrusted link of another connection's identity to a password-less user is refused with identity_rejected, and a trusted one links",
			run:  seamWorkOSCrossConnectionLink[Tx],
		},
		{
			name: "a WorkOS profile from another organization than the login requested is refused with organization_mismatch before any user is resolved",
			run:  seamWorkOSOrganizationMismatch[Tx],
		},
		{
			name: "a policy that requires MFA holds the password sign-in, and the application's MFA step completes it under a new session ID",
			run:  seamPasswordMFA[Tx],
		},
		{
			name: "a confirmed link the policy still holds for MFA stays pending, now for MFA",
			run:  seamConfirmThenMFA[Tx],
		},
		{
			name: "a policy that requires the email code holds the password sign-in; the code mailed to the user's address completes it, a wrong code counts, a remembered browser skips the factor next time until the reset, and a copied cookie completes nothing",
			run:  seamEmailCode[Tx],
		},
		{
			name: "two people remembered on one browser switch between their accounts without the code, a third person's held sign-in forgets neither, and one forgetting the browser leaves the other remembered",
			run:  seamTrustedDevicePerUser[Tx],
		},
		{
			name: "a user without an address gives one at the step: the code goes there, and the address is written on the user verified as the session starts",
			run:  seamEmailCodeEnrollment[Tx],
		},
		{
			name: "a code mailed to an address an administrator then takes off the account is dead: nothing is written back, and the code for the address the person then gives at the step writes it",
			run:  seamEmailCodeAddressTakenOff[Tx],
		},
		{
			name: "an address typed at the step takes twenty-five wrong codes and no more, whichever account types it: two accounts' wrong codes for one address are counted together, the twenty-fifth is answered address_spent, the right code that stands for it is not compared, and no code is mailed to it from the step any more, while another address is",
			run:  seamTypedAddressSpent[Tx],
		},
		{
			name: "a right code within an address's twenty-five signs in, writes the address and starts its count again: taken off the account by an administrator and typed again, the address takes wrong codes afresh",
			run:  seamTypedAddressRightCodeWithinBudget[Tx],
		},
		{
			name: "the code mailed to the address an account holds takes twenty-five wrong codes and no more: two sign-ins' wrong codes are counted together, the twenty-fifth is answered codes_spent, the right code and a new code are refused after it, and the account takes codes again once the count's row is cleared",
			run:  seamOwnCodeSpent[Tx],
		},
		{
			name: "a right code within an account's twenty-five signs in and starts the count again",
			run:  seamOwnCodeCountStartsAgain[Tx],
		},
		{
			name: "two accounts whose addresses read alike have a count each: the twenty-five wrong codes of one leave the other mailed its code and signed in by it, and the other's right code leaves the first spent",
			run:  seamOwnCodeCountIsTheAccounts[Tx],
		},
		{
			name: "five wrong codes kill the code sent, a new one is sent in its place, an address sent five codes it did not use is refused a sixth with too_many_emails, and a code is refused where the policy accepts another factor",
			run:  seamEmailCodeLimits[Tx],
		},
		{
			name: "a dozen wrong codes entered at once each take an attempt, four told the code is wrong and the rest that none stands; a dozen copies of the right code entered at once sign one browser in",
			run:  seamEmailCodeGuessesAtOnce[Tx],
		},
		{
			name: "a dozen codes asked for at once for one sign-in: five are mailed, the address's limit, and the rest are refused with too_many_emails; one of the five signs the person in",
			run:  seamEmailCodesAskedAtOnce[Tx],
		},
		{
			name: "a dozen codes recorded at once for one sign-in, each mailed to another address: one stands, so five wrong guesses end it and no code mailed is left to be guessed at",
			run:  seamEmailCodesRecordedAtOnce[Tx],
		},
		{
			name: "a person who signs in with each code sent is mailed one every time: a used code resets the address's mail count",
			run:  seamEmailCodeUsedResetsLimit[Tx],
		},
		{
			name: "a refused WorkOS sign-in returns to the login page with its code only and leaves no session or pending identity",
			run:  seamWorkOSRefused[Tx],
		},
		{
			name: "the WorkOS login refuses a returnUrl that leaves the application, and a login without an organization",
			run:  seamWorkOSLoginGuards[Tx],
		},
		{
			name: "a WorkOS callback that does not match the login this browser started is refused",
			run:  seamWorkOSCallbackBinding[Tx],
		},
		{
			name: "a disabled user's session is refused on its next request, and a user-principal impersonation belongs to the impersonated user",
			run:  seamDisabledAndImpersonation[Tx],
		},
		{
			name: "a user who must change their password reaches the session read, the logout and the password change, and nothing else, until the change",
			run:  seamForcedPasswordChange[Tx],
		},
		{
			name:     "a person with a directory link removes their password: it no longer signs them in, the link does, their sessions stand and the name's failed attempts start over; a person with no link keeps it",
			run:      seamPasswordRemoval[Tx],
			password: []session.PasswordOption{session.AttemptLimit(2, time.Minute, lockForCases)},
		},
		{
			name: "a password sign-in held for the email code completes only while the password it proved is the person's: after their own change, a password set on another proof or a removal the right code is refused as a wrong password is",
			run:  seamHeldSignInRestsOnItsPassword[Tx],
		},
		{
			name: "the store's one custom session data configuration resolves each session's row in the sign-in's transaction, and custom user data is written with the user and read on demand",
			run:  seamCustomData[Tx],
		},
		{
			name:     "failed password attempts on a name are limited: the attempt past the limit is refused with 429 and the wait from any browser, known or unknown name alike, the lock passes, and a matching password resets the count",
			run:      seamPasswordAttemptLimit[Tx],
			password: []session.PasswordOption{session.AttemptLimit(2, time.Minute, lockForCases)},
		},
		{
			name:     "a dozen wrong passwords for one name entered at once each ask for an attempt: three are compared, the limit, and the rest are refused unjudged; a dozen copies of the right password entered at once sign the person in",
			run:      seamPasswordGuessesAtOnce[Tx],
			password: []session.PasswordOption{session.AttemptLimit(3, time.Minute, lockForCases)},
		},
		{
			name: "the after-sign-in hook is told of every session a sign-in establishes, once, and of no refused or held sign-in",
			run:  seamSignedInHook[Tx],
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ctx := t.Context()

			idp := newFakeWorkOS(t)
			tt.run(ctx, t, newPasswordWorkOSApp(ctx, t, be, idp, tt.password...), idp)
		})
	}
}

func seamPasswordSignIn[Tx any](ctx context.Context, t *testing.T, a *authApp[Tx], _ *fakeWorkOS) {
	t.Helper()

	pat := a.seed(ctx, t, "pat@lakeside.edu")
	b := a.browser(t)
	b.prime(ctx)
	anonymous := b.sessionID(ctx)

	if status, mfa := b.passwordLogin(ctx, seedPassword); status != http.StatusOK || mfa {
		t.Fatalf("password login = %d (mfaIsRequired %v), want 200 without MFA", status, mfa)
	}
	v := b.view(ctx)
	if v.UserID != pat.String() || v.User != pat.String() || v.SessionID == anonymous {
		t.Errorf("session = %+v, want user %s under a session ID other than %s", v, pat, anonymous)
	}
	assertEventsSeen(t, v, "password")

	if status, _ := b.passwordLogin(ctx, "wrong"); status != http.StatusUnauthorized {
		t.Errorf("password login with a wrong password = %d, want 401", status)
	}
}

func seamMethodsList[Tx any](ctx context.Context, t *testing.T, a *authApp[Tx], _ *fakeWorkOS) {
	t.Helper()

	// A fresh browser: no session, no XSRF handshake.
	var got map[string]any
	if err := json.Unmarshal(a.browser(t).expect(ctx, http.StatusOK, http.MethodGet, "/methods", nil), &got); err != nil {
		t.Fatalf("json.Unmarshal() error = %v", err)
	}
	want := map[string]any{
		"methods": []any{
			map[string]any{"name": "password", "method": "password", "kind": "password", "label": "Password", "path": "/login"},
			map[string]any{"name": "workos", "method": "workos", "kind": "redirect", "label": "Single sign-on", "path": "/sso/login"},
		},
		"pending": map[string]any{
			"status": "/pending", "confirm": "/pending/confirm", "cancel": "/pending/cancel",
			"sendCode": "/pending/code/send", "verifyCode": "/pending/code/verify", "enrollEmail": "/pending/email",
		},
		"changePassword":   "/password",
		"removePassword":   "/password/remove",
		"passwordStrength": "/password/strength",
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("GET /methods mismatch (-want +got):\n%s", diff)
	}
}

// seamForcedPasswordChange: an administrator requires a new password of pat, which the
// application writes as the change mark. Signed in, pat reaches the session read, which reports the mark, the password
// change and the logout, and nothing else: a protected route answers 403 with
// password_change_required. The change clears the mark and continues in a new session
// that opens the application.
func seamForcedPasswordChange[Tx any](ctx context.Context, t *testing.T, a *authApp[Tx], _ *fakeWorkOS) {
	t.Helper()

	temporary := seedPassword
	pat, err := a.api.CreateSessionUser(ctx, &session.CreateUserRequest{Username: "pat@lakeside.edu", Password: &temporary})
	if err != nil {
		t.Fatalf("CreateSessionUser() error = %v", err)
	}
	// An administrator requires a new password of pat: the application's own write.
	a.db.requirePasswordChange(ctx, t, pat)
	if user, err := a.api.User(ctx, pat); err != nil || !user.PasswordChangeRequired || user.LastSignInAt != nil {
		t.Fatalf("User() = %+v, %v; want the mark and no sign-in", user, err)
	}

	b := a.browser(t)
	b.prime(ctx)
	if status, mfa := b.passwordLogin(ctx, temporary); status != http.StatusOK || mfa {
		t.Fatalf("password login = %d (mfaIsRequired %v), want 200 without MFA", status, mfa)
	}
	marked := b.sessionID(ctx)
	if authenticated, required := b.passwordChangeRequired(ctx); !authenticated || !required {
		t.Errorf("GET /authenticated = (%v, %v), want the authenticated user with passwordChangeRequired", authenticated, required)
	}
	if user, err := a.api.User(ctx, pat); err != nil || user.LastSignInAt == nil {
		t.Errorf("User() after the sign-in = %+v, %v; want a last sign-in", user, err)
	}

	// Everything else is refused with the code, until the change.
	status, body := b.do(ctx, http.MethodGet, "/whoami", nil)
	var refusal struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal(body, &refusal); status != http.StatusForbidden || err != nil || refusal.Code != string(sessioninfo.RefusedPasswordChangeRequired) {
		t.Errorf("GET /whoami under the mark = %d %s, want 403 with code %s", status, body, sessioninfo.RefusedPasswordChangeRequired)
	}
	b.expect(ctx, http.StatusBadRequest, http.MethodPost, "/password", map[string]string{"oldPassword": "wrong", "newPassword": "chosen-with-care-1"})
	b.expect(ctx, http.StatusBadRequest, http.MethodPost, "/password", map[string]string{"oldPassword": temporary, "newPassword": temporary})
	b.expect(ctx, http.StatusForbidden, http.MethodGet, "/whoami", nil)

	// The logout is reached under the mark: another tab of the same session signs out.
	tab := b.clone()
	tab.expect(ctx, http.StatusOK, http.MethodPost, "/logout", nil)
	if authenticated, _ := tab.passwordChangeRequired(ctx); authenticated {
		t.Error("GET /authenticated after the logout reports a session")
	}

	// The change clears the mark and continues in a new session that opens the application.
	b.prime(ctx)
	b.passwordLogin(ctx, temporary)
	b.expect(ctx, http.StatusOK, http.MethodPost, "/password", map[string]string{"oldPassword": temporary, "newPassword": "chosen-with-care-1"})
	if authenticated, required := b.passwordChangeRequired(ctx); !authenticated || required {
		t.Errorf("GET /authenticated after the change = (%v, %v), want the authenticated user without the mark", authenticated, required)
	}
	v := b.view(ctx)
	if v.UserID != pat.String() || v.SessionID == marked {
		t.Errorf("session after the change = %+v, want pat under a session ID other than %s", v, marked)
	}
	if user, err := a.api.User(ctx, pat); err != nil || user.PasswordChangeRequired || user.LastSignInAt == nil {
		t.Errorf("User() after the change = %+v, %v; want no mark and a last sign-in", user, err)
	}
}

func seamWorkOSProvisionThenLink[Tx any](ctx context.Context, t *testing.T, a *authApp[Tx], idp *fakeWorkOS) {
	t.Helper()

	a.hooks.set(func(h *hooks[Tx]) {
		h.resolve = func(identity *workos.Identity) *signin.Resolution {
			return signin.Provision(&signin.NewUser{Username: identity.Email}, nil, signin.Tenant("lakeside"))
		}
	})

	b := a.browser(t)
	b.prime(ctx)
	assertRedirect(t, a.confirmAddress(ctx, b, b.workOSSignIn(ctx, idp, "/dashboard", "idp_sam", "sam@lakeside.edu"), "sam@lakeside.edu"), "/dashboard", url.Values{})
	first := b.view(ctx)
	if first.Username != "sam@lakeside.edu" || first.UserID == "" {
		t.Fatalf("session = %+v, want the provisioned user sam@lakeside.edu", first)
	}
	// The session records the sign-in's own event and the code that confirmed the
	// address of a person the directory does not vouch for the address of.
	assertEventsSeen(t, first, "workos:"+lakesideConnection, "email-code")

	other := a.browser(t)
	other.prime(ctx)
	assertRedirect(t, other.workOSSignIn(ctx, idp, "", "idp_sam", "sam@lakeside.edu"), "/", url.Values{})
	if second := other.view(ctx); second.UserID != first.UserID {
		t.Errorf("second sign-in user = %s, want %s", second.UserID, first.UserID)
	}

	resolved, linked := a.hooks.counts()
	if resolved != 1 {
		t.Errorf("account rule ran %d times, want once: a linked identity never reaches it", resolved)
	}
	if len(linked) != 1 || linked[0].String() != first.UserID {
		t.Errorf("IdentityLinked reports = %v, want one for %s", linked, first.UserID)
	}
}

func seamWorkOSProvisionPolicyReadsRows[Tx any](ctx context.Context, t *testing.T, a *authApp[Tx], idp *fakeWorkOS) {
	t.Helper()

	var sources []sessioninfo.UserSource
	a.hooks.set(func(h *hooks[Tx]) {
		h.resolveTx = a.provisionMember
		// The policy reads the membership the resolver wrote, as an application's
		// "members of a partner may sign in" rule does, and refuses what it cannot see.
		h.policyTx = func(ctx context.Context, tx Tx, req *sessioninfo.NewSessionRequest) (*signin.Decision, error) {
			sources = append(sources, req.User.Source)
			partner, found, err := a.rows.partnerOf(ctx, tx, req.UserID)
			switch {
			case err != nil:
				return nil, err
			case !found:
				return signin.Deny("not_a_member"), nil
			case partner != req.User.Tenant:
				return signin.Deny("wrong_partner"), nil
			}

			return signin.Allow(), nil
		}
	})

	b := a.browser(t)
	b.prime(ctx)
	assertRedirect(t, a.confirmAddress(ctx, b, b.workOSSignIn(ctx, idp, "/dashboard", "idp_sam", "sam@lakeside.edu"), "sam@lakeside.edu"), "/dashboard", url.Values{})
	first := b.view(ctx)
	if first.Username != "sam@lakeside.edu" || first.UserID == "" {
		t.Fatalf("session = %+v, want the provisioned user sam@lakeside.edu", first)
	}

	other := a.browser(t)
	other.prime(ctx)
	assertRedirect(t, other.workOSSignIn(ctx, idp, "/dashboard", "idp_sam", "sam@lakeside.edu"), "/dashboard", url.Values{})
	if second := other.view(ctx); second.UserID != first.UserID {
		t.Errorf("second sign-in user = %s, want %s", second.UserID, first.UserID)
	}

	var seen []sessioninfo.UserSource
	a.hooks.set(func(*hooks[Tx]) { seen = append(seen, sources...) })
	// The first sign-in asks the policy twice: when the account is made, and again when
	// the code that confirms the person's address completes it, through the link by then.
	if want := []sessioninfo.UserSource{sessioninfo.UserProvisioned, sessioninfo.UserExistingLink, sessioninfo.UserExistingLink}; !slices.Equal(seen, want) {
		t.Errorf("the policy saw users %v, want %v", seen, want)
	}
	if _, linked := a.hooks.counts(); len(linked) != 1 || linked[0].String() != first.UserID {
		t.Errorf("IdentityLinked reports = %v, want one for %s", linked, first.UserID)
	}
}

func seamWorkOSRejectedKeepsAttempt[Tx any](ctx context.Context, t *testing.T, a *authApp[Tx], idp *fakeWorkOS) {
	t.Helper()

	a.hooks.set(func(h *hooks[Tx]) {
		h.resolveTx = func(ctx context.Context, tx Tx, identity *workos.Identity) (*signin.Resolution, error) {
			if err := a.rows.recordAttempt(ctx, tx, identity.IDPID, "refused: no invite"); err != nil {
				return nil, err
			}

			return signin.Reject("not_invited"), nil
		}
	})

	b := a.browser(t)
	b.prime(ctx)
	assertRedirect(t, b.workOSSignIn(ctx, idp, "/dashboard", "idp_x", "x@lakeside.edu"), "/login", url.Values{"code": {"not_invited"}})
	b.expect(ctx, http.StatusUnauthorized, http.MethodGet, "/whoami", nil)

	if got := a.db.attemptOutcome(ctx, t, "idp_x"); got != "refused: no invite" {
		t.Errorf("the resolver's record of the refused attempt = %q, want it committed", got)
	}
}

func seamWorkOSProvisionHeldForMFA[Tx any](ctx context.Context, t *testing.T, a *authApp[Tx], idp *fakeWorkOS) {
	t.Helper()

	a.hooks.set(func(h *hooks[Tx]) {
		h.resolveTx = a.provisionMember
		h.policy = func(*sessioninfo.NewSessionRequest) *signin.Decision {
			return signin.RequireMFA()
		}
		h.pendingURL = "/app/mfa"
	})

	b := a.browser(t)
	b.prime(ctx)
	anonymous := b.sessionID(ctx)
	assertRedirect(t, b.workOSSignIn(ctx, idp, "/dashboard", "idp_sam", "sam@lakeside.edu"), "/app/mfa", url.Values{})
	b.expect(ctx, http.StatusUnauthorized, http.MethodGet, "/whoami", nil)

	var pending *sessioninfo.PendingIdentity
	a.hooks.set(func(h *hooks[Tx]) {
		if len(h.pendings) == 1 {
			pending = h.pendings[0]
		}
	})
	if pending == nil || pending.Reason != sessioninfo.PendingMFA || !pending.UserID.Valid || pending.Identity.Email != "sam@lakeside.edu" || pending.ReturnURL != "/dashboard" {
		t.Fatalf("pending hook received %+v, want one MFA wait naming the provisioned user, its email and the return path", pending)
	}
	if got := a.db.username(ctx, t, pending.UserID.UUID); got != "sam@lakeside.edu" {
		t.Errorf("the pending user = %q, want sam@lakeside.edu committed, so the application can send its code", got)
	}

	// The application's own factor passes, and the directory still vouches for no
	// address: the sign-in waits once more, for the code mailed to the address the
	// person gives, whatever the policy asked for.
	b.expect(ctx, http.StatusAccepted, http.MethodPost, "/mfa", nil)
	b.expect(ctx, http.StatusUnauthorized, http.MethodGet, "/whoami", nil)
	a.answerAddressCode(ctx, b, "sam@lakeside.edu")
	v := b.view(ctx)
	if v.UserID != pending.UserID.String() || v.SessionID == anonymous {
		t.Errorf("session = %+v, want user %s under a session ID other than %s", v, pending.UserID.UUID, anonymous)
	}
	assertEventsSeen(t, v, "workos:"+lakesideConnection, "email-otp", "email-code")
	if _, linked := a.hooks.counts(); len(linked) != 1 || linked[0] != pending.UserID.UUID {
		t.Errorf("IdentityLinked reports = %v, want one for %s", linked, pending.UserID.UUID)
	}
}

func seamWorkOSConfirmWithPassword[Tx any](ctx context.Context, t *testing.T, a *authApp[Tx], idp *fakeWorkOS) {
	t.Helper()

	pat := a.seed(ctx, t, "pat@lakeside.edu")
	a.confirmedAddress(ctx, t, pat, "pat@lakeside.edu")
	a.hooks.set(func(h *hooks[Tx]) {
		h.resolve = func(*workos.Identity) *signin.Resolution {
			return signin.Confirm(pat, signin.Tenant("lakeside"))
		}
	})

	b := a.browser(t)
	b.prime(ctx)
	assertRedirect(t, b.workOSSignIn(ctx, idp, "/dashboard", "idp_pat", "pat@lakeside.edu"), "/login",
		url.Values{"pending": {"confirmation"}, "returnUrl": {"/dashboard"}})
	b.expect(ctx, http.StatusUnauthorized, http.MethodGet, "/whoami", nil)

	var status struct {
		Reason    string `json:"reason"`
		Email     string `json:"email"`
		ReturnURL string `json:"returnUrl"`
	}
	if err := json.Unmarshal(b.expect(ctx, http.StatusOK, http.MethodGet, "/pending", nil), &status); err != nil {
		t.Fatalf("json.Unmarshal() error = %v", err)
	}
	if status.Reason != "confirmation" || status.Email != "pat@lakeside.edu" || status.ReturnURL != "/dashboard" {
		t.Errorf("pending status = %+v, want confirmation for pat@lakeside.edu returning to /dashboard", status)
	}

	b.expect(ctx, http.StatusUnauthorized, http.MethodPost, "/pending/confirm", map[string]string{"password": "wrong"})
	if _, linked := a.hooks.counts(); len(linked) != 0 {
		t.Fatalf("IdentityLinked reports after a wrong password = %v, want none", linked)
	}
	replay := b.clone()

	if body := b.expect(ctx, http.StatusOK, http.MethodPost, "/pending/confirm", map[string]string{"password": seedPassword}); !strings.Contains(string(body), `"mfaIsRequired":false`) {
		t.Fatalf("confirm = %s, want mfaIsRequired false", body)
	}
	v := b.view(ctx)
	if v.UserID != pat.String() {
		t.Errorf("session user = %s, want %s", v.UserID, pat)
	}
	assertEventsSeen(t, v, "workos:"+lakesideConnection, "link-confirmation")
	if _, linked := a.hooks.counts(); len(linked) != 1 || linked[0] != pat {
		t.Errorf("IdentityLinked reports = %v, want one for %s", linked, pat)
	}

	// The pending identity was consumed: a copy of its cookie confirms nothing.
	replay.expect(ctx, http.StatusUnauthorized, http.MethodGet, "/pending", nil)
	replay.expect(ctx, http.StatusUnauthorized, http.MethodPost, "/pending/confirm", map[string]string{"password": seedPassword})

	// The identity is linked now: the next sign-in goes straight in.
	next := a.browser(t)
	next.prime(ctx)
	assertRedirect(t, next.workOSSignIn(ctx, idp, "/dashboard", "idp_pat", "pat@lakeside.edu"), "/dashboard", url.Values{})
	if got := next.view(ctx).UserID; got != pat.String() {
		t.Errorf("linked sign-in user = %s, want %s", got, pat)
	}
}

func seamPasswordMFA[Tx any](ctx context.Context, t *testing.T, a *authApp[Tx], _ *fakeWorkOS) {
	t.Helper()

	pat := a.seed(ctx, t, "pat@lakeside.edu")
	a.hooks.set(func(h *hooks[Tx]) {
		h.policy = func(*sessioninfo.NewSessionRequest) *signin.Decision {
			return signin.RequireMFA("email-otp")
		}
	})

	b := a.browser(t)
	b.prime(ctx)
	anonymous := b.sessionID(ctx)
	if status, mfa := b.passwordLogin(ctx, seedPassword); status != http.StatusOK || !mfa {
		t.Fatalf("password login = %d (mfaIsRequired %v), want 200 requiring MFA", status, mfa)
	}
	b.expect(ctx, http.StatusUnauthorized, http.MethodGet, "/whoami", nil)
	if body := b.expect(ctx, http.StatusOK, http.MethodGet, "/pending", nil); !strings.Contains(string(body), `"reason":"mfa"`) || !strings.Contains(string(body), `"factors":["email-otp"]`) {
		t.Errorf("pending status = %s, want reason mfa accepting email-otp", body)
	}
	replay := b.clone()

	b.expect(ctx, http.StatusNoContent, http.MethodPost, "/mfa", nil)
	v := b.view(ctx)
	if v.UserID != pat.String() || v.SessionID == anonymous {
		t.Errorf("session = %+v, want user %s under a session ID other than %s", v, pat, anonymous)
	}
	assertEventsSeen(t, v, "password", "email-otp")

	replay.expect(ctx, http.StatusUnauthorized, http.MethodPost, "/mfa", nil)
	replay.expect(ctx, http.StatusUnauthorized, http.MethodGet, "/whoami", nil)
}

func seamConfirmThenMFA[Tx any](ctx context.Context, t *testing.T, a *authApp[Tx], idp *fakeWorkOS) {
	t.Helper()

	pat := a.seed(ctx, t, "pat@lakeside.edu")
	a.confirmedAddress(ctx, t, pat, "pat@lakeside.edu")
	a.hooks.set(func(h *hooks[Tx]) {
		h.resolve = func(*workos.Identity) *signin.Resolution {
			return signin.Confirm(pat)
		}
		h.policy = func(req *sessioninfo.NewSessionRequest) *signin.Decision {
			if req.Reason == sessioninfo.ReasonIdentityLinked {
				return signin.RequireMFA()
			}

			return signin.Allow()
		}
	})

	b := a.browser(t)
	b.prime(ctx)
	b.workOSSignIn(ctx, idp, "/", "idp_pat", "pat@lakeside.edu")
	if body := b.expect(ctx, http.StatusOK, http.MethodPost, "/pending/confirm", map[string]string{"password": seedPassword}); !strings.Contains(string(body), `"mfaIsRequired":true`) {
		t.Fatalf("confirm = %s, want mfaIsRequired true", body)
	}
	b.expect(ctx, http.StatusUnauthorized, http.MethodGet, "/whoami", nil)

	b.expect(ctx, http.StatusNoContent, http.MethodPost, "/mfa", nil)
	assertEventsSeen(t, b.view(ctx), "workos:"+lakesideConnection, "link-confirmation", "email-otp")
}

func seamWorkOSRefused[Tx any](ctx context.Context, t *testing.T, a *authApp[Tx], idp *fakeWorkOS) {
	t.Helper()

	a.hooks.set(func(h *hooks[Tx]) {
		h.resolve = func(*workos.Identity) *signin.Resolution {
			return signin.Reject("not_invited")
		}
	})

	b := a.browser(t)
	b.prime(ctx)
	assertRedirect(t, b.workOSSignIn(ctx, idp, "/dashboard", "idp_x", "x@lakeside.edu"), "/login", url.Values{"code": {"not_invited"}})
	b.expect(ctx, http.StatusUnauthorized, http.MethodGet, "/whoami", nil)
	b.expect(ctx, http.StatusNotFound, http.MethodGet, "/pending", nil)
}

func seamWorkOSLoginGuards[Tx any](ctx context.Context, t *testing.T, a *authApp[Tx], _ *fakeWorkOS) {
	t.Helper()

	b := a.browser(t)
	for _, path := range []string{
		"/sso/login?organization=org_lakeside&returnUrl=" + url.QueryEscape("https://evil.example/"),
		"/sso/login?organization=org_lakeside&returnUrl=" + url.QueryEscape("//evil.example/"),
		"/sso/login?organization=org_lakeside&returnUrl=" + url.QueryEscape(`/\evil.example/`),
		"/sso/login?organization=org_lakeside&returnUrl=" + url.QueryEscape(`/./\evil.example/`),
		"/sso/login?organization=org_lakeside&returnUrl=" + url.QueryEscape(`/a/../\evil.example/`),
		"/sso/login?organization=org_lakeside&returnUrl=" + url.QueryEscape("/%2e/%5cevil.example/"),
		"/sso/login",
	} {
		b.expect(ctx, http.StatusBadRequest, http.MethodGet, path, nil)
	}
}

func seamWorkOSCallbackBinding[Tx any](ctx context.Context, t *testing.T, a *authApp[Tx], idp *fakeWorkOS) {
	t.Helper()

	b := a.browser(t)
	state := b.location(ctx, "/sso/login?organization=org_lakeside").Query().Get("state")

	code := idp.issue("idp_x", "x@lakeside.edu")
	assertRedirect(t, b.location(ctx, "/sso/callback?code="+code+"&state=forged"), "/login", url.Values{"code": {"invalid_state"}})

	stranger := a.browser(t)
	assertRedirect(t, stranger.location(ctx, "/sso/callback?code="+code+"&state="+url.QueryEscape(state)), "/login", url.Values{"code": {"no_oidc_cookie"}})
}

func seamDisabledAndImpersonation[Tx any](ctx context.Context, t *testing.T, a *authApp[Tx], _ *fakeWorkOS) {
	t.Helper()

	pat := a.seed(ctx, t, "pat@lakeside.edu")
	bob := a.seed(ctx, t, "bob@lakeside.edu")

	b := a.browser(t)
	b.prime(ctx)
	b.passwordLogin(ctx, seedPassword)
	tab := b.clone()
	b.expect(ctx, http.StatusNoContent, http.MethodPost, "/impersonate", map[string]string{"user": "bob@lakeside.edu"})
	v := b.view(ctx)
	if v.UserID != bob.String() || v.User != bob.String() {
		t.Errorf("impersonated session = %+v, want user %s", v, bob)
	}
	assertEventsSeen(t, v, "impersonation:pat@lakeside.edu")
	// The record names both people as the permission store does, by the id of the
	// account: the actor from the session they started it on, the principal as asked.
	imps, err := a.api.ActiveImpersonations(ctx, nil)
	if err != nil || len(imps) != 1 {
		t.Fatalf("ActiveImpersonations() = %v, %v, want the one impersonation", imps, err)
	}
	if imp := imps[0]; imp.Actor != "pat@lakeside.edu" || imp.ActorUser() != accesstypes.User(pat.String()) || imp.Principal != accesstypes.UserPrincipal(accesstypes.User(bob.String())) {
		t.Errorf("impersonation = actor %q (%s) as %s, want pat@lakeside.edu (%s) as the user %s", imp.Actor, imp.ActorUser(), imp.Principal, pat, bob)
	}

	serverSideImpersonation(ctx, t, a, tab.sessionID(ctx), pat, bob)

	a.db.disableUser(ctx, t, pat)
	tab.expect(ctx, http.StatusUnauthorized, http.MethodGet, "/whoami", nil)
}

// serverSideImpersonation is the server-side caller's way to an impersonated session, on
// an Auth over the real store: a call that arrives on no session of the application
// names its actor (session.Impersonations.RequestFor) and answers for the kind's grant
// with a check of its own. An actor another system signed in views as bob: the session
// is bob's, under the kind's mask, and the record names the actor with the system that
// signed them in. A person of this application is named with their own live session,
// which the library verifies: pat's session vouches for pat, and for nobody else.
func serverSideImpersonation[Tx any](ctx context.Context, t *testing.T, a *authApp[Tx], patsSession string, pat, bob impulse.UUID) {
	t.Helper()

	declared := declaredForAnyone()
	// The calling system may start a session that views, and no other.
	portalMay := func(_ context.Context, grant accesstypes.Resource) (bool, error) {
		return grant == grantView, nil
	}
	recordOf := func(id impulse.UUID) *sessioninfo.Impersonation {
		t.Helper()
		imps, err := a.api.ActiveImpersonations(ctx, nil)
		if err != nil {
			t.Fatalf("ActiveImpersonations() error = %v", err)
		}
		for _, imp := range imps {
			if imp.SessionID == id {
				return imp
			}
		}
		t.Fatalf("ActiveImpersonations() = %v, want the session %s among them", imps, id)

		return nil
	}

	foreign := session.ImpersonationActor{Name: "ops@example.com", Realm: "admin-portal"}
	if req, err := declared.RequestFor(ctx, foreign, &session.ImpersonationAsk{Kind: kindFull, Principal: bob.String()}, portalMay); req != nil || !httpio.HasForbidden(err) {
		t.Errorf("RequestFor() for a kind the calling system may not start = %v, %v, want no request and 403", req, err)
	}
	req, err := declared.RequestFor(ctx, foreign, &session.ImpersonationAsk{Kind: kindView, Principal: bob.String(), Reason: "ticket 12"}, portalMay)
	if err != nil {
		t.Fatalf("RequestFor() error = %v", err)
	}
	id, err := a.api.StartImpersonatedSession(ctx, httptest.NewRecorder(), req)
	if err != nil {
		t.Fatalf("StartImpersonatedSession() from a server-side caller's request error = %v", err)
	}
	if imp := recordOf(id); imp.Actor != "ops@example.com" || imp.ActorRealm != "admin-portal" || imp.ActorID.Valid ||
		imp.Principal != accesstypes.UserPrincipal(accesstypes.User(bob.String())) || imp.Mask.Text() != "List,Read" || imp.Reason != "ticket 12" {
		t.Errorf("the record of a session a server-side caller started = %+v, want the actor ops@example.com of admin-portal, who holds no account here, as bob, reading only", imp)
	}

	// A person of this application, named with their own live session.
	patsID, err := impulse.UUIDFromString(patsSession)
	if err != nil {
		t.Fatalf("impulse.UUIDFromString(%q) error = %v", patsSession, err)
	}
	own := session.ImpersonationActor{Name: "pat@lakeside.edu", SessionID: impulse.NullUUIDFromUUID(patsID)}
	req, err = declared.RequestFor(ctx, own, &session.ImpersonationAsk{Kind: kindView, Principal: bob.String()}, portalMay)
	if err != nil {
		t.Fatalf("RequestFor() for a person of this application error = %v", err)
	}
	id, err = a.api.StartImpersonatedSession(ctx, httptest.NewRecorder(), req)
	if err != nil {
		t.Fatalf("StartImpersonatedSession() for a person named with their own session error = %v", err)
	}
	if imp := recordOf(id); imp.Actor != "pat@lakeside.edu" || imp.ActorRealm != "" || imp.ActorUser() != accesstypes.User(pat.String()) || imp.Mask.Text() != "List,Read" {
		t.Errorf("the record of a session started for a person named with their own session = %+v, want pat, of this application, by the id of her account, reading only", imp)
	}
	// Pat's session vouches for pat alone: the same session named for someone else
	// starts nothing.
	other := session.ImpersonationActor{Name: "bob@lakeside.edu", SessionID: impulse.NullUUIDFromUUID(patsID)}
	req, err = declared.RequestFor(ctx, other, &session.ImpersonationAsk{Kind: kindView, Principal: pat.String()}, portalMay)
	if err != nil {
		t.Fatalf("RequestFor() error = %v", err)
	}
	if _, err := a.api.StartImpersonatedSession(ctx, httptest.NewRecorder(), req); !httpio.HasForbidden(err) {
		t.Errorf("StartImpersonatedSession() for bob named with pat's session error = %v, want 403: a session vouches for its own user", err)
	}
}

// seamWorkOSCrossConnectionLink: sam signs in through Lakeside and is provisioned
// without a password. A resolver that matches by email then links the identity another
// connection asserts for sam's email: refused, since sam has no password to confirm
// with, unless the resolver vouches with trusted.
func seamWorkOSCrossConnectionLink[Tx any](ctx context.Context, t *testing.T, a *authApp[Tx], idp *fakeWorkOS) {
	t.Helper()

	a.hooks.set(func(h *hooks[Tx]) { h.resolveTx = a.provisionMember })
	first := a.browser(t)
	first.prime(ctx)
	assertRedirect(t, a.confirmAddress(ctx, first, first.workOSSignIn(ctx, idp, "/home", "idp_sam", "sam@lakeside.edu"), "sam@lakeside.edu"), "/home", url.Values{})
	sam, err := impulse.UUIDFromString(first.view(ctx).UserID)
	if err != nil {
		t.Fatalf("impulse.UUIDFromString() error = %v", err)
	}

	trusted := false
	a.hooks.set(func(h *hooks[Tx]) {
		h.resolveTx = func(context.Context, Tx, *workos.Identity) (*signin.Resolution, error) {
			return signin.Link(sam, trusted), nil
		}
	})
	other := a.browser(t)
	other.prime(ctx)
	assertRedirect(t, other.workOSSignInFrom(ctx, idp, "/home", "conn_riverside", "idp_mallory", "sam@lakeside.edu"), "/login", url.Values{"code": {"identity_rejected"}})
	other.expect(ctx, http.StatusUnauthorized, http.MethodGet, "/whoami", nil)
	if links, err := a.api.Identities(ctx, sam); err != nil || len(links) != 1 {
		t.Fatalf("Identities() = %d links, %v; want the Lakeside one only", len(links), err)
	}

	trusted = true
	assertRedirect(t, other.workOSSignInFrom(ctx, idp, "/home", "conn_riverside", "idp_mallory", "sam@lakeside.edu"), "/home", url.Values{})
	if v := other.view(ctx); v.UserID != sam.String() {
		t.Errorf("trusted cross-connection session = %+v, want user %s", v, sam)
	}
	if links, err := a.api.Identities(ctx, sam); err != nil || len(links) != 2 {
		t.Errorf("Identities() = %d links, %v; want the trusted link added", len(links), err)
	}
}

// seamWorkOSOrganizationMismatch: the login asked for the Lakeside organization, and
// the profile WorkOS returns belongs to another: refused before the resolver runs, and
// no session.
func seamWorkOSOrganizationMismatch[Tx any](ctx context.Context, t *testing.T, a *authApp[Tx], idp *fakeWorkOS) {
	t.Helper()

	a.hooks.set(func(h *hooks[Tx]) { h.resolveTx = a.provisionMember })
	b := a.browser(t)
	b.prime(ctx)
	assertRedirect(t, b.workOSSignInAt(ctx, idp, "/home", lakesideConnection, "org_other", "idp_mallory", "mallory@lakeside.edu"), "/login", url.Values{"code": {"organization_mismatch"}})
	b.expect(ctx, http.StatusUnauthorized, http.MethodGet, "/whoami", nil)
	if resolved, _ := a.hooks.counts(); resolved != 0 {
		t.Errorf("account rule ran %d times, want never", resolved)
	}
}

func seamCustomData[Tx any](ctx context.Context, t *testing.T, a *authApp[Tx], idp *fakeWorkOS) {
	t.Helper()

	a.hooks.set(func(h *hooks[Tx]) { h.resolveTx = a.provisionMember })

	// A provisioning sign-in: the resolver reads the membership OnProvisioned wrote,
	// in the same transaction, for the user the sign-in just provisioned.
	b := a.browser(t)
	b.prime(ctx)
	assertRedirect(t, a.confirmAddress(ctx, b, b.workOSSignIn(ctx, idp, "/dashboard", "idp_sam", "sam@lakeside.edu"), "sam@lakeside.edu"), "/dashboard", url.Values{})
	if got := b.sessionData(ctx); got.Partner != "lakeside" {
		t.Errorf("custom session data after the provisioning sign-in = %+v, want the lakeside membership OnProvisioned wrote", got)
	}

	// A password sign-in of a user with no membership resolves an empty row, under the
	// same configuration.
	a.seed(ctx, t, "pat@lakeside.edu")
	other := a.browser(t)
	other.prime(ctx)
	if status, mfa := other.passwordLogin(ctx, seedPassword); status != http.StatusOK || mfa {
		t.Fatalf("password login = %d (mfaIsRequired %v), want 200 without MFA", status, mfa)
	}
	if got := other.sessionData(ctx); got.Partner != "" {
		t.Errorf("custom session data of a user without a membership = %+v, want an empty partner", got)
	}

	// Custom user data is written with the user, read on demand, and updated in place.
	pw := seedPassword
	kim, err := a.api.CreateSessionUser(ctx, &session.CreateUserRequest{Username: "kim@lakeside.edu", Password: &pw}, &appUserData{Locale: "en-AU"})
	if err != nil {
		t.Fatalf("CreateSessionUser() error = %v", err)
	}
	if got, err := a.api.CustomUserData(ctx, kim); err != nil || got.Locale != "en-AU" {
		t.Errorf("CustomUserData() = %+v, %v; want the locale written with the user", got, err)
	}
	if err := a.api.UpdateCustomUserData(ctx, kim, func(d *appUserData) error {
		d.Locale = "fr-CA"

		return nil
	}); err != nil {
		t.Fatalf("UpdateCustomUserData() error = %v", err)
	}
	if got, err := a.api.CustomUserData(ctx, kim); err != nil || got.Locale != "fr-CA" {
		t.Errorf("CustomUserData() after the update = %+v, %v; want fr-CA", got, err)
	}
}
