# Testing this library

The suite is layered. Each layer answers a different question, and a change is usually
proven at more than one of them. Pick the layer by what could go wrong, not by where the
code lives.

## The layers

**Seam suite** (`internal/e2e`). Runs the library the way an application does: a public
session type mounted on a chi router, real cookies over an HTTPS test server, and the
public PostgreSQL and Spanner storage on the shipped migrations. One scenario per security
invariant. Add a scenario when a property only holds if several layers agree, such as "the
old cookie is dead after the end". The Auth scenarios run password and WorkOS sign-in on
one `Auth` against a fake WorkOS code exchange (`TestAuthSeams_PasswordAndWorkOS`), and
Azure and Google sign-in against `oidctest.FakeIDP` (`TestAuthSeams_AzureAndGoogle`,
production verifiers only, so not under `skipAuth`), and the sign-in rules shape by rule
(`TestAuthSeams_SignInRules`: each scenario registers the two methods in the shape it
needs, a `rulesShape`, against a fake Microsoft identity platform and a fake Google, and
runs the standard account rule under each choice made for a method (open to sign-up, or invite only), a custom rule beside it, the organization slots, the
policy at every start and the provider-initiated logout across tenants), and the machine
outlets (`TestAuthSeams_MachineTokens`: a program's bearer calls on two outlets beside
the browser's session, the token page, the device flow through the person's approval,
the rotation and the reuse), each on both backends
(`backends_test.go`: a `backend[Tx]` prepares the database, builds the store and reaches
the application's own tables), so the rules an application gives the `Auth` are exercised
typed to each backend's transaction. Their account rules and sign-in policy can take the
transaction (`hooks.resolveTx`, `hooks.policyTx`) to write and read the application's own
tables (`PartnerMembers`, `SignInAttempts`, from `testdata/<backend>` over the shipped
schema), which is how the scenarios prove a hook's write survives a refusal and a policy
reads what the sign-in's resolver wrote in the same transaction. Both applications carry
custom session and user data through the store's one configuration of each
(`withCustomData`), so the resolver typed to the backend's transaction and the tables
`testdata/<backend>/000002_CustomData` runs on both. A `Preauth` carries custom session
data on both backends too (`TestPreauthSeams_CustomSessionData`, over the base set and
`testdata/preauth/<backend>`). Needs Docker.

**Public surface** (`surface_test.go` in the root package). One scenario table runs
against `Preauth` and `Auth` (with password and WorkOS sign-in registered on it), built
through their constructors, with real cookies and a mocked store. It exists because
the types satisfy `basesession.Handlers` through
delegates, and a delegate forwarded to the wrong base method compiles. Add a scenario
whenever a handler or middleware is added to the shared interface.

**Auth unit tests** (`auth_test.go`, `auth_methods_test.go` in the root package). The
Auth's flows against a mocked store, generic over a `mockTx` transaction type as a real
store is over its driver's. The fixture registers password sign-in with `PasswordSignIn`;
a test registers an external method over a mocked authenticator through its package's
`Config.Authenticator` (`azure.SignIn`, `google.SignIn`, `workos.SignIn`), the same
registration path production takes with the real one, so every flow test wires its
handler from the value the registration returned and the registration rules apply to it.
A sign-in is one `SignIn` call on the store (`expectSignIn`), which asserts that the call
carries the `Auth`'s policy and, for an external identity, its method's resolver; the
callback tests run that resolver to prove it decodes the verified claims into the method's
identity type. The registration rules themselves (a registration name twice or missing, a
method once the Auth is in use, an external registration without an account rule) are a
table of panics in `TestAuth_RegistrationRefused`; the handler sets of the method types
are asserted at compile time in `auth_methods_test.go`.

**Session core** (`internal/sessioncore`). The machinery the root package builds its
session types on has its own unit tests: the custom data type checks
(`customdata_test.go`) and the table-name options (`tablenames_test.go`).

**Engine** (`internal/basesession`). The shared middleware and the impersonation
lifecycle against mocked store and cookies. This is where a rule is exercised in its
branches: every refusal, every ordering, every failure mode.

**Storage contract** (`sessionstorage`). The public store over a generated mock of the
driver interface. Proves the mapping between public and driver types and that errors
propagate.

**Driver conformance** (`sessionstorage/internal/drivertest`). One case table, run by
both driver packages through a small `Harness`. A case added here runs against PostgreSQL
and Spanner containers; a case that passes on one backend and fails on the other is the
divergence the suite exists to catch. Driver behavior that is not impersonation still
lives in each driver's own `*_test.go`, which is where new conformance tables should be
carved from next. Needs Docker.

The users cases (`RunAuth`) apply the shipped migration sets as an application would:
the base set, the impersonation set and the auth set. They give the application's
hooks a `HookTx`, which each
harness adapts to its backend's transaction, so a case can have the resolver, the policy
and the custom session data resolver write and read rows as an application does. Those
cases prepare the `AuthWithAppTables` schema: the shipped auth migrations plus
the driver package's `testdata/auth_test/app_tables` fixture (`HookRecords` and a
`SessionCustomData` table). This is where a difference in transaction visibility between
the backends shows up: Spanner's buffered writes are invisible to later reads in the same
transaction, PostgreSQL's are not.

