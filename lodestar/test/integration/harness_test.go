package integration

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"cloud.google.com/go/spanner"
	"github.com/go-chi/chi/v5"
	"github.com/go-playground/validator/v10"
	"github.com/impulseframework/impulse"
	"github.com/impulseframework/impulse/access"
	"github.com/impulseframework/impulse/accesstypes"
	initiator "github.com/impulseframework/impulse/db"
	"github.com/impulseframework/impulse/httpio"
	"github.com/impulseframework/impulse/identity"
	"github.com/impulseframework/impulse/lodestar/app"
	"github.com/impulseframework/impulse/lodestar/pkg/auth"
	"github.com/impulseframework/impulse/lodestar/pkg/auth/crew"
	"github.com/impulseframework/impulse/lodestar/pkg/auth/members"
	"github.com/impulseframework/impulse/lodestar/pkg/identity/crewidentity"
	"github.com/impulseframework/impulse/lodestar/pkg/identity/membersidentity"
	"github.com/impulseframework/impulse/lodestar/pkg/resources"
	"github.com/impulseframework/impulse/lodestar/pkg/router"
	"github.com/impulseframework/impulse/logger"
	"github.com/impulseframework/impulse/resource"
	"github.com/impulseframework/impulse/resource/filestore"
	"github.com/impulseframework/impulse/resource/jobs"
	"github.com/impulseframework/impulse/resource/live"
	"github.com/impulseframework/impulse/resource/scheduled"
	"github.com/impulseframework/impulse/session"
	"github.com/impulseframework/impulse/session/mail"
	"github.com/impulseframework/impulse/session/sessioninfo"
	"github.com/impulseframework/impulse/session/signin"
)

// The suites run against the shipped demo world: schema/devseed is the fixture, so the
// data a human sees in the running product is the data the regression suite pins.
const (
	migrationsSource = "file://../../schema/migrations"
	demoSeedSource   = "file://../../schema/devseed"
	devSeedSource    = demoSeedSource
	usersPath        = "../../cmd/bootstrap/users.json"

	// The browser outlets' API prefixes: each sits under its application's mount path.
	consoleAPI = "/console/api"
	portalAPI  = "/portal/api"

	// The browser applications' login pages, where a refused or waiting redirect
	// sign-in returns with its code or step in the query, and the page a console
	// login returns to.
	consoleLogin = "/console/login"
	// consoleDevice is the console's device page, where a command-line client sends a
	// crew member for approval (crew.Settings.DevicePage).
	consoleDevice = "/console/device"
	consolePage   = "/console/dashboard"

	// The droid service account's key in the suites, seeded as its token on the droids
	// outlet.
	droidsAPIKey = "integration-droids-key"

	// Every persona's password.
	personaPassword = "follow-the-lodestar-home"

	// The portal's client: a member of the members auth who signs in through the
	// simulated directory; its roles are the groups the directory names (APP_ROLES).
	clientUser = "client"
	// The console's Google sign-in: a crew member the fleet's directory admits who is on
	// no manifest, so the password personas and the directory's people stay apart; the
	// crew's roles are the application's, so the sign-in holds nothing until seated.
	navigatorUser = "navigator"
	droidUser     = "droid-r7"

	// The served world's idle session timeout, the application's default. A test signs in
	// in its body and reads in parallel subtests, which start when a slot frees; on a loaded
	// runner that was over a minute later, and a shorter timeout read as an expired session.
	servedSessionTimeout = 10 * time.Minute
)

// Seeded row identifiers, matching schema/devseed. The values are patterned and stable
// so tests can address rows directly. A sector's key is an id, and the seed gives the
// three fixed ones. The comments beside each mission are the facts the §7 conditions
// read.
const (
	anvil   = "a1111111-1111-4111-8111-111111111111"
	bastion = "b2222222-2222-4222-8222-222222222222"
	cinder  = "c3333333-3333-4333-8333-333333333333"

	clientHalvardID      = "10000000-0000-4000-8000-000000000001" // trusted, insured; Cleo's company
	clientMeridianID     = "10000000-0000-4000-8000-000000000002" // trusted, cover unknown (Insured NULL)
	clientBastionRelayID = "10000000-0000-4000-8000-000000000003" // NOT trusted, cover unknown (Insured NULL)
	clientVellumID       = "10000000-0000-4000-8000-000000000004" // trusted, NOT insured

	shipClassKestrelID = "20000000-0000-4000-8000-000000000001"

	wingForgeID = "40000000-0000-4000-8000-000000000001" // anvil

	squadronHammerID     = "50000000-0000-4000-8000-000000000001" // Forge Wing, anvil: lead, veteran, wingco, dispatcher
	squadronTongsID      = "50000000-0000-4000-8000-000000000002" // Forge Wing, anvil: dispatcher, pilot, armorer
	squadronPortcullisID = "50000000-0000-4000-8000-000000000003" // Rampart Wing, bastion: dispatcher, pilot
	squadronAshfallID    = "50000000-0000-4000-8000-000000000004" // Ember Wing, cinder

	hangarAnvilDockID  = "60000000-0000-4000-8000-000000000001" // zone dock
	hangarQuarantineID = "60000000-0000-4000-8000-000000000002" // zone quarantine

	shipKingfisherID    = "70000000-0000-4000-8000-000000000001" // Anvil Dock One
	shipStubbornMuleID  = "70000000-0000-4000-8000-000000000002" // Anvil Dock One
	shipLanternID       = "70000000-0000-4000-8000-000000000003" // Quarantine Bay
	shipGoodSamaritanID = "70000000-0000-4000-8000-000000000004" // Anvil Dock One
	shipRustyAnchorID   = "70000000-0000-4000-8000-000000000005" // Anvil Dock One, scrapped refit
	shipBastionWatchID  = "70000000-0000-4000-8000-000000000006" // bastion
	shipCinderMothID    = "70000000-0000-4000-8000-000000000007" // cinder
	shipTinWhistleID    = "70000000-0000-4000-8000-000000000008" // Anvil Dock One
	shipPatientHeronID  = "70000000-0000-4000-8000-000000000009" // Anvil Dock One
	shipSecondChanceID  = "70000000-0000-4000-8000-000000000010" // Anvil Dock One
	shipBrassCompassID  = "70000000-0000-4000-8000-000000000011" // Anvil Dock One
	shipSlowBoatID      = "70000000-0000-4000-8000-000000000012" // Quarantine Bay

	missionHaulerID     = "80000000-0000-4000-8000-000000000001" // anvil open, hazard 2, fee 8000, no cert, Halvard, booking, deadline seed+15d
	missionCorvidID     = "80000000-0000-4000-8000-000000000002" // anvil claimed (Hammer), hazard 3, fee 24000, salvage, Meridian, booking, deadline seed+3m (a day ahead in the shared world)
	missionConvoyID     = "80000000-0000-4000-8000-000000000003" // anvil underway (Hammer), hazard 4, fee 15000, escort, Meridian, marshal, deadline seed+25d
	missionCourierID    = "80000000-0000-4000-8000-000000000004" // anvil on_hold (Tongs), hazard 1, fee 3000, no cert, Vellum, booking, deadline seed+20d
	missionPodID        = "80000000-0000-4000-8000-000000000005" // anvil completed (Hammer), hazard 5, fee 40000, hazmat, Halvard, governor, settlement 38500
	missionTowID        = "80000000-0000-4000-8000-000000000006" // anvil failed (Tongs), hazard 1, fee 2000, no cert, Halvard, dispatcher
	missionBullionID    = "80000000-0000-4000-8000-000000000007" // anvil stood_down, hazard 3, fee 12000, escort, Bastion Relay, booking
	missionQuarantineID = "80000000-0000-4000-8000-000000000008" // anvil open, hazard 2, fee 6000, no cert, Halvard, booking, deadline seed-16d (overdue)
	missionBeaconID     = "80000000-0000-4000-8000-000000000009" // bastion open, hazard 2, fee 5000, Bastion Relay, dispatcher
	missionPatrolID     = "80000000-0000-4000-8000-000000000010" // bastion claimed (Portcullis), hazard 4, fee 20000, escort, governor
	missionSweepID      = "80000000-0000-4000-8000-000000000011" // cinder completed, hazard 5, fee 60000
	missionHesperID     = "80000000-0000-4000-8000-000000000015" // anvil underway (Tongs), hazard 4, fee 11000, escort, Bastion Relay, booking (filler)

	sortieConvoyID  = "90000000-0000-4000-8000-000000000001" // on the underway convoy, Kingfisher, lead, open
	sortiePodID     = "90000000-0000-4000-8000-000000000002" // on the completed pod mission, returned
	sortieCourierID = "90000000-0000-4000-8000-000000000003" // on the on_hold courier, Good Samaritan, pilot, open
	sortieTowID     = "90000000-0000-4000-8000-000000000004" // on the failed tow, returned

	expenseConvoyFuelID  = "91000000-0000-4000-8000-000000000001" // 1200 on the convoy sortie (underway)
	expenseConvoyMedID   = "91000000-0000-4000-8000-000000000002" // 300 on the convoy sortie
	expensePodTowGearID  = "91000000-0000-4000-8000-000000000003" // 1500 on the pod sortie (completed)
	expenseCourierFuelID = "91000000-0000-4000-8000-000000000004" // 400 on the courier sortie (on_hold)

	refitLanternID      = "a0000000-0000-4000-8000-000000000001" // anvil docked, InspectedAt NULL, estimate NULL
	refitMuleID         = "a0000000-0000-4000-8000-000000000002" // anvil inspected, estimate 12000
	refitSamaritanID    = "a0000000-0000-4000-8000-000000000003" // anvil in_refit, estimate 8000
	refitHeronID        = "a0000000-0000-4000-8000-000000000008" // anvil in_refit, estimate 4000, the live-pages suite's
	refitRustyAnchorID  = "a0000000-0000-4000-8000-000000000004" // anvil scrapped
	refitBastionWatchID = "a0000000-0000-4000-8000-000000000005" // bastion flight_test
	refitCinderMothID   = "a0000000-0000-4000-8000-000000000006" // cinder cleared

	consignmentPodID     = "b0000000-0000-4000-8000-000000000001" // anvil, Halvard, expires 2026-12-01, in bond
	consignmentDronesID  = "b0000000-0000-4000-8000-000000000002" // anvil, Meridian, expired 2026-08-01, in bond
	consignmentBullionID = "b0000000-0000-4000-8000-000000000003" // anvil, Halvard, released
	consignmentRelayID   = "b0000000-0000-4000-8000-000000000004" // bastion

	callBeaconID = "d0000000-0000-4000-8000-000000000001" // anvil, filed by client (Cleo), contact set
	callDebrisID = "d0000000-0000-4000-8000-000000000002" // anvil, filed by cadet, contact NULL
	callRelayID  = "d0000000-0000-4000-8000-000000000003" // bastion, filed by dispatcher
)

