# solo

An application on the Impulse Framework.
One site, one browser application, no tenancy.

## Layout

- `main.go` serves the API and the console's built bundle.
- `pkg/config` is the configuration, as a chain of levels: core (every process), data
  (every process that opens the database), site (the served site). Each process
  constructs the level it needs — `cmd/bootstrap` and `cmd/deployment/migrate` stop at
  data — so a deploy step supplies exactly the variables its process reads.
- `app` holds the handlers: generated resource handlers plus the hand-written middleware
  and static-asset surface. `pkg/router` composes them behind the session.
- `pkg/resources` holds the resource structs the generator reads; `schema/migrations`
  the tables they describe; `pkg/auth/staff/roles.json` the staff auth's role file: the
  default roles the release ships, embedded in the binary and validated against the
  generated collection when the engine opens, so a release whose roles are wrong does not
  start. A role is named for its job in PascalCase (`Administrator`,
  `FeatureAdministrator`), never for where it is held: the file's structure says that.
  Every role carries a description, one or two plain sentences saying what it is for,
  which the list of the auth's roles (`StaffRoles`) answers beside the name; a role
  without one is refused. It authors `Administrator`, the development login's role, over
  the staff auth's generated management alone (the lists and methods under
  `pkg/identity`): a new
  resource stays invisible to every login until a role in this file is granted it. Every grant in it is proven live by `test/integration/grants_test.go`, which opens
  the auth the way the deployment does and asks the engine about each unconditional
  grant; a conditional grant is proven by a test case that names it through
  `accesstest.ProvesGrant`, and `impulse check` fails on one no case names.
- `pkg/identity` holds the staff auth's management of its people, written by the
  generator (`GenerateIdentity`) as code of this application; the generator owns the
  tree whole. It carries the lists (`StaffSessionUsers`, `StaffUserRoles`,
  `StaffSessionMailLinks`, `StaffSessions` and the rest) and the methods
  (`InviteStaffUser`, `AssignStaffRole`, `SendStaffUserPasswordResetLink` and the
  rest), served like every other resource and method and granted in the role
  file. The auth builds the client the handlers act through when it opens (`staff.New`,
  answered by `staff.Auth.Identity`) with the roles that count as an administrator's
  (`staff.AdministratorRoles`), so an administrator cannot give the role up while nobody
  else holds it, and sets the client's hook on its session manager, through which a
  person who accepts an invitation is given its roles in the transaction that spends it:
  no auth is open without it. The console writes no page for any of it: the library builds
  the accounts, groups, mailed links, sessions, failed sign-ins and audit log pages from
  the API description (`identityRoutes` in `web/console/src/app/app.routes.ts`). A group of people
  holds roles the way a person does, and a person in it holds the group's roles; the role
  file gives the groups, their members and their roles to the `Administrator`, who manages
  the people. A group gives nobody a power that giving the role directly would not: who is
  in a group, and what it holds, is changed by someone who may give or take those roles
  directly. The list of groups says how many people each group has and the roles it
  holds, and offers Delete on every group, asking first with a count of its people and roles; a person's page lists
  their roles in one list that says "Their own" or names the group each comes through.
  On the Break glass page (`/staff-break-glass`) a person takes a role for a set time and
  says why, when they hold the page's grant and could give themselves that role: the role
  ends by itself, and whoever may take it away ends it early. The role file gives the
  page's lists and its method, and the giving of roles, to the `Administrator` alone.
