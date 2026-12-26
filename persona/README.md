# persona

The persona sign-in for test environments, as a Go module a host application mounts.

A test environment of an application (a pull-request environment, or the test
environment itself) seeds a cast of personas: accounts with names, addresses and roles
that exercise the application's screens. Nobody can sign in as them through a real
identity provider, because they are not real people. This module is the OpenID Connect
provider that signs a person in as one of them, after the host has signed the person in
as themselves and said they may enter that application.

The host is the origin of record. It knows the applications, their deploy identities and
who may enter them. The module owns everything else: the registrations the deploys send,
the protocol's state between requests, the picker page, and the log of who signed in as
which persona into which environment.

## How a sign-in runs

1. A deploy of the application registers its environment: the callback addresses of the
   sites it serves and the cast it seeded. It authenticates with a Google identity token
   for the host's issuer, so the deploy identity is the token's verified service account.
2. The application's login page offers the persona method. The session library's
   generic OpenID Connect method (`github.com/impulseframework/impulse/session/oidc`) sends the browser to
   the host's authorize endpoint as a public client, with PKCE's S256 proof. A sign-in that
   sends no code challenge, or asks for the plain proof, by name or by naming no method
   beside its challenge, is sent back to the application with `invalid_request` before
   anything is stored.
3. The host's session middleware runs ahead of the module. A browser with no session goes
   to the host's login page and comes back. The module asks the host whether this person
   may enter this application; a no is the end of it.
4. The picker shows the cast; a pick, or a `login_hint` naming a persona, completes the
   request. The browser returns to the application with a code, the application exchanges
   it for an ID token, and the token's subject is the persona's login. The application
   links or creates its account from there as it does for any provider. A code is
   exchanged once: of two exchanges of one code at the same moment, one gets the tokens
   and the other is refused.

A sign-in belongs to the browser that started it. The authorize endpoint sets a cookie in
that browser, 32 random bytes that last as long as the request (ten minutes), `HttpOnly`
and `SameSite=Lax`; the request keeps only the value's SHA-256. Under an https issuer the
cookie is `__Host-persona-signin-<request id>`, `Secure`, for the path `/` and with no
`Domain`: a name a browser takes only from the host itself, so a page on another host of
the same site cannot set it. Under an http issuer, which `AllowInsecureIssuer` admits for
development, it is `persona-signin-<request id>` on the issuer's path. The picker refuses
a pick from any other browser, once the host has admitted the person, with "This sign-in
was started in another browser. Start again from the application." The provider's callback
hands the code only to the starting browser, and only while the host says it is signed in
as the person who picked; any other browser gets the answer every browser got before the
pick, a sign-in not finished. So a link to someone else's sign-in, opened by a person who
may enter, completes nothing.

## Mounting it in the host

```go
store := spannerstore.New(spannerClient, secretKeys)
deployers, err := persona.NewGoogleDeployers(ctx)
if err != nil {
	return err
}
svc, err := persona.New(ctx, host, store, &persona.Config{
	Issuer:    "https://control.example.com/persona",
	Actor:     actorFromRequest,
	LoginURL:  "/login",
	Deployers: deployers,
})
if err != nil {
	return err
}
router.Mount("/persona", svc.Handler())
```

- `Issuer` is the provider's URL: the host's base URL plus the mount path. Applications
  configure it as the method's issuer, and the discovery document is served under it.
- `host` implements `persona.Host`: `ApplicationByClient` resolves the client ID root
  the host minted when it created an application to the application and the deploy
  identities allowed to register for it; `MayEnter` says whether the signed-in person may
  enter that application's test environments.
- `Actor` reads the signed-in person from a request. The handler must stay mounted under
  the middleware that starts the host's session: the picker reads the person, and so does
  the provider's callback before it hands out a code. The picker sends a browser without
  a session to `LoginURL` with a `returnUrl` query parameter and expects to be returned
  there.
- `Deployers` verifies the bearer token a deploy presents. `GoogleDeployers` accepts the
  identity tokens Google issues to service accounts, with the issuer as the audience.
- `Expiry` (default seven days) is how long a registration stands without a refresh; a
  redeploy refreshes it, and `Sweep` removes what has lapsed. Run `Sweep` on a schedule.