// sectors is the seeded roster.
var sectors = []accesstypes.Domain{anvil, bastion, cinder}

// sectorsByName is the seeded roster by the names the seed gives the sectors: the
// personas file names a sector by its name, since its key is an id nobody types.
var sectorsByName = map[string]accesstypes.Domain{"Anvil": anvil, "Bastion": bastion, "Cinder": cinder}

// testCursorKey is the one cursor key the integration suites seal and open with.
var testCursorKey = func() *resource.CursorKey {
	key, err := resource.NewCursorKey(base64.StdEncoding.EncodeToString([]byte("lodestar-integration-cursor-key!")))
	if err != nil {
		panic(err)
	}

	return key
}()

// testSecretKeys are the secret keys the suites' resource clients seal the stored secret
// fields with (a ship's transponder key), standing where production's data level reads
// the application secret's versions from the environment: version 1 alone, built from
// fixed bytes.
var testSecretKeys = newTestSecretKeys(1)

// newTestSecretKeys builds the key holder over the given versions of a test application
// secret, each version's 32 bytes its own number repeated; the highest is the current
// one, as it is for a deployment's.
func newTestSecretKeys(versions ...byte) *resource.SecretKeys {
	secrets := make(map[int][]byte, len(versions))
	for _, version := range versions {
		secrets[int(version)] = bytes.Repeat([]byte{version}, 32)
	}
	keys, err := resource.NewSecretKeys(secrets)
	if err != nil {
		panic(err)
	}

	return keys
}

// testCookieKey signs session cookies in the suites; any 32 bytes will do.
const testCookieKey = "dGVzdC1jb29raWUta2V5LXRlc3QtY29va2llLWtleS0xMjM0NTY="

// grants is a static permission table: the set of resources granted for each permission.
type grants map[accesstypes.Permission][]accesstypes.Resource

// staticAccess scripts access.Controller's permission checks over a grants table. Every
// Controller method the pipeline does not consume panics through the embedded nil
// interface, keeping the fake honest about what the pipeline actually draws on.
type staticAccess struct {
	access.Controller
	g grants
	// auth is the auth whose requests the stand-in answers for (Auth); empty, the crew's.
	auth string
}

// Auth names the auth the stand-in answers for, as a real engine names the auth it was
// opened for: the crew's, or the members' for the stand-in membersEngineFor pairs with it.
func (s *staticAccess) Auth() string {
	if s.auth == "" {
		return crew.Name
	}

	return s.auth
}

func (s *staticAccess) ForUser(user accesstypes.User) *access.UserChecker {
	return access.NewUserChecker(s, user)
}

func (s *staticAccess) ForRole(role accesstypes.Role) *access.RoleChecker {
	return access.NewRoleChecker(s, role)
}

// TenantAdministratorRoles answers what the crew's generated identity client asks where
// it is built, the roles whose holders administer a sector: the crew's own, as its
// engine is told them (sectorAdministratorRoles). The list of a sector's people keeps
// one value of them for the process, so this table names the roles a real engine in the
// same process does.
func (s *staticAccess) TenantAdministratorRoles() []accesstypes.Role {
	return sectorAdministratorRoles(crew.TablePrefix)
}

// UserHasGrants answers the concealed-tenancy foothold question over the static grant
// table. The table is domain-blind, so any grant at all is a foothold in every known
// sector; the domain-guard suite passes empty grants to probe the no-foothold collapse.
func (s *staticAccess) UserHasGrants(_ context.Context, _ accesstypes.User, _ accesstypes.Scope) (bool, error) {
	return len(s.g) > 0, nil
}

func (s *staticAccess) CheckUserResources(_ context.Context, _ accesstypes.Environment, _ accesstypes.User, _ accesstypes.Scope, perm accesstypes.Permission, names ...accesstypes.Resource) (accesstypes.Decisions, error) {
	return s.decide(perm, names), nil
}

func (s *staticAccess) CheckRoleResources(_ context.Context, _ accesstypes.Environment, _ accesstypes.Role, _ accesstypes.Scope, perm accesstypes.Permission, names ...accesstypes.Resource) (accesstypes.Decisions, error) {
	return s.decide(perm, names), nil
}

func (s *staticAccess) decide(perm accesstypes.Permission, names []accesstypes.Resource) accesstypes.Decisions {
	decisions := make(accesstypes.Decisions, len(names))
	for _, res := range names {
		if slices.Contains(s.g[perm], res) {
			decisions[res] = accesstypes.Granted()
		} else {
			decisions[res] = accesstypes.Denied()
		}
	}

	return decisions
}

// testConfigurer implements app.Configurer over the test dependencies, so the App is
// assembled through the same seam main assembles it through. The permission engines and
// the tenancy source are injectable: each suite scripts them through the same Configurer
// methods production wires to the real engines and the sector table. The auths are nil
// unless a suite serves the full router (the served suites do): the test router composes
// the API surface alone, and nothing on that path touches a session.
type testConfigurer struct {
	db            *initiator.SpannerDB
	access        access.Controller
	membersAccess access.Controller
	crewAuth      *crew.Auth
	membersAuth   *members.Auth
	stores        *testStores
	live          live.Service
	tenants       *resource.TenantRoster
	// declarations scripts what each sector declares about who may enter it; nil, the
	// served stack's answer, lets every sector admit every session.
	declarations resource.TenantDeclarations
	// version is the release the served stack reports as its own (AppVersion); empty
	// is dev, under which the version check answers every release.
	version string
	// scheduler is the guard the scheduled routes sit behind on the served stack, over
	// a fake of Google's keys; nil elsewhere, which refuses every scheduled call.
	scheduler *scheduled.Guard
	// jobs is the job process's starter, a fake the served stack's suites read the
	// starts from; nil gets a fake of its own.
	jobs jobs.Starter
	// crewIdentity is the crew's identity client the App runs where the served stack
	// builds one of its own (servedOptions.oneTenantPerPerson); nil runs the one the
	// crew auth built.
	crewIdentity *crewidentity.Client
	// deleteRemoveTime is the time limit of a remove of a delete that takes rows
	// (resource.WithDeleteRemoveTime), for a suite that has a delete take its rows over
	// several removes; zero leaves the library's.
	deleteRemoveTime time.Duration
}

// invitationLog holds the invitations the suites without a session manager handed
// their stand-in to prepare (noSessionAPI.PrepareInvitation), by the address invited.
// The stand-in makes no link and fails every one, so a failed request alone does not
// say how far it came: a test that sent one reads here whether it reached that step,
// and with what. The suites share the stand-in and run in parallel, so a test invites
// an address no other does and takes what was kept for it.
type invitationLog struct {
	mu      sync.Mutex
	byEmail map[string][]session.InvitationRequest
}

// keep records one invitation the stand-in was handed.
func (l *invitationLog) keep(req *session.InvitationRequest) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.byEmail[req.Email] = append(l.byEmail[req.Email], *req)
}

// take answers the invitations the stand-in was handed for the address, in the order
// they came, and forgets them: a second run of the test in one process starts from none.
func (l *invitationLog) take(email string) []session.InvitationRequest {
	l.mu.Lock()
	defer l.mu.Unlock()
	taken := l.byEmail[email]
	delete(l.byEmail, email)

	return taken
}

// preparedInvitations is the log of every stand-in of this package.
var preparedInvitations = &invitationLog{byEmail: make(map[string][]session.InvitationRequest)}

// noSessionAPI stands where a suite serves no session manager: the methods that need
// one (an invitation's link) are driven on the served stack, which has the real one. It
// still says which identities sign a person in, since the removal of a password and the
// list of how a person signs in are judged by it.
type noSessionAPI struct{}

// PrepareInvitation makes no link and fails, after it has kept what it was handed
// (preparedInvitations): a request that reaches it passed every check before the link
// is made.
func (noSessionAPI) PrepareInvitation(_ context.Context, req *session.InvitationRequest) (session.PreparedInvitation, error) {
	preparedInvitations.keep(req)

	return nil, fmt.Errorf("this suite serves no session manager: drive the method on the served stack")
}

// SignInMethods answers the two methods of the crew auth a person signs up through, as
// the crew auth registers them: a suite that charts a sector through the create-sector
// route opens one to sign-up first, and the route reads that choice against this list.
func (noSessionAPI) SignInMethods() []session.RegisteredMethod {
	return []session.RegisteredMethod{
		{Name: "password", Method: sessioninfo.MethodPassword, Label: "Password", Audience: signin.Audience{Accounts: "an email address"}},
		{Name: crew.SignUpRegistration, Method: sessioninfo.MethodGoogle, Label: "Google", Audience: signin.Audience{Accounts: "a Google account"}},
	}
}