- `pkg/deploy` holds the database steps a deployment runs: the schema migrations, then
  the role policy check (`CheckRoles`), which prints what the store holds that this
  release cannot use as written. Then `MigrateFeatures` brings the `FeatureFlags` table to the
  flags the release declares (section Feature flags). Between the two, `InviteAdministrators` invites each
  auth's first administrator while nobody of the auth holds the Super Administrator
  role, the foothold a deployed environment starts from: an invitation mailed to the address the placement names for
  the environment (`APP_STAFF_ADMINISTRATOR`), which gives the Super Administrator role
  and the development administrator's roles. The person opens the link and chooses a
  password there, and enters the code mailed to the address. No account is made ahead of them and
  no password is generated. A release leaves an invitation that stands as it is, mails a new one once
  it has run out (seven days), and withdraws one for an address the placement no longer
  names; the migrate command's `-reinvite-administrator staff` withdraws the
  standing one and mails a fresh one on demand, for mail that was lost, while nobody
  holds the role. Both refuse while nobody holds it and the environment has no mailbox
  (`APP_MAIL_MAILBOX` with `APP_MAIL_APP_PASSWORD`): an invitation's link is never
  written to a log, so the mailbox comes before the first release. Once somebody holds
  the Super Administrator role nobody is invited, and neither an address nor a mailbox
  is asked for; an account that holds no such role (a person who signed up, a persona)
  stops no invitation, and a holder whose account is disabled is a holder still. The
  auth's management invites every person after the first. The bootstrap creates the
  development logins instead, and its `admin` login holds the role, so a migrate run
  against a bootstrapped database invites nobody. An application that adds a cast of
  personas seeds it before `InviteAdministrators`, so an environment whose cast holds
  the role invites nobody. `cmd/deployment/migrate` is the deploy step;
  `cmd/bootstrap` reuses it to stand up an emulator database and adds the development
  logins from `cmd/bootstrap/users.json`, each with its memberships by where they are
  held (`global`, `everyDomain`, `domains`). Its test runs each auth's role file through
  the validation the engine performs when it opens (`access.ValidateRoles`) and pins the
  warnings the deploy would print as typed values, none expected: a warning is accepted
  by pinning it there, or the role is fixed.
  A development seed under `schema/devseed` (data files as migrations, tracked apart from
  the schema, so a seeded database takes nothing twice) is applied by `cmd/bootstrap` and
  by the migrate command with `-seed`, which the pipeline passes in test environments and
  never in production; an application without the directory has nothing to apply. The
  migrate command's `-version` prints what each migrations table says about the database,
  and `-force <n>` and `-force-data <n>` set a table to a version (-1 for no version), for
  the states the migration runner refuses to guess at; the pipeline passes them from the
  operations workflow (`bedrock migration`), and none of them applies a migration.
  Every run but those opens the application's data and gives the database one minute to
  answer: a database that has not answered by then, as one that does not exist never does,
  stops the run with one sentence that names the database and its instance, and a non-zero
  exit.
  `-retire-secret APP_SECRET_KEY_1` retires a version of the application secret: it writes
  every stored secret field that names the version again under the current one, confirms
  none is left and exits 0 only then, so the deployment disables the version only when no
  stored value needs it (see "Secret fields").
- `test/authz` is the generated authorization matrix over the generated test router;
  `test/integration` drives the served stack (real router, session, engine) end to end.
- `web/` is the Angular workspace, one project per browser application (`console`).
  `web/go.mod` exists only to keep Go tooling out of `node_modules`.

## RPC methods

When a write is not a row mutation — a workflow transition, a batch, a command with an
answer — it is an RPC method: an `@rpc` struct in an rpc package whose `Execute`
signature says how it runs (inside the handler's transaction, or against the resource
client outside one) and what it answers (`error`, or `(Result, error)`). The generator
mirrors the request and the result into the handler, gates the route on `Execute`, and
types the browser client's handle. Three conventions it cannot enforce are stated in
the resource package's README (§7): a method answers with identifiers and outcomes,
never rows; a method that only answers a question is a computed resource; and a
transaction-form body keeps its effects inside the transaction, so `X-Dry-Run` tells
the truth. Bodies are trusted by default; `Enforce(caller)` on a generated builder
arms a write or read against the caller's own grants.

## Feature flags

A feature flag is a release switch: a `resource.Feature` constant in `pkg/resources`
(`impulse add feature <name>` declares one, with a doc comment that is its description),
`@feature(<Constant>)` on a resource, a field or an RPC method to put it behind the flag,
and off means absent: 404 on its routes, left out of the permission digest, a gated field
unknown to the decoders. The value lives in the `FeatureFlags` table (migration
`000005_FeatureFlags`, the library's own statements, which `impulse check` compares
with `resource.FeatureFlagsDDL`): the deploy's `MigrateFeatures` writes a new flag off,
keeps a known flag's state, and deletes what the release no longer declares, and every
flip is recorded in `FeatureFlagChanges`. The App reads the table when it is built
(`FeatureSet`) and follows it from `Start` (the live service's signals document, the
`features` kind, and the five-minute backstop reread), so the generated routes, decoders,
digest and features route answer from one copy. `GET /api/features` lists what is on to anyone signed in. Flipping is the generated
`SetFeature` method, held by the `FeatureAdministrator` role in the staff role file
(Execute on `SetFeature`, List and Read on `FeatureFlags`), which the development `admin`
login holds; the library's Feature flags page runs it: the list of the flags, each in words with who last turned it on or off, a row's menu that turns the flag on or off after asking, and a History button that opens the flag's flips in a pop-up. The menu file places the page (`featureFlagsPage`) in
the System menu, shown to anyone holding List on `FeatureFlags`. A flag's
development state is its row in `schema/devseed/<n>_dev_feature_flags.up.sql`, which
`impulse add feature` writes off (set it to TRUE to start development and the test
environments with the feature on) and `impulse remove feature` deletes with the constant
and every `@feature` naming it. The application declares no flag yet.