- `AllowInsecureIssuer` admits an http issuer and http callback addresses, for local
  development only.

Beside the mounting, the host does two things by hand:

1. It passes its secret keys to `spannerstore.New(client, keys)`: the `resource.SecretKeys`
   its own resource client is built with (`resource.WithSecretKeys`). The store seals the
   signing keys under them; a store given none refuses to add a signing key.
2. It names `spannerstore.SecretHolders()` among its migrate command's `SecretHolders`,
   beside its own resources' holders, so a retirement of a version of the application
   secret (`-retire-secret`) writes the signing keys again under the current version. A
   key left under a version does not open once that version is disabled.

### The store

The Spanner store needs the tables of `schema/spanner/migrations`: one migration that
holds the schema as it stands. Copy it into the host's migration set under the host's
next number; the tables are `PersonaRegistrations`, `PersonaRequests`, `PersonaTokens`,
`PersonaKeys` and `PersonaSignIns`. Another store implements `persona.Store`.

The signing keys live in the store so every instance publishes the same key set and
signs with a key from it. Each is stored sealed under the application secret, as a
resource of the resource library, and opened under the version it was sealed under. The
first key is made once: of two instances that start together on an empty store, the
store keeps one key and both sign with it. The access tokens are encrypted in an
authenticated form (AES-256-GCM) under a key derived from the first signing key with
HKDF under persona's own label, which the store keeps for good, so an instance started
after a rotation reads the tokens of one started before it; a token in the
unauthenticated form (AES-CFB) is refused. `RotateSigningKey` adds a new key; the older
ones stay published so tokens signed before the rotation still verify. An instance signs
with a new key only once it has itself held the key for a minute, by which time every
instance publishes it, whatever their clocks say; an instance that has just started
signs with the first key for its first minute.

A lifetime is judged by the clock of the machine that reads it. A sign-in request lasts
ten minutes and an access token five by the clock of the instance that is asked, and an
application judges the ID token's expiry by its own clock, so the machines that run the
instances and the applications must keep their clocks synchronized.

## The registration endpoint

`PUT {issuer}/registrations/{clientID}` with `Authorization: Bearer {identity token}`:

```json
{
  "applicationClientId": "lanterns",
  "environment": "tst",
  "pullRequest": 12,
  "redirectUris": ["https://lanterns-pr12.example.com/api/user/persona/callback"],
  "cast": [
    {"login": "cadet", "name": "Cadet Example", "email": "cadet@example.com", "roles": ["Cadet"]},
    {"login": "navigator", "name": "Navigator Example", "email": "navigator@example.com", "roles": ["Navigator", "Crew"]},
    {"login": "member", "name": "Member Example", "roles": ["Administrator"], "tenantRoles": {"North": ["TenantAdministrator", "DeviceOperator"]}}
  ]
}
```

Each persona's `roles` and `tenantRoles` (its roles in one tenant each, keyed by the tenant's
name) are the ones the application's seed gives it. The picker shows them so the person knows
whom they pick, the roles in each tenant after the others: "Administrator;
TenantAdministrator, DeviceOperator in North". The provider never asserts them.

The client ID in the path is the deployment's: the application's root with the pull
request number appended (`lanterns-pr12`), or with the environment (`lanterns-tst`) for
an environment's own deployment; `persona.ClientIDFor` spells it. The deploy identity
must be one of the application's, and `applicationClientId` must be a root the host
minted. The answer carries the client ID and the registration's expiry.

`DELETE {issuer}/registrations/{clientID}` removes a registration when an environment is
torn down, for the same identity. `GET` answers a signed-in person of the host with the
registration, for the host's own pages.

## What the application configures

The application registers the session library's generic method with the host's issuer,
its deployment's client ID and no client secret, and leaves the method invite only, as
every sign-in method starts: the cast is seeded, so the personas already have accounts
to link.
The ID token carries `sub` and `preferred_username` (the login), `name`, `email` and
`email_verified` under the `profile` and `email` scopes. The provider asserts identity
alone; the roles a persona holds are the application's seed, not the token's.

## Development

The tests run the Spanner emulator in a container through `github.com/impulseframework/impulse/db`
and drive the whole round trip with the session library's verifier as the application.

```sh
go test ./...
golangci-lint run ./...
```