// SignsInThrough judges an identity as the crew auth's two Google registrations would:
// a personal Google account, under the connection of any Google account, signs in
// through the sign-up registration (crew.SignUpRegistration), and any other Google
// identity through the fleet's Google sign-in, under the name the crew registers it
// ("google"); an identity of any other method signs nobody in. The crew auth's own
// judgment, over its registrations and the connections each takes, is driven on the
// served stack.
func (noSessionAPI) SignsInThrough(method sessioninfo.AuthMethod, connection string) []string {
	if method != sessioninfo.MethodGoogle {
		return nil
	}
	if connection == signin.GoogleAnyAccountConnection {
		return []string{crew.SignUpRegistration}
	}

	return []string{"google"}
}

// DirectoryName names no directory, so a sentence that speaks of one reads what the
// directory alone says: a Workspace by its connection, a Microsoft Entra tenant by its
// kind and never by its id. The names the crew auth's own registrations give are
// driven on the served stack.
func (noSessionAPI) DirectoryName(sessioninfo.AuthMethod, string) (name, label string) {
	return "", ""
}

// TenantName names no tenant, so a sentence that speaks of one says it by the
// application's word for a tenant alone. The names the crew auth is given are driven on
// the served stack.
func (noSessionAPI) TenantName(accesstypes.Domain) string {
	return ""
}

// SessionTimeout answers the served stack's timeout. The generated list of an auth's
// sessions holds one timeout for the process, the one the identity client built last was
// given, and the suites that serve a session manager run beside this one: answering their
// length keeps what that list says on the served stack from turning on which client was
// built last.
func (noSessionAPI) SessionTimeout() time.Duration {
	return servedSessionTimeout
}

// SignInFailureLimit answers five failed sign-ins, the session library's own default,
// which the served stack's crew auth counts by too: the generated list of the failed
// sign-ins asks the client built last, and answering the stack's limit keeps what that
// list says from turning on which one it was.
func (noSessionAPI) SignInFailureLimit() int {
	return 5
}

// RequestAddressChange and SendPasswordReset mail nobody: there is no session manager
// here to mail through, and each says so.
func (noSessionAPI) RequestAddressChange(context.Context, impulse.UUID, string, session.AskedBy) error {
	return fmt.Errorf("this suite serves no session manager: drive the method on the served stack")
}

func (noSessionAPI) SendPasswordReset(context.Context, impulse.UUID, session.AskedBy) error {
	return fmt.Errorf("this suite serves no session manager: drive the method on the served stack")
}

// EndPasswordResetLinks withdraws nothing, and the two notices tell nobody: no link was
// mailed here and no mail is sent.
func (noSessionAPI) EndPasswordResetLinks(context.Context, impulse.UUID) error {
	return nil
}

func (noSessionAPI) NoticeFactorReset(context.Context, impulse.UUID) error {
	return nil
}

// CrewIdentity is the crew auth's identity client: on the served stack the one the crew
// auth built when it opened, as production's is, or the one the stack built where it
// holds a person to one sector (servedOptions.oneTenantPerPerson); in a suite that
// serves no session manager, one over the suite's crew engine.
func (c *testConfigurer) CrewIdentity() *crewidentity.Client {
	if c.crewIdentity != nil {
		return c.crewIdentity
	}
	if c.crewAuth != nil {
		return c.crewAuth.Identity()
	}
	_, sectorAdministrators := crew.AdministratorRoles()
	client, err := crewidentity.NewClient(c.access, noSessionAPI{}, app.NewSectorMaker(c.TenantRoster(), c.Live()), identity.WithAdministratorRoles(sectorAdministrators))
	if err != nil {
		panic(err)
	}

	return client
}

// MembersIdentity is the members auth's identity client: on the served stack the one the
// members auth built when it opened, as production's is, so the client the generated
// handlers hand the live service to is the one whose hook a portal sign-in calls; in a
// suite that serves no session manager, one over the suite's members engine. A suite that
// serves no members population answers its members checks from the crew engine
// (App.engine), and the client stands over the same one.
func (c *testConfigurer) MembersIdentity() *membersidentity.Client {
	if c.membersAuth != nil {
		return c.membersAuth.Identity()
	}
	engine := c.membersAccess
	if engine == nil {
		engine = c.access
	}
	client, err := membersidentity.NewClient(engine, noSessionAPI{})
	if err != nil {
		panic(err)
	}

	return client
}

// TenantRoster is the application's tenant roster as production's DataConfiguration
// starts it: the generated constructor over the test client, holding the seeded sectors
// with their names, read once from the table as Start reads it (the session's tenant
// list names each sector from this copy), and never started; the run-time tenant suite
// passes a started roster of its own, so a sector it charts reaches the roster the way a
// served instance's does. The guard's foothold question is the engine's, through
// UserPermissions.HasGrants.
func (c *testConfigurer) TenantRoster() *resource.TenantRoster {
	if c.tenants == nil {
		c.tenants = app.NewSectorRoster(c.ResourceClient())
		if err := c.tenants.Reload(context.Background()); err != nil {
			panic(err)
		}
	}

	return c.tenants
}

// TenantDeclarations is the reader the suite scripted, or none: a sector then admits
// every session, as production's DataConfiguration answers while no sector declares
// anything.
func (c *testConfigurer) TenantDeclarations() resource.TenantDeclarations {
	return c.declarations
}

// Stores are the two memory stores the App is wired over, the default store (the refit
// photos') and the Documents store (the mission documents'); a suite that asserts on the
// objects passes its own through newAppWithStores, every other suite gets a fresh pair.
func (c *testConfigurer) Stores() *testStores {
	if c.stores == nil {
		c.stores = newTestStores()
	}

	return c.stores
}

// testStores are the memory stores (mem://) an App under test is wired over, standing
// where production's data level opens APP_FILE_STORE and APP_FILE_STORE_DOCUMENTS.
type testStores struct {
	files     *filestore.Mem
	documents *filestore.Mem
}

func newTestStores() *testStores {
	return &testStores{files: filestore.NewMem(), documents: filestore.NewMem()}
}

// options wires the stores on a resource client as production's data level does: the
// default under resource.WithFileStore, the Documents store under its type.
func (s *testStores) options() []resource.ClientOption {
	return []resource.ClientOption{resource.WithFileStore(s.files), resource.WithNamedFileStore[resources.Documents](s.documents)}
}

// CursorKey seals the cursors the suites walk; one key per process is enough, since
// every suite's requests go through the same App.
func (c *testConfigurer) CursorKey() *resource.CursorKey { return testCursorKey }

// ResourceClient is the client over the test database, the two stores and the secret
// keys, as production's is: the generated frames read each store off it, a committed
// transaction's released objects are deleted from their store, and a write of a secret
// field is sealed with the keys.
func (c *testConfigurer) ResourceClient() resource.Client {
	options := append(c.Stores().options(), resource.WithSecretKeys(testSecretKeys))
	if c.deleteRemoveTime != 0 {
		options = append(options, resource.WithDeleteRemoveTime(c.deleteRemoveTime))
	}

	return resource.NewSpannerClient(c.db.Client, options...)
}

func (c *testConfigurer) Access() access.Controller { return c.access }

func (c *testConfigurer) MembersAccess() access.Controller { return c.membersAccess }

func (c *testConfigurer) Crew() *crew.Auth { return c.crewAuth }

func (c *testConfigurer) Members() *members.Auth { return c.membersAuth }

func (c *testConfigurer) Validator() *validator.Validate { return validator.New() }

func (c *testConfigurer) LogExporter() logger.Exporter { return logger.NewConsoleExporter() }

// AppVersion is the release the suite gave the stack (newServedAt), else dev, under
// which the served stack's version check answers every release, so no suite's request
// is refused for the release it carries.
func (c *testConfigurer) AppVersion() string {
	if c.version == "" {
		return "dev"
	}

	return c.version
}

// Environment is none: the suites run as production does, which names no environment.
func (c *testConfigurer) Environment() string {
	return ""
}

func (c *testConfigurer) ConsoleDist() string { return "" }

func (c *testConfigurer) PortalDist() string { return "" }

// DroidsAPIKey is the droid service account's key, which the served stack seeds as its
// token (newServed); the test router carries no outlet middleware.
func (c *testConfigurer) DroidsAPIKey() string { return droidsAPIKey }

// Scheduler is the served stack's guard over the scheduled routes (newServedAt), which
// admits the tokens its fake issues for schedulerInvoker; nil for a suite on the test
// router, which mounts no scheduled route.
func (c *testConfigurer) Scheduler() *scheduled.Guard {
	return c.scheduler
}

// Jobs is the fake starter the suite passed (newServed), which records the starts the
// scheduled cleanup makes; a suite that passed none gets a fake of its own.
func (c *testConfigurer) Jobs() jobs.Starter {
	if c.jobs == nil {
		return jobs.NewFake()
	}

	return c.jobs
}

// Live is the live service the suite passed (newTestAppWithLive), an in-memory fake;
// a suite that passed none gets a fake of its own, since the live service is required
// in every application and the App's Start follows the feature flags through it.
func (c *testConfigurer) Live() live.Service {
	if c.live == nil {
		c.live = live.NewFake()
	}

	return c.live
}

// LiveOrigins names no change feed origin: the suites drive the test router, which
// carries no security headers.
func (c *testConfigurer) LiveOrigins() []string { return nil }

// newTestApp builds the application with the given permission table backing every
// request, served through the generated test router.
func newTestApp(db *initiator.SpannerDB, g grants) http.Handler {
	return newTestAppWithAccess(db, &staticAccess{g: g})
}

// newTestAppWithAccess builds the application over an arbitrary permission engine; the
// bootstrap-parity suites pass the real crew engine.
func newTestAppWithAccess(db *initiator.SpannerDB, controller access.Controller) http.Handler {
	return withHandWrittenRoutes(newApp(db, controller, nil))
}