## Lists and paging

A list answers one page at a time: `limit` rows, or the resource's declared default
(`@page(default: N, max: M)`, otherwise 50), positioned by a sealed cursor the server
issues in its `Link` header (`rel="next"`, `rel="prev"`), never by an offset. A resource
declares the order a sort-less list takes with `@order(Field asc, …)`; the primary key is
appended so the order is total. Every paged request needs an order from somewhere: a
listed resource declares its `@order` or every page of it names a `sort`, and a request
with neither is refused with a 400 unless it asks `limit=all`, the whole list, unsorted.
Declare it on the column a person reads first; on a tenant-scoped resource, an index
leading with the tenant column and then the order columns serves the pages (the generator
warns where one is missing). `count=true` on a first page answers the total in
`Total-Count`; `limit=all` returns every row where the resource declares no maximum. The
cursors are sealed under a key derived from the cookie key: `pkg/config` builds it with
`resource.NewCursorKey` and the App hands it to every generated decoder through
`CursorKey()`. In the browser, `@impulseframework/resource` follows the relations with `page()` and
reads every row with `all()`. Computed resources answer the same query surface; their List
function may take the conditions, sort, or page it pushes down and the generated handler
applies the rest.

## Secret fields

A field that holds a secret the application must use itself (an API key, a signing key) is
declared `conditions:"secret"` and typed `resource.Secret`, on a `BYTES` column with room
for the 42 bytes sealing adds: `APIKey *resource.Secret` on `ApiKey BYTES(106)` takes a key
of up to 64 bytes. The field is never served, the form masks it, a change record names it
without its values, and the database holds it encrypted: the resource client seals the
value when it is written, and code that needs it opens it with the row's generated method
(`row.OpenAPIKey(conf.SecretKeys())`, or `row.OpenAPIKeyIn(ctx, txn)` inside a
transaction). The generator refuses a `secret` field typed a plain `string`.

The key is the application secret, which `pkg/config` declares
(`env:"APP_SECRET_KEY" secret:"versioned"`) and reads into the resource client's secret
keys. It is kept in versions, each in a variable of its own. `.envrc.template` makes
`APP_SECRET_KEY_1` for the checkout: 32 random bytes, written to `.app-secret-key.dev` the
first time the file is sourced from the application's root and read from it from then on,
with `.gitignore` keeping that file out of git, so no key is written in a tracked file
and deleting the file leaves the development database's secrets unreadable. A deployment
generates the secret and hands the service every enabled version (`APP_SECRET_KEY_1`,
`APP_SECRET_KEY_2`), the highest the current one. An application with a secret field
refuses to start without a version, naming the variable. A
version is retired, before the deployment disables it, by the migrate command
(`-retire-secret APP_SECRET_KEY_1`), which writes every stored value that names it again
under the current version. It reads the resources packages `pkg/deploy` hands it
(`SecretHolders()`, which the generator writes into each), and `impulse check`
(`secret-holders`) fails when a package is left out of that call. The framework's
`resource/README.md`, "Secrets at rest", has the whole of it.

## Running it

    cp .envrc.template .envrc && direnv allow
    overmind start -l spanner,firestore,server

That starts fresh Spanner and Firestore emulators, bootstraps the database (schema, roles, the `admin` / `open-the-console-first`
login), and serves the API on `$PORT` (:8090). The first run compiles and bootstraps
before it listens; wait for "Starting Server" in the server pane.

The auths mail: an administrator invites a person by address with the roles the invitation
gives, a signed-in person adds and verifies an address, and every sign-in that carries no
second factor of its own (a password, or a directory the deployment does not administer)
is mailed a sign-in code, which the login page asks for; a browser the person asks to be
remembered is not asked again. In development the mail is written to the server's log,
link and code included, and nothing is sent; a deployment names a
Workspace mailbox (`APP_MAIL_MAILBOX`, `APP_MAIL_APP_PASSWORD`, and `APP_MAIL_FROM` where the
mail is from an alias of that account) and the relay sends it. Every
link opens the login page under `APP_PUBLIC_URL`.