**Verifiers** (`azure`, `google`, `workos`). Real
login round trips against `internal/oidctest.FakeIDP`, which signs real RS256 tokens (`NewFakeIDP` serves one issuer at its root, as Google does; `NewFakeEntra` serves discovery per tenant and Microsoft's shared endpoints, whose documents name the issuer with a placeholder; `Rotate` rolls its key over, `Mint` mints a token under any key or algorithm, and `KeyFetches` counts the key set's reads), and,
for WorkOS, against a fake code exchange. Both build tags are
tested: the production verifier under the default tag and the `skipAuth` simulator under
its own. Under `skipAuth` each simulator takes the person and the roles from the pick the
login route put into the registration's state cookie, and refuses a state cookie that
names nobody (`no_oidc_cookie`); two logins in one process sign in two people. The Google
groups lookup has the same split: the Cloud Identity Groups API adapter under the default
tag and, under `skipAuth`, the simulated directory that answers the groups of the roles
the address named; `google/rolesync_skipAuth_test.go` proves the role sync reads those
simulated groups as exactly those roles, so a directory-run Google auth can be signed in
to in development. The simulation stands in for a package's own verifier alone:
`auth_configured_verifier_test.go` in the root package proves that the mark follows the
verifier's type, and that a Google registration given a verifier of another type asks
Google for the groups in every build.

**The development sign-in** (`internal/e2e`, `auth_development_signin_test.go` under
`skipAuth` and `auth_development_signin_normal_test.go` without it, on both backends).
In a development build a provider's button opens the development sign-in page, where a
developer picks a person or types a name, and a script or a test names the person in the
login route's address:

    GET <prefix>/user/<registration>/login?as=<person>&roles=<role>,<role>&returnUrl=<path>

`roles` is read only on a registration whose directory gives the roles, and may be
repeated or hold a list with commas; `sessiontest.Browser.SignInThroughDirectory` builds
this address. The scenarios prove the page's lists, who is in each and its words, that any
name is signed in by the rules a real sign-in passes, the role boxes and the ticks they
remember, that a method whose configuration sets a verifier of another type goes to its
provider, and that nothing is read from the environment. Two shapes of Auth carry them,
since a registration whose directory gives the roles stands alone on its Auth. Without the
tag the login route answers its redirect to the provider whatever `as` and `roles` hold,
and sets no cookie beside the state cookie. Not covered: a person linked under a name
other than their account's username. A simulated verifier derives who the provider says a
person is from the name it is given, and a person's button gives the account's username,
so an account first reached by typing another name that matched it (its address, on
Google) is linked under that name, and its button then presents another; typing the first
name again signs them in.

## Conventions

- **Case table and a shared runner.** No chains of ad hoc `t.Run` calls. Name cases as
  the sentence a reviewer would say: what is done and what must be true.
- **Assert the error class, not just its presence.** A security test that only checks
  `err != nil` cannot tell a refusal from a server error. Use `httpio.HasForbidden`,
  `HasUnauthorized`, `HasBadRequest`, or `errors.Is` against a sentinel. `wantErr bool`
  alone is for plumbing tests.
- **Assert the effect a caller observes.** A status code, a body, a cookie on the
  response, a row in the database, an event delivered to the hook. A mock expectation
  proves a call was made, which is weaker.
- **Fixtures come from the shipped schema.** Container tests apply the migrations under
  `schema/`. A fixture directory holds only what the shipped schema does not: seeded rows
  and test-only tables.
- **Shared helpers live in importable packages.** `internal/testkey` holds the cookie
  master key every suite uses; `internal/oidctest` the fake identity provider and cookie
  client; `sessionstorage/internal/drivertest` the driver cases. These are ordinary
  packages so tests in any package can import them; the linter grants them the same
  allowances as `_test.go` files.
- **Prove a new test can fail.** Before committing a regression test, break the code it
  guards and watch it fail, then restore. A test that passes on the bug is worse than
  none, because it is trusted.
- **Update the invariant matrix.** `docs/security-invariants.md` names each property and
  the test that proves it. A change to sessions, cookies or impersonation updates the row
  it affects.

## Running

```sh
go test ./...                                   # everything, needs Docker for the containers
go test -tags skipAuth ./...                    # the development authenticator
go test -tags insecurecookie ./...              # the development cookie configuration
go test -run TestSeams ./internal/e2e           # the seam suite alone
go test -run TestAuthSeams ./internal/e2e       # the Auth seam scenarios
go test -run TestImpersonation ./sessionstorage/internal/...   # driver conformance
go test -run TestAuth ./sessionstorage/internal/...        # users, identities and auth events conformance
```

CI runs the suite with the race detector under the default, `skipAuth`, `insecurecookie`
and `skipAuth,insecurecookie` tags, and writes a per-package coverage table to the job
summary.