// newTestAppWithLive builds the application with the given permission table and a live
// service, so a suite can watch what the generated handlers register and publish.
func newTestAppWithLive(db *initiator.SpannerDB, g grants, svc live.Service) http.Handler {
	return withHandWrittenRoutes(app.New(&testConfigurer{db: db, access: &staticAccess{g: g}, live: svc}))
}

// newTestAppWithEngines builds the application over both real engines: the crew store
// for console requests and the members store for requests bound to the members auth.
func newTestAppWithEngines(db *initiator.SpannerDB, crewEngine, membersEngine access.Controller) http.Handler {
	return withHandWrittenRoutes(app.New(&testConfigurer{db: db, access: crewEngine, membersAccess: membersEngine}))
}

// withHandWrittenRoutes mounts the generated test router behind the request's parameters,
// where a suite would mount a hand-written route beside it as production's router.New
// does. No suite that uses it needs one: the impersonation routes have their own served
// suite, and the mission document download is generated, so it rides the test router with
// every other generated route.
func withHandWrittenRoutes(a *app.App) http.Handler {
	r := chi.NewRouter()
	r.Use(httpio.WithParams)
	r.Mount("/", router.NewTestRouter(a))

	return r
}

// newApp assembles the App over the test database, a permission engine, and the file
// stores (nil for a fresh pair).
func newApp(db *initiator.SpannerDB, controller access.Controller, stores *testStores) *app.App {
	return app.New(&testConfigurer{db: db, access: controller, membersAccess: membersEngineFor(controller), stores: stores})
}

// membersEngineFor pairs the shared crew engine with the shared members engine, so a
// portal user's request under an app built over the parity engines answers from the
// members store, and a scripted engine with a stand-in of the members' over the same
// table, so a portal user's request, which the library answers only from the members'
// engine, is answered by the script; any other engine pairs with nothing.
func membersEngineFor(controller access.Controller) access.Controller {
	if scripted, ok := controller.(*staticAccess); ok {
		return &staticAccess{g: scripted.g, auth: members.Name}
	}

	sharedMu.RLock()
	defer sharedMu.RUnlock()

	if sharedCrew != nil && controller == access.Controller(sharedCrew) {
		return sharedMembers
	}

	return nil
}

// missionID names a seeded mission by its ordinal in schema/devseed.
func missionID(n int) string {
	return fmt.Sprintf("80000000-0000-4000-8000-%012d", n)
}

// deadline is a mission deadline a suite writes: days from now, in RFC 3339. The seed
// writes every mission deadline relative to seed time (schema/devseed), so a suite's
// written deadline keeps its distance from the seeded one on any calendar day.
func deadline(days int) string {
	return time.Now().UTC().AddDate(0, 0, days).Format(time.RFC3339)
}

// newAppWithStores assembles the App over the given stores, for the suites that assert
// on the objects the upload frame writes.
func newAppWithStores(db *initiator.SpannerDB, controller access.Controller, stores *testStores) *app.App {
	return newApp(db, controller, stores)
}

// newAppWithDeclarations builds the App over the real engines with the scripted sector
// declarations, which production's configuration answers nil for while no sector
// declares anything; the roster holds the seeded sectors by Add.
func newAppWithDeclarations(db *initiator.SpannerDB, crewEngine, membersEngine access.Controller, declarations resource.TenantDeclarations) *app.App {
	return app.New(&testConfigurer{db: db, access: crewEngine, membersAccess: membersEngine, declarations: declarations})
}

// portalUsers are the identities that reach the application through the portal's session
// group, bound to the members auth: their checks answer from the members store.
var portalUsers = map[accesstypes.User]bool{clientUser: true}

// doRequest performs a request against the app as the suite's default user and returns
// the status code and body.
func doRequest(t *testing.T, h http.Handler, method, target, body string) (statusCode int, respBody []byte) {
	t.Helper()

	return doRequestAs(t, h, defaultUser, method, target, body)
}

// defaultUser is the username doRequest sends a request as.
const defaultUser accesstypes.User = "integration-test-user"

// doRequestAs performs a request against the app as the given user, named by username.
// The bootstrap-parity suites run against the real engines, where the acting user
// decides outcomes; every other suite scripts its checks and uses the default user. A
// persona of the cast runs as its account, as a signed-in person does: the synthetic
// session carries the account's fixed id, which is how the permission store names the
// persona. A portal user's request is bound to the members auth, as the portal's session
// group binds it.
func doRequestAs(t *testing.T, h http.Handler, user accesstypes.User, method, target, body string) (statusCode int, respBody []byte) {
	t.Helper()

	rr := doRequestRecordedAs(t, h, user, method, target, body)

	return rr.Code, rr.Body.Bytes()
}

// doRequestRecorded performs a GET as the suite's default user and returns the full
// recorded response, headers included, for the suites that read the paging headers.
func doRequestRecorded(t *testing.T, h http.Handler, target string) *httptest.ResponseRecorder {
	t.Helper()

	return doRequestRecordedAs(t, h, defaultUser, http.MethodGet, target, "")
}

// doRequestRecordedAs performs a request as the given user and returns the recorded
// response.
func doRequestRecordedAs(t *testing.T, h http.Handler, user accesstypes.User, method, target, body string) *httptest.ResponseRecorder {
	t.Helper()

	return doRequestRecordedWithHeaders(t, h, user, method, target, body, nil)
}

// doRequestRecordedWithHeaders performs a request as the given user with the given
// headers set on it, and returns the recorded response.
func doRequestRecordedWithHeaders(t *testing.T, h http.Handler, user accesstypes.User, method, target, body string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()

	// Generated mutation handlers derive their change-event source from the session,
	// which production apps establish via session middleware. The harness injects a
	// synthetic one (sessionContext).
	ctx := sessionContext(t, user)
	if portalUsers[user] {
		h = resource.BindAuth(members.Name)(h)
	}

	req := httptest.NewRequestWithContext(ctx, method, target, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for name, value := range headers {
		req.Header.Set(name, value)
	}

	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)

	return rr
}

// sessionContext is a context carrying the synthetic session the harness gives scripted
// requests, which stands where the session middleware would put a signed-in person's:
// the username the suite named and, for a persona of the cast, the id of its account,
// which the permission checks, the row conditions' subject and the columns that record
// who take. An account a test made is carried the same way once the test has said whose
// it is (knownAs). Any other name is a person with no account, named by the username
// alone. The session records no sign-in event unless the test has said how the person
// signed in (signedInThrough): a route that reads the way the session came in (the
// create-your-sector route's sign-up check) is then answered for that way.
func sessionContext(t *testing.T, user accesstypes.User) context.Context {
	t.Helper()

	sessionID, kept := keptSessionID(t, user)
	if !kept {
		var err error
		if sessionID, err = impulse.NewUUID(); err != nil {
			t.Fatalf("impulse.NewUUID: %v", err)
		}
	}
	data := &sessioninfo.SessionData{SessionInfo: &sessioninfo.SessionInfo{ID: sessionID, Username: string(user)}}
	if id, ok := accountID(user); ok {
		data.UserID = impulse.NullUUIDFromUUID(id)
	} else if id, ok := madeAccountID(t, user); ok {
		data.UserID = impulse.NullUUIDFromUUID(id)
	}
	if event, ok := signedInEvent(t, user); ok {
		data.AuthEvents = []sessioninfo.AuthEvent{event}
	}

	return context.WithValue(t.Context(), sessioninfo.CtxSessionInfo, data)
}

// keptSessions holds the session a person's synthetic requests share in a test that said
// so (keepSession), by the test's name and the person's username.
var keptSessions sync.Map

// keptSession is the key of keptSessions.
type keptSession struct {
	test     string
	username accesstypes.User
}

// keepSession tells the harness that the person's synthetic requests in this test, and in
// the tests it runs, are made in one session from here on, and forgets it when the test
// ends. A delete's token holds only in the session its question was asked in, so a test
// that sends the question and then the delete on its token keeps the one session for
// both; every other request is made in a session of its own.
func keepSession(t *testing.T, user accesstypes.User) {
	t.Helper()

	id, err := impulse.NewUUID()
	if err != nil {
		t.Fatalf("impulse.NewUUID: %v", err)
	}
	key := keptSession{test: t.Name(), username: user}
	keptSessions.Store(key, id)
	t.Cleanup(func() { keptSessions.CompareAndDelete(key, id) })
}

// keptSessionID is the session this test, or a test it runs under, keeps for the person
// (keepSession).
func keptSessionID(t *testing.T, user accesstypes.User) (impulse.UUID, bool) {
	t.Helper()

	name := t.Name()
	for {
		if held, ok := keptSessions.Load(keptSession{test: name, username: user}); ok {
			id, isID := held.(impulse.UUID)

			return id, isID
		}
		i := strings.LastIndex(name, "/")
		if i < 0 {
			return impulse.UUID{}, false
		}
		name = name[:i]
	}
}

// deleteToken reads the token a delete's question gave off the 428's body ("token"): the
// delete that goes ahead brings it back, in the same session (keepSession).
func deleteToken(t *testing.T, body []byte) string {
	t.Helper()

	var asked struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(body, &asked); err != nil || asked.Token == "" {
		t.Fatalf("the question's answer carries no token (%v): %s", err, body)
	}

	return asked.Token
}

// signedInEvents holds how the people of the tests signed in: a test that says how a
// person's synthetic session came in (signedInThrough) has it carry that sign-in event
// from then on. A pair belongs to the top-level test that named it, as madeAccounts'
// do. Each event is held by the address of a copy of its own: an event carries a list
// (IDPAMR), so it is no value a map compares, and two tests that name one event each
// hold their own copy.
var signedInEvents sync.Map