### Browser apps

The console is an Angular workspace under `web/` that installs the published
`@impulseframework/resource` and `@impulseframework/resource-angular` (pinned in `package.json`). Install them
once with `bun install` in `web/`: it writes `bun.lock`, which the workflows install
from (`bun ci`) and the repository keeps, and `impulse check` fails while the web root
has none (`package-manager`). To develop
against a local checkout of the framework, attach its web packages through yalc, a local
state that is never committed (the script builds the three packages, publishes them to the
local yalc store, links them, and runs `bun install`; `weblib.sh restore` puts the pins back):

    (cd web && ./weblib.sh local)

`weblib.sh` expects the framework checkout beside this application as `impulse`; set
`IMPULSE` to point elsewhere. Then `overmind start` runs everything, with `ng serve` for the console at
http://127.0.0.1:4300 proxying `/api` to the server. Every other browser application of the
workspace that serves under a path of its own (an outlet's, `impulse add outlet`) is
forwarded there to its own development server, as `angular.json` declares it when the dev
server starts, so a link the application mails for it opens at that address too; live
reload works through the forwarding and hot replacement does not, which is why every start
script runs `ng serve` with `--no-hmr`.

The browser files are held to the prettier the workspace pins (`.prettierrc`): `impulse
check` names a file prettier would change, and `impulse check --only prettier --fix` formats
it. Run that once after the first install: the files were written under this application's
names before the formatter was there to wrap their lines.

After a change in the framework's web packages, push the rebuilt packages, restart the dev
server, and reload the page:

    (cd web && ./weblib.sh push)
    overmind restart console

The dev server does not watch `node_modules`, so the restart is what picks the new build up.
The two packages are bundled with the application code rather than prebundled by Vite (the
`prebundle` exclusion in `angular.json`), so a plain reload shows the new build in any
browser profile: nothing is held behind an immutable URL, and no cache needs clearing.

The console installs as a progressive web app. The production build emits a service worker
(`@angular/service-worker`, configured by `web/ngsw-config.json`) that keeps the files of the
build an open tab loaded, so a release never breaks a tab still running the previous build, and
the library's update notice offers Reload when a new build is ready; the worker is off under `ng
serve`. The manifest and the icons sit in `web/console/public/` (`manifest.webmanifest`,
`icons/`): a placeholder set, the skeleton's mark, until the application's own logo is in place.

The brand is declared once, in `web/console/brand.json`: the application's name, its logo
(`logo.png` beside the declaration, a square PNG at least 512 pixels a side; `logoSvg` names the
same logo as an SVG, which then is the favicon as it is), a primary color and, optionally, a
background color. `impulse brand` writes from it the favicon and the app icons, the manifest's
names and colors, the page's title and `theme-color`, the name the frame draws, the theme's
first palette (generated from the primary color by Angular Material's own generator, once the
workspace's packages are installed, into `src/_theme-colors.scss`), and what the server says:
`pkg/brand`, the name and the logo `main.go` hands to the maintenance page, and the name the
mail says, the `Application` constant of `pkg/auth/staff`. The declaration the skeleton carries
names the placeholder: put the application's own logo in its place, set the name and the colors,
and run `impulse brand`, then again whenever the declaration changes; `impulse check` (`brand`)
reminds while the placeholder is still there.

The server serves every bundle through the resource package's `BrowserApp`, which sets
the cache headers a worker needs; a build deployed without `ngsw.json` makes every installed
worker unregister itself and drop its caches. `impulse check` (`installable`) holds the wiring.

The production build stamps the release into the console (`VERSION=1.2.3 bun run build`;
`bun run build` alone stamps `dev`, as the dev server does), and the application sends it in
`X-Api-Version` with every request. The server answers releases from the outlet's `OldestAnswered` (in
`cmd/generate`) up to its own `APP_VERSION` and refuses the rest with 412, which the update
notice turns into a reload onto the current build; a `dev` build on either side checks
nothing.

The console's component specs run on Angular's unit-test builder (`@angular/build:unit-test`)
with Vitest under jsdom in Node: no browser, no Karma. `bun run test` runs them once, the
form the Checks section and CI use; `bun ng test console` watches. The specs beside the
skeleton's components are the pattern for the application's own: the dashboard renders a
permission digest over a scripted client from `@impulseframework/resource-angular/testing`
(`provideResourceTesting` puts the generated client on a transport that records every
request and answers from the test), and the menu file's spec holds every page the routes
carry to a place in the menus (`unplacedPages`). The console sits in the library's frame
(`provideFrame` in `app.config.ts`): the bar with the application's name and the menus of
`app.menus.ts` (System: the staff's accounts and Feature flags), Help ending with About,
a pop-up that carries the release and, outside production, the environment's name (the server's `APP_ENVIRONMENT`, which a deployment sets everywhere but production), and the person's own menu (Your account, with the email address
and Change your password; Appearance; Sign out); the frame is the library's, tested there.

## Live pages

A list page or a record page can stay current without polling. A request the page asked
to be live carries `X-Subscribe: <tab>`; a permitted list or read registers the page's
interest (who, which tab, which resource, which row or which tenant, until when) before
the query runs, every commit publishes the rows it touched into its subscribers' change
sets, and the browser refetches with `_v=<the change's timestamp>`, an answer the browser
caches for five minutes (`Cache-Control: private, max-age=300`). Nothing is polled and
the server holds no connection open.

The server side is wired. The data level opens the live service over the Firestore
database the configuration names: `APP_FIRESTORE_DATABASE` in a deployment, the emulator
through `FIRESTORE_EMULATOR_HOST` in development (`pkg/config`, `LiveSettings`;
with no project named, the driver opens the emulator under its own project id). The live service is required: with neither
a database nor the emulator configured the data level refuses to start, naming the two
variables. The App hands it to the generated handlers
through `LiveService()`, and the generated router serves the live routes on the session outlet (`/api/live/renew`, `/api/live/unsubscribe`, `/api/live/token`). The
content security policy the App sends names the change feed's origins beside the
application (the emulator in development, Firebase's hosts in production), since the
browser's feed connects to them directly rather than through the API.
`schema/firestore` holds the rules the browser's reads run under and the indexes and
time-to-live policies the subscription record needs; the Procfile's emulator runs the
rules, and a deployment applies both files to the database.

The live service also carries the one channel the application's instances signal each
other on: one document per application, `application/signals`, with a field per kind of
change the resource package declares (`features`, `tenants`, `policy`), written by
`Signal(ctx, kind)` and followed by `Subscribe(kind, onSignal)`. This application uses
two. A feature flag flip signals the `features` kind and every instance's `FeatureSet`
rereads the table; the staff auth's permission engine is constructed with
`access.WithChangeSignal` over the `policy` kind (`pkg/auth/staff`), so a role, grant or membership written on one
instance reaches every instance's policy snapshot at once rather than at the engine's
next heartbeat. The `change-signal` check proves every engine the application constructs
is handed it, and the authorization and integration suites wire the in-memory
`live.NewFake()`.

The browser side is the client packages' live option: a list view or record view opting
in (`live: true` in its view configuration) with the Firestore change feed provided at
the application root, started after login and stopped at logout. It follows the client
packages' release that carries the option; until then the pages read as they do today.
The resource package's README describes the design (section 14, "Live pages").

## Checks

    go generate ./...           # regenerate; cmd/generate's test fails on drift, and each
                                # program prints its schema warnings as Warning: lines
    go test ./...               # needs podman for the emulator
    golangci-lint-v2 run
    cd web && bun run build && bun run lint && bun run test

A run that removes a generated Go file it no longer writes (after a resource, a method, an
auth or an outlet is removed or renamed) says so in its last lines, and `go generate ./...`
then exits 1 with `no such file or directory`: the go command lists every package's files
before it runs the generator and stops at one that is gone when it reaches it. The generation
is complete; run the command once more and it finishes. `impulse` runs it the second time
itself wherever it regenerates.

A generate program is three files in its directory: `generator.go` declares the generator
(`newGenerator`), `main.go` runs it and prints every schema warning the run raised (an index a
listed tenant-scoped resource wants, a tenant resolved through a join path, an enumeration
table too large to bake), and `warnings_test.go` pins the accepted set as typed values, none
to start: a new warning fails `go test` until the schema is fixed or the warning's value is
added to the test, which records the acceptance in code. The two tests that regenerate
(`cmd/generate`'s and each program's) take the module's generation lock first (the
framework's `generationtest.Exclusive`): `go test` runs packages in parallel processes,
and one module is regenerated once at a time. Run with `-audit`, the program also
prints the audit pass's findings (`Audit:` lines, advisory and never printed by a plain
generation); `impulse audit` runs every program that way, and `impulse check` lists the
warning lines under its regen result.