// signedInThrough tells the harness that the person's synthetic sessions signed in by the
// event from here on, as the session's first auth event records the way a person came in
// (sessioninfo.SessionData.EstablishedBy), and forgets it when the test ends.
func signedInThrough(t *testing.T, username accesstypes.User, event *sessioninfo.AuthEvent) {
	t.Helper()

	key := madeAccount{test: topLevelTest(t), username: username}
	held := new(sessioninfo.AuthEvent)
	*held = *event
	signedInEvents.Store(key, held)
	t.Cleanup(func() { signedInEvents.CompareAndDelete(key, held) })
}

// signedInEvent is the sign-in event this test said the person's sessions carry, if it
// said one (signedInThrough).
func signedInEvent(t *testing.T, username accesstypes.User) (sessioninfo.AuthEvent, bool) {
	t.Helper()

	stored, _ := signedInEvents.Load(madeAccount{test: topLevelTest(t), username: username})
	event, ok := stored.(*sessioninfo.AuthEvent)
	if !ok {
		return sessioninfo.AuthEvent{}, false
	}

	return *event, true
}

// madeAccounts holds the accounts the tests made: a test that creates a person and then
// makes requests as them says which account the username is (knownAs), and the synthetic
// session carries its id from then on. A pair belongs to the top-level test that made it,
// since each builds a world of its own and two worlds may each hold an "ada".
var madeAccounts sync.Map

// madeAccount is a key of madeAccounts: a username within one top-level test.
type madeAccount struct {
	test     string
	username accesstypes.User
}

// madeAccountID is the id of the account this test made under the username, if the test
// has said whose it is (knownAs).
func madeAccountID(t *testing.T, username accesstypes.User) (impulse.UUID, bool) {
	t.Helper()

	made, _ := madeAccounts.Load(madeAccount{test: topLevelTest(t), username: username})
	id, ok := made.(impulse.UUID)

	return id, ok
}

// topLevelTest is the name of the top-level test t runs under, itself or a subtest.
func topLevelTest(t *testing.T) string {
	t.Helper()

	name, _, _ := strings.Cut(t.Name(), "/")

	return name
}

// knownAs tells the harness that the account id is the person signed in as username from
// here on, as the session middleware would know from the session's row: a request this
// test makes as that username (doRequestAs) then runs as the account. It answers the
// person as the permission store names them, the id as text, and forgets the pair when
// the test ends.
func knownAs(t *testing.T, username accesstypes.User, id impulse.UUID) accesstypes.User {
	t.Helper()

	key := madeAccount{test: topLevelTest(t), username: username}
	madeAccounts.Store(key, id)
	t.Cleanup(func() { madeAccounts.CompareAndDelete(key, id) })

	return accesstypes.User(id.String())
}

// makeCrewAccount writes an account of the crew's for a person a test makes up, as a
// registration creates one: under an id of its own, with no password and no role. It
// tells the harness whose the account is (knownAs) and answers the person as the
// permission store names them.
func makeCrewAccount(ctx context.Context, t *testing.T, db *initiator.SpannerDB, username accesstypes.User) accesstypes.User {
	t.Helper()

	return writeCrewAccount(ctx, t, db, username, nil)
}

// seatInSector gives the account the role in the sector through the crew's engine over the
// database, as the bootstrap seats the cast, for a suite whose requests are answered from a
// static grant table: a person a write names from the sector's people (CrewSectorUsers) is
// one of them once they hold a role there.
func seatInSector(ctx context.Context, t *testing.T, db *initiator.SpannerDB, user accesstypes.User, role accesstypes.Role, sector string) {
	t.Helper()

	engine, err := openEngine(db, crew.TablePrefix, crew.Roles())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = engine.Close() })
	if err := engine.UserManager().AddUserRoles(ctx, accesstypes.DomainPolicyScope(accesstypes.Domain(sector)), user, role); err != nil {
		t.Fatalf("access.UserManager.AddUserRoles(%s, %s, %s) error = %v", user, role, sector, err)
	}
}

// makeCrewAccountAt is makeCrewAccount for a person with an address, held as the person
// typed it at a registration: nobody has confirmed it.
func makeCrewAccountAt(ctx context.Context, t *testing.T, db *initiator.SpannerDB, username accesstypes.User, email string) accesstypes.User {
	t.Helper()

	return writeCrewAccount(ctx, t, db, username, &email)
}

// writeCrewAccount writes the row of makeCrewAccount and makeCrewAccountAt, with the
// address when there is one.
func writeCrewAccount(ctx context.Context, t *testing.T, db *initiator.SpannerDB, username accesstypes.User, email *string) accesstypes.User {
	t.Helper()

	id, err := impulse.NewUUID()
	if err != nil {
		t.Fatalf("impulse.NewUUID: %v", err)
	}
	columns := map[string]any{"Id": id.String(), "Username": string(username), "CreatedAt": spanner.CommitTimestamp}
	if email != nil {
		columns["Email"] = *email
	}
	if _, err := db.Apply(ctx, []*spanner.Mutation{spanner.InsertMap("CrewSessionUsers", columns)}); err != nil {
		t.Fatalf("writing %s's crew account: %v", username, err)
	}

	return knownAs(t, username, id)
}

// decodeRows decodes a list response body into rows.
func decodeRows(t *testing.T, body []byte) []map[string]any {
	t.Helper()

	var rows []map[string]any
	if err := json.Unmarshal(body, &rows); err != nil {
		t.Fatalf("decodeRows: %v: %s", err, body)
	}

	return rows
}

// decodeRow decodes a single-resource response body into a row.
func decodeRow(t *testing.T, body []byte) map[string]any {
	t.Helper()

	var row map[string]any
	if err := json.Unmarshal(body, &row); err != nil {
		t.Fatalf("decodeRow: %v: %s", err, body)
	}

	return row
}

// rowsByID indexes list rows by their id key.
func rowsByID(t *testing.T, rows []map[string]any, key string) map[string]map[string]any {
	t.Helper()

	indexed := make(map[string]map[string]any, len(rows))
	for _, row := range rows {
		id, _ := row[key].(string)
		indexed[id] = row
	}

	return indexed
}

// idsOf returns the id values of list rows, sorted.
func idsOf(t *testing.T, rows []map[string]any) []string {
	t.Helper()

	ids := make([]string, 0, len(rows))
	for _, row := range rows {
		id, _ := row["id"].(string)
		ids = append(ids, id)
	}
	slices.Sort(ids)

	return ids
}

// cell reads one cell of a list row as T. A missing key or a value of another type
// is fatal, naming the key, the value and the row: it means the wire shape changed,
// and every later row would fail the same way, so the first message is the useful one.
func cell[T any](t *testing.T, row map[string]any, key string) T {
	t.Helper()

	raw, ok := row[key]
	if !ok {
		t.Fatalf("cell %q is missing from row %v", key, row)
	}
	value, ok := raw.(T)
	if !ok {
		t.Fatalf("cell %q = %v (%T), want %T, in row %v", key, raw, raw, value, row)
	}

	return value
}

// assertKeys asserts that a row contains exactly the wanted JSON keys.
func assertKeys(t *testing.T, row map[string]any, wantKeys []string) {
	t.Helper()

	got := slices.Sorted(maps.Keys(row))
	want := slices.Sorted(slices.Values(wantKeys))
	if !slices.Equal(got, want) {
		t.Errorf("response keys = %v, want %v", got, want)
	}
}

// assertStatus asserts the response status code, printing the body on mismatch.
func assertStatus(t *testing.T, gotStatus, wantStatus int, body []byte) {
	t.Helper()

	if gotStatus != wantStatus {
		t.Fatalf("status = %d, want %d: %s", gotStatus, wantStatus, body)
	}
}

// readColumn reads one column of one row directly from the database.
func readColumn[T any](ctx context.Context, t *testing.T, db *initiator.SpannerDB, table string, key spanner.Key, column string) T {
	t.Helper()

	row, err := db.Single().ReadRow(ctx, table, key, []string{column})
	if err != nil {
		t.Fatalf("ReadRow(%s): %v", table, err)
	}

	var value T
	if err := row.Columns(&value); err != nil {
		t.Fatalf("row.Columns(%s.%s): %v", table, column, err)
	}

	return value
}

// fieldResource names a field-level permission target.
func fieldResource(res accesstypes.Resource, tag string) accesstypes.Resource {
	return accesstypes.Resource(string(res) + "." + tag)
}

// withFields expands a resource grant to the resource plus the named fields.
func withFields(res accesstypes.Resource, fields ...string) []accesstypes.Resource {
	out := []accesstypes.Resource{res}
	for _, f := range fields {
		out = append(out, fieldResource(res, f))
	}

	return out
}

// sectorPath builds a sector-scoped console API path.
func sectorPath(sector, rest string) string {
	return consoleAPI + "/sectors/" + sector + "/" + rest
}

// portalPath builds a sector-scoped portal API path.
func portalPath(sector, rest string) string {
	return portalAPI + "/sectors/" + sector + "/" + rest
}

// opPath builds a consolidated-operation path under a sector.
func opPath(sector, rest string) string {
	return "/sectors/" + sector + "/" + rest
}

// The served stack: the full router over real auths, for the suites that need sessions,
// cookies, the XSRF handshake, the outlets' prefixes, or the droids key.

// served is one running instance of the application under test.
type served struct {
	server *httptest.Server
	// crew is the crew auth, whose cast a suite seeds.
	crew *crew.Auth
	// access is the crew auth's engine, members the members auth's.
	access  *access.Client
	members *access.Client
	stores  *testStores
	db      *initiator.SpannerDB
	// scheduler stands in for Google's keys behind the scheduled routes: a token it
	// mints for schedulerInvoker and a route's URL is what Cloud Scheduler presents.
	scheduler *scheduled.Fake
	// jobs is the job process's fake starter: what the scheduled cleanup started.
	jobs *jobs.Fake
	// live is the stack's one live service, in memory: it records every signal the
	// engines announce, the policy kind among them.
	live *live.Fake
	// tenants is the stack's tenant roster, started over the seeded sectors: a sector
	// an accepted invitation makes reaches it after the commit.
	tenants *resource.TenantRoster
	// mail records every message the two auths send (an invitation, an address
	// verification, a sign-up link, a sign-in code), so a suite follows the link or
	// enters the code the way a person does.
	mail *mail.Recorder
	// codeMu lets one sign-in at a time run its second factor on the stack, so the code
	// a browser reads from the recorder is the one its sign-in was sent, and trusted
	// holds, per outlet and persona, the token of the browser the persona asked to be
	// remembered at their first sign-in, which the next sign-in of theirs carries: a
	// persona signs in many times across a suite, as a person does from the browser
	// they remembered, and is mailed a code once (an address is sent three within
	// fifteen minutes).
	codeMu  sync.Mutex
	trusted map[string]*http.Cookie
}

// newServed provisions the database the way the bootstrap does (schema, the demo world,
// the personas, the members and the droid as accounts under their fixed ids, with the
// memberships held by those ids; both auths' roles are the embedded files the engines
// validate when the auths open), and serves the full router. Under the
// skipAuth build the members auth's directory is simulated and its login returns straight
// to the callback; without the tag the suite skips.
func newServed(ctx context.Context, t *testing.T) *served {
	t.Helper()

	return newServedAt(ctx, t, "")
}

// newServedAt is the served stack reporting version as the release it was built from
// (the configuration's APP_VERSION): a release such as 1.4.0 arms the session outlets'
// version check against the oldest answered release the generator program declares,
// and "" is dev, which checks nothing.
func newServedAt(ctx context.Context, t *testing.T, version string) *served {
	t.Helper()

	return newServedWith(ctx, t, servedOptions{version: version})
}

// servedOptions are what a suite varies about the served stack: the release it reports
// (newServedAt), and the persona provider the crew auth is configured with, nil for none,
// as every environment but the test environments is.
type servedOptions struct {
	version string
	persona *auth.Persona
	// namesTenants hands the crew auth the stack's roster as what names a sector, as
	// production's data level does, for a suite that reads the sector's name in a
	// message the auth mails.
	namesTenants bool
	// crewMailThrough answers the sender the crew auth mails through, given the
	// stack's recorder, for a suite that holds a message on its way to the mailbox; nil
	// sends straight to the recorder.
	crewMailThrough func(to mail.Sender) mail.Sender
	// crewEngineAsMembers hands the App the crew's permission engine as the members', for
	// the suite that proves the library refuses a portal request asked of another auth's
	// engine.
	crewEngineAsMembers bool
	// deleteRemoveTime is the time limit of a remove of a delete that takes rows
	// (testConfigurer.deleteRemoveTime), zero for the library's.
	deleteRemoveTime time.Duration
	// crewNotAdministered configures the crew auth's Workspace as one the fleet does not
	// administer (auth.Directory.Administered false), so a sign-in through it carries no
	// second factor of its own, for the suite that proves a sector's word for its
	// directory's second factor.
	crewNotAdministered bool
	// crewNoClient leaves the crew auth's directory without a client ID, as an environment
	// whose deployment gives it none, so neither of the crew's Google sign-ins is
	// registered, for the suite that proves they are then neither offered nor mounted.
	crewNoClient bool
	// membersNoClient leaves the members auth's directory without a client ID, so its one
	// sign-in is not registered and the portal offers none, for the suite that proves the
	// stack starts all the same.
	membersNoClient bool
	// oneTenantPerPerson has the App run a crew identity client that holds a person to
	// one sector (identity.WithOneTenantPerPerson), over the crew auth's engine and
	// session manager, for the suites that prove what the create-your-sector route and the
	// warning of opening a sector to its directory do in such an application. The crew
	// auth's own client, which its sign-in hooks run, is as Lodestar builds it.
	oneTenantPerPerson bool
}

// newServedWith is the served stack under the options.
func newServedWith(ctx context.Context, t *testing.T, opts servedOptions) *served {
	t.Helper()
	version := opts.version
	if !simulatedDirectory() {
		t.Skip("the portal signs in through a directory: run this suite with -tags skipAuth to simulate it")
	}

	db, err := prepareDatabase(ctx, t, migrationsSource, demoSeedSource)
	if err != nil {
		t.Fatal(err)
	}

	// One in-memory live service for the stack: both engines announce and watch the
	// policy kind through it, and the App subscribes and publishes through it.
	fake := live.NewFake()
	policySignal := identity.PolicySignal(fake)
	// The tenant roster as production's data level starts it, over the seeded sectors
	// and what each declares about who may enter it; the App's chart is filtered by its
	// copy of the declarations, and a sector or a declaration written through the API
	// reaches it after the commit.
	roster := app.NewSectorRoster(resource.NewSpannerClient(db.Client), resource.WithTenantSignals(fake))
	if err := roster.Start(ctx); err != nil {
		t.Fatalf("resource.TenantRoster.Start() error = %v", err)
	}

	// The server is allocated before the auths so each directory's callback and the
	// mailed links can name the server's own address.
	server := httptest.NewUnstartedServer(nil)
	t.Cleanup(server.Close)
	origin := "http://" + server.Listener.Addr().String()
	sent := &mail.Recorder{}
	var crewSender mail.Sender = sent
	if opts.crewMailThrough != nil {
		crewSender = opts.crewMailThrough(sent)
	}

	// Each auth's directory is given a client ID, since a registration with none is not
	// made; nothing reads its value under the simulated directory.
	crewClientID, membersClientID := "lodestar-test", "lodestar-test"
	if opts.crewNoClient {
		crewClientID = ""
	}
	if opts.membersNoClient {
		membersClientID = ""
	}
	crewAuth, err := crew.New(ctx, db.Client, &crew.Settings{
		CookieKey:      testCookieKey,
		SessionTimeout: servedSessionTimeout,
		LoginURL:       consoleLogin,
		DevicePage:     consoleDevice,
		Collection:     router.Collection(),
		Directory: auth.Directory{
			ClientID:     crewClientID,
			RedirectURL:  "http://" + server.Listener.Addr().String() + consoleAPI + "/user/google/callback",
			Connection:   "example",
			HostedDomain: "example.com",
			Administered: !opts.crewNotAdministered,
			GroupPrefix:  "crew-",
		},
		SignUpRedirectURL:  "http://" + server.Listener.Addr().String() + consoleAPI + "/user/" + crew.SignUpRegistration + "/callback",
		Persona:            personaSettings(opts.persona, "http://"+server.Listener.Addr().String()+consoleAPI+"/user/"+crew.PersonaRegistration+"/callback"),
		ChangeSignal:       policySignal,
		TenantDeclarations: app.NewSectorDeclarationReader(),
		TenantDirectories:  app.NewSectorDirectoryReader(),
		TenantMaker:        app.NewSectorMaker(roster, fake),
		Mail:               auth.Mail{Sender: crewSender, LoginURL: origin + consoleLogin},
	})
	if err != nil {
		t.Fatalf("crew.New() error = %v", err)
	}
	t.Cleanup(func() {
		if err := crewAuth.Close(); err != nil {
			t.Errorf("crew.Auth.Close() error = %v", err)
		}
	})
	if opts.namesTenants {
		crewAuth.Session().SetTenantNames(roster)
	}

	membersAuth, err := members.New(ctx, db.Client, &members.Settings{
		CookieKey:      testCookieKey,
		SessionTimeout: servedSessionTimeout,
		LoginURL:       portalLogin,
		Collection:     router.Collection(),
		Directory: auth.Directory{
			ClientID:     membersClientID,
			RedirectURL:  "http://" + server.Listener.Addr().String() + portalAPI + "/user/directory/callback",
			Connection:   "example",
			HostedDomain: "example.com",
			Administered: true,
			GroupPrefix:  "members-",
		},
		ChangeSignal:       policySignal,
		TenantDeclarations: app.NewSectorDeclarationReader(),
		Mail:               auth.Mail{Sender: sent, LoginURL: origin + portalLogin},
	})
	if err != nil {
		t.Fatalf("members.New() error = %v", err)
	}
	t.Cleanup(func() {
		if err := membersAuth.Close(); err != nil {
			t.Errorf("members.Auth.Close() error = %v", err)
		}
	})

	// The cast's accounts, each under its fixed id as the bootstrap creates them: the
	// personas with their passwords, the members and the droid service account without
	// one. The roles are held by those ids (provisionDemoAccess).
	identities, err := loadIdentities()
	if err != nil {
		t.Fatal(err)
	}
	crewAPI := crewAuth.Session().API()
	for i := range identities.Users {
		user := &identities.Users[i]
		password := user.Password
		if _, err := crewAPI.CreateSessionUser(ctx, &session.CreateUserRequest{ID: impulse.NullUUIDFromUUID(user.ID), Username: string(user.User), Password: &password}); err != nil {
			t.Fatalf("CreateSessionUser(%s) error = %v", user.User, err)
		}
	}
	for _, account := range identities.ServiceAccounts {
		if _, err := crewAPI.CreateSessionUser(ctx, &session.CreateUserRequest{ID: impulse.NullUUIDFromUUID(account.ID), Username: string(account.User)}); err != nil {
			t.Fatalf("CreateSessionUser(%s) error = %v", account.User, err)
		}
	}
	for _, member := range identities.Members {
		if _, err := membersAuth.Session().API().CreateSessionUser(ctx, &session.CreateUserRequest{ID: impulse.NullUUIDFromUUID(member.ID), Username: string(member.User)}); err != nil {
			t.Fatalf("CreateSessionUser(member %s) error = %v", member.User, err)
		}
	}
	if err := provisionDemoAccess(ctx, crewAuth.Access(), membersAuth.Access()); err != nil {
		t.Fatal(err)
	}
	if err := seedDemoGroupPasses(ctx, db); err != nil {
		t.Fatal(err)
	}
	// The droid service account's key, seeded as its token the way the App's Start
	// seeds the configured one: the account is found by its username.
	if err := crewAuth.Handlers().SeedToken(ctx, droidUser, crew.DroidsOutlet, droidsAPIKey); err != nil {
		t.Fatalf("crew.Handlers.SeedToken() error = %v", err)
	}

	stores := newTestStores()
	keys := scheduled.NewFake()
	starter := jobs.NewFake()
	var membersEngine access.Controller = membersAuth.Access()
	if opts.crewEngineAsMembers {
		membersEngine = crewAuth.Access()
	}
	// Where the stack holds a person to one sector, the App runs a crew identity client
	// built as the crew auth builds its own, with the rule beside it.
	var crewIdentity *crewidentity.Client
	if opts.oneTenantPerPerson {
		_, sectorAdministrators := crew.AdministratorRoles()
		crewIdentity, err = crewidentity.NewClient(crewAuth.Access(), crewAuth.Session().API(), app.NewSectorMaker(roster, fake), identity.WithAdministratorRoles(sectorAdministrators), identity.WithOneTenantPerPerson())
		if err != nil {
			t.Fatalf("crewidentity.NewClient() with one tenant per person: %v", err)
		}
	}
	a := app.New(&testConfigurer{
		db:               db,
		access:           crewAuth.Access(),
		membersAccess:    membersEngine,
		crewAuth:         crewAuth,
		membersAuth:      membersAuth,
		stores:           stores,
		live:             fake,
		version:          version,
		scheduler:        scheduled.NewGuard(schedulerInvoker, keys),
		jobs:             starter,
		tenants:          roster,
		declarations:     roster.Declarations,
		crewIdentity:     crewIdentity,
		deleteRemoveTime: opts.deleteRemoveTime,
	})
	server.Config.Handler = router.New(a, router.AppHooks(a))
	server.Start()

	return &served{server: server, crew: crewAuth, access: crewAuth.Access(), members: membersAuth.Access(), stores: stores, db: db, scheduler: keys, jobs: starter, live: fake, tenants: roster, mail: sent, trusted: map[string]*http.Cookie{}}
}

// seedCrewAccount makes an account of the crew's on the served stack through the session
// library's API, as the bootstrap makes the cast's: with no password and no role, for a
// person who has not signed in, and with the address given when there is one, which
// nobody has confirmed. Nobody creates an account for someone else through the
// application, where a person comes in by an invitation; a suite that needs an account
// nobody has signed in to makes one here, and gives it its roles through the generated
// methods. It answers the account's id.
func (s *served) seedCrewAccount(ctx context.Context, t *testing.T, username string, email *string) impulse.UUID {
	t.Helper()

	id, err := s.crew.Session().API().CreateSessionUser(ctx, &session.CreateUserRequest{Username: username, Email: email})
	if err != nil {
		t.Fatalf("CreateSessionUser(%s) error = %v", username, err)
	}

	return id
}

// personaSettings is the crew auth's persona settings for the stack: none when no
// provider is configured, else the provider with the stack's own callback.
func personaSettings(p *auth.Persona, callback string) auth.Persona {
	if p == nil {
		return auth.Persona{}
	}

	return auth.Persona{Issuer: p.Issuer, ClientID: p.ClientID, RedirectURL: callback}
}

// schedulerInvoker is the invoker identity the served stack's scheduled routes admit, as
// the stack names it in APP_SCHEDULER_INVOKER on Cloud Run.
const schedulerInvoker = "lodestar-scheduler@lodestar.iam.gserviceaccount.com"

// outletXSRF names the XSRF cookie each session-serving outlet's auth issues: the browser
// on an outlet echoes that auth's cookie, as the outlet's web app does.
var outletXSRF = map[string]string{
	consoleAPI: crew.XSRFCookie,
	portalAPI:  members.XSRFCookie,
}

// outletTrusted names the cookie a remembered browser carries its trusted-device token
// in, per session-serving outlet: the auth's session cookie's name followed by -trusted,
// as the session library names it.
var outletTrusted = map[string]string{
	consoleAPI: crew.Name + "-trusted",
	portalAPI:  members.Name + "-trusted",
}

// browser is one browser's view of the served application on one session-serving
// outlet: a cookie jar and the XSRF token the session middleware issued into it.
type browser struct {
	t      *testing.T
	base   string
	prefix string
	xsrf   string
	client *http.Client
	// trusted is the cookie a remembered browser carries its trusted-device token in.
	trusted string
	// served is the stack the browser is on, whose recorder holds the code a sign-in
	// waits for.
	served *served
}

func newBrowser(t *testing.T, s *served, prefix string) *browser {
	t.Helper()

	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}

	xsrf, ok := outletXSRF[prefix]
	if !ok {
		t.Fatalf("no auth issues an XSRF cookie on %s", prefix)
	}

	return &browser{t: t, base: s.server.URL, prefix: prefix, xsrf: xsrf, client: &http.Client{Jar: jar}, trusted: outletTrusted[prefix], served: s}
}

// login posts the credentials to the outlet's password login route and returns the status.
func (b *browser) login(ctx context.Context, user, password string) (status int, body []byte) {
	b.t.Helper()

	credentials, err := json.Marshal(map[string]string{"username": user, "password": password})
	if err != nil {
		b.t.Fatal(err)
	}

	return b.do(ctx, http.MethodPost, b.prefix+"/user/password/login", credentials)
}

// signIn primes the XSRF handshake and signs a persona in on the console the way a
// person does, failing the test on refusal: the password, then the second factor the
// auth's sign-in setting requires. The persona's first sign-in on the stack enters the
// sign-in code read from the mail the auth sent and asks for the browser to be
// remembered; every later sign-in of theirs carries that browser's token
// (served.trusted), so it is the remembered browser and is not asked.
func (b *browser) signIn(ctx context.Context, user string) {
	b.t.Helper()

	s := b.served
	s.codeMu.Lock()
	defer s.codeMu.Unlock()
	key := b.prefix + " " + user
	if cookie := s.trusted[key]; cookie != nil {
		b.remember(cookie)
	}
	if status, body := b.do(ctx, http.MethodGet, b.prefix+"/user/session", nil); status != http.StatusOK {
		b.t.Fatalf("GET %s/user/session before login: status %d: %s", b.prefix, status, body)
	}
	status, body := b.login(ctx, user, personaPassword)
	if status != http.StatusOK {
		b.t.Fatalf("login %s: status %d: %s", user, status, body)
	}
	if heldForFactor(b.t, body) {
		b.secondFactorLocked(ctx, user, true)
		s.trusted[key] = b.trustedCookie()
	}
}

// heldForFactor reads a password login's answer: whether the sign-in waits for the
// second factor (mfaIsRequired).
func heldForFactor(t *testing.T, body []byte) bool {
	t.Helper()

	var answer struct {
		MFAIsRequired bool `json:"mfaIsRequired"`
	}
	if err := json.Unmarshal(body, &answer); err != nil {
		t.Fatalf("decoding the login's answer: %v: %s", err, body)
	}

	return answer.MFAIsRequired
}

// remember puts a remembered browser's trusted-device cookie, as its jar holds it, into
// this browser's jar: the person signs in again from the browser they asked to be
// remembered.
func (b *browser) remember(cookie *http.Cookie) {
	b.t.Helper()

	site, err := url.Parse(b.base)
	if err != nil {
		b.t.Fatal(err)
	}
	b.client.Jar.SetCookies(site, []*http.Cookie{cookie})
}

// trustedCookie is the trusted-device cookie this browser's jar holds, or nil when the
// person never asked for the browser to be remembered.
func (b *browser) trustedCookie() *http.Cookie {
	b.t.Helper()

	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, b.base+b.prefix+"/user/session", http.NoBody)
	if err != nil {
		b.t.Fatal(err)
	}
	for _, cookie := range b.client.Jar.Cookies(req.URL) {
		if cookie.Name == b.trusted {
			return cookie
		}
	}

	return nil
}

// pendingSignIn is the pending route's answer as the login page reads it: why the
// sign-in waits, and for the second factor, the state of the sign-in code.
type pendingSignIn struct {
	Reason    string   `json:"reason"`
	Email     string   `json:"email"`
	Factors   []string `json:"factors"`
	EmailCode *struct {
		CodeEmail   string `json:"codeEmail"`
		EnrollEmail bool   `json:"enrollEmail"`
		CodeSent    bool   `json:"codeSent"`
	} `json:"emailCode"`
}

// pending reads the sign-in this browser waits on.
func (b *browser) pending(ctx context.Context) *pendingSignIn {
	b.t.Helper()

	status, body := b.do(ctx, http.MethodGet, b.prefix+"/user/pending", nil)
	if status != http.StatusOK {
		b.t.Fatalf("GET %s/user/pending: status %d: %s", b.prefix, status, body)
	}
	pending := &pendingSignIn{}
	if err := json.Unmarshal(body, pending); err != nil {
		b.t.Fatalf("decoding the pending sign-in: %v: %s", err, body)
	}

	return pending
}

// codeSubject finds the sign-in code in a code message's subject ("Your Lodestar
// sign-in code is 483 920").
var codeSubject = regexp.MustCompile(`\b(\d{3}) (\d{3})\b`)

// factorAddress is the address a persona gives for the sign-in code when they hold
// none: the personas sign in by their job word and carry no address until they give one.
func factorAddress(user string) string {
	return user + "@mail.example"
}

// secondFactor completes the second factor this browser's sign-in waits for, the way
// the login page does once the password admitted the person (or a directory the fleet
// does not administer): the address for the code where the person holds none, the code
// asked for and read from the mail the auth sent, and the code verified without asking
// for the browser to be remembered (the remembered sign-in runs through
// secondFactorLocked). A sign-in the fleet's directory attested for never waits here.
// One sign-in at a time runs its factor on the stack.
//
// Demonstrates: auth.second-factor.
func (b *browser) secondFactor(ctx context.Context, user string) {
	b.t.Helper()

	b.served.codeMu.Lock()
	defer b.served.codeMu.Unlock()
	b.secondFactorLocked(ctx, user, false)
}

// secondFactorLocked is secondFactor for a caller holding the stack's factor lock.
func (b *browser) secondFactorLocked(ctx context.Context, user string, remember bool) {
	b.t.Helper()

	if status, body := b.enterCodeLocked(ctx, user, remember); status != http.StatusOK {
		b.t.Fatalf("verifying the sign-in code of %s: status %d: %s", user, status, body)
	}
}

// enterCode is secondFactor for a sign-in the code does not finish: it asks for the
// code, reads it from the mail and enters it, and answers what entering it was answered,
// for the caller to judge. The code itself is right; what it would complete is refused.
func (b *browser) enterCode(ctx context.Context, user string) (status int, body []byte) {
	b.t.Helper()

	b.served.codeMu.Lock()
	defer b.served.codeMu.Unlock()

	return b.enterCodeLocked(ctx, user, false)
}

// enterCodeLocked is enterCode for a caller holding the stack's factor lock.
func (b *browser) enterCodeLocked(ctx context.Context, user string, remember bool) (status int, body []byte) {
	b.t.Helper()

	pending := b.pending(ctx)
	if pending.Reason != string(sessioninfo.PendingMFA) || pending.EmailCode == nil {
		b.t.Fatalf("the sign-in of %s waits for %+v, want the second factor with the sign-in code offered", user, pending)
	}
	code := b.askCodeLocked(ctx, pending.EmailCode.EnrollEmail, factorAddress(user))
	verify, err := json.Marshal(map[string]any{"code": code, "rememberDevice": remember})
	if err != nil {
		b.t.Fatal(err)
	}

	return b.do(ctx, http.MethodPost, b.prefix+"/user/pending/code/verify", verify)
}

// sentCode asks for the sign-in code, giving the address first where the person holds
// none, and reads the code from the message the auth sent. One sign-in at a time asks
// on the stack, so the message read is this sign-in's.
func (b *browser) sentCode(ctx context.Context, enroll bool, address string) string {
	b.t.Helper()

	b.served.codeMu.Lock()
	defer b.served.codeMu.Unlock()

	return b.askCodeLocked(ctx, enroll, address)
}

// askCodeLocked is sentCode for a caller holding the stack's factor lock.
func (b *browser) askCodeLocked(ctx context.Context, enroll bool, address string) string {
	b.t.Helper()

	s := b.served
	before := len(s.mail.Messages())
	if enroll {
		give, err := json.Marshal(map[string]string{"email": address})
		if err != nil {
			b.t.Fatal(err)
		}
		if status, body := b.do(ctx, http.MethodPost, b.prefix+"/user/pending/email", give); status != http.StatusOK {
			b.t.Fatalf("giving %s for the sign-in code: status %d: %s", address, status, body)
		}
	} else if status, body := b.do(ctx, http.MethodPost, b.prefix+"/user/pending/code", nil); status != http.StatusOK {
		b.t.Fatalf("asking for the sign-in code: status %d: %s", status, body)
	}
	for _, m := range s.mail.Messages()[before:] {
		if match := codeSubject.FindStringSubmatch(m.Subject); match != nil {
			return match[1] + match[2]
		}
	}
	b.t.Fatalf("no sign-in code was mailed after the request (%d messages before)", before)

	return ""
}

// session reads the session route as this browser.
func (b *browser) session(ctx context.Context) map[string]any {
	b.t.Helper()

	status, body := b.do(ctx, http.MethodGet, b.prefix+"/user/session", nil)
	if status != http.StatusOK {
		b.t.Fatalf("session: status = %d: %s", status, body)
	}
	var info map[string]any
	if err := json.Unmarshal(body, &info); err != nil {
		b.t.Fatalf("decoding session: %v", err)
	}

	return info
}

// droid issues one request as a droid carrying the bearer token (empty for an
// unauthenticated probe).
func droid(ctx context.Context, t *testing.T, s *served, token, method, path string, body []byte) (status int, respBody []byte) {
	t.Helper()

	resp := droidResponse(ctx, t, s, token, method, path, body)
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}

	return resp.StatusCode, respBody
}

// droidResponse is droid returning the whole response, for a suite that reads the
// token check's challenge; the caller closes the body.
func droidResponse(ctx context.Context, t *testing.T, s *served, token, method, path string, body []byte) *http.Response {
	t.Helper()

	req, err := http.NewRequestWithContext(ctx, method, s.server.URL+path, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}

	return resp
}

// do issues one request as this browser, carrying its cookies and XSRF token.
func (b *browser) do(ctx context.Context, method, path string, body []byte) (status int, respBody []byte) {
	b.t.Helper()

	resp := b.doResponse(ctx, method, path, body)
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		b.t.Fatal(err)
	}

	return resp.StatusCode, respBody
}

// doResponse issues one request as this browser and returns the whole response, for
// suites that read headers; the caller closes the body.
func (b *browser) doResponse(ctx context.Context, method, path string, body []byte) *http.Response {
	b.t.Helper()

	return b.doWith(ctx, method, path, body, nil)
}

// doWith is doResponse with extra request headers, for a suite that speaks as a browser
// application built from a release (X-Api-Version); the caller closes the body.
func (b *browser) doWith(ctx context.Context, method, path string, body []byte, headers map[string]string) *http.Response {
	b.t.Helper()

	req, err := http.NewRequestWithContext(ctx, method, b.base+path, bytes.NewReader(body))
	if err != nil {
		b.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if token := b.xsrfToken(); token != "" {
		req.Header.Set("X-XSRF-TOKEN", token)
	}
	for name, value := range headers {
		req.Header.Set(name, value)
	}

	resp, err := b.client.Do(req)
	if err != nil {
		b.t.Fatal(err)
	}

	return resp
}

// redirect issues one GET as this browser without following redirects and returns the
// status and the Location header. target is a path on the server or an absolute URL.
func (b *browser) redirect(ctx context.Context, target string) (status int, location string) {
	b.t.Helper()

	if !strings.HasPrefix(target, "http") {
		target = b.base + target
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, http.NoBody)
	if err != nil {
		b.t.Fatal(err)
	}
	client := &http.Client{Jar: b.client.Jar, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	resp, err := client.Do(req)
	if err != nil {
		b.t.Fatal(err)
	}
	defer resp.Body.Close()
	if _, err := io.Copy(io.Discard, resp.Body); err != nil {
		b.t.Fatal(err)
	}

	return resp.StatusCode, resp.Header.Get("Location")
}

// xsrfToken returns the XSRF cookie the session middleware issued, or empty before the
// first response.
func (b *browser) xsrfToken() string {
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, b.base+b.prefix+"/user/session", http.NoBody)
	if err != nil {
		b.t.Fatal(err)
	}
	for _, cookie := range b.client.Jar.Cookies(req.URL) {
		if cookie.Name == b.xsrf {
			return cookie.Value
		}
	}

	return ""
}

// provesGrant names the conditional grant a test case proves. It parses the auth's
// embedded role file (crew.Roles() or members.Roles()) and fails unless a grant for the
// role, permission, and resource carries exactly that condition text, so a case whose
// grant is gone or reworded fails here even when nobody ran impulse check, whose
// conditions-proven check reads these calls to find the conditional grants no case names.
// Write the arguments as literals: the check reads them from the source.
func provesGrant(t *testing.T, roles access.RoleFile, role accesstypes.Role, permission accesstypes.Permission, res accesstypes.Resource, condition string) {
	t.Helper()

	config, err := roles.Parse()
	if err != nil {
		t.Fatalf("access.RoleFile.Parse() error = %v", err)
	}
	var conditions []string
	for _, r := range slices.Concat(config.Roles.Global, config.Roles.Domain) {
		if r.Name != role {
			continue
		}
		for _, g := range r.Permissions[permission] {
			if g.Resource != res {
				continue
			}
			if g.Condition == condition {
				return
			}
			conditions = append(conditions, g.Condition)
		}
	}
	t.Fatalf("no %s grant of the %s role on %s carries the condition %q (the role file's conditions there: %q); the case proves a grant the file no longer carries", permission, role, res, condition, conditions)
}

// crewPolicyChanged is the mutation that writes the changed row of a place of the crew's
// permission store, with the commit's timestamp, as the store writes it beside every
// permission row it writes: a test that writes a role, a group, a place in a group or a
// role on a record past the store writes this row with it, in the same commit, so an
// engine that holds the store's rows by place reads the place again.
func crewPolicyChanged(kind, axis, domain string) *spanner.Mutation {
	return spanner.InsertOrUpdateMap("CrewPolicyChanges", map[string]any{"Kind": kind, "Axis": axis, "DomainId": domain, "ChangedAt": spanner.CommitTimestamp})
}

// domainUser is the mutation that writes a row of the crew's table of each sector's people,
// with its period, as the store writes it beside the row it follows: a test that writes a
// role, a place or a role on a record past the store writes this row with it.
func domainUser(row *access.DomainUser) *spanner.Mutation {
	return spanner.InsertOrUpdateMap("CrewDomainUsers", map[string]any{
		"Kind": row.Kind, "Axis": row.Axis, "DomainId": row.Domain, "UserId": string(row.User), "GroupId": string(row.Group), "Role": string(row.Role),
		"Resource": row.Resource, "RecordId": row.Record, "StartsAt": row.Period.StartPtr(), "EndsAt": row.Period.EndPtr(),
	})
}
