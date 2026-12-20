## Layout

- `apps/<site>/` is one site: `main.go` (it serves the site's API and its browser
  applications' built bundles), `app` (its handlers: generated resource handlers plus the
  hand-written middleware and static-asset surface), `pkg/router` (which composes them
  behind the session), `pkg/resources` (the resources this site serves — a table more than
  one site serves is declared in each, since a generator reads one package), `test/authz`
  (its generated authorization matrix over its generated test router), and `web/` (its
  Angular workspace, one project per browser application of the site; `web/go.mod` exists
  only to keep Go tooling out of `node_modules`).
- `pkg/config` is the shared configuration chain: core (every process), data (every
  process that opens the database), site (one served site: `PORT` and `APP_DIST`). The
  site level is declared once; each site's process supplies its own values, so the Procfile
  and each site's deployment carry them while `.envrc.template` carries the shared levels.
  Each process constructs the level it needs — `cmd/bootstrap` and `cmd/deployment/migrate`
  stop at data — so a deploy step supplies exactly the variables its process reads.
{{- if .Identity}}
- `{{.Identity}}` holds the staff auth's management of its people, written by the
  {{.Site}} site's generator (`GenerateIdentity`) as code of this application; the
  generator owns the tree whole. Every site signs the same auth in, and one generator
  program owns a tree, so one site carries the management: the {{.Site}} site, where the
  application manages its people. The other sites' generators do not set the option and
  serve none of it. It carries the lists (`StaffSessionUsers`, `StaffUserRoles`,
  `StaffSessionMailLinks`, `StaffSessions` and the rest) and the methods
  (`InviteStaffUser`, `AssignStaffRole`, `SendStaffUserPasswordResetLink` and the rest),
  served like every other resource and method and granted in the role file. The auth
  builds the client the {{.Site}} site's handlers act through when it opens (`staff.New`,
  answered by `staff.Auth.Identity`) with the roles that count as an administrator's
  (`staff.AdministratorRoles`), so an administrator cannot give the role up while nobody
  else holds it, and sets the client's hook on its session manager in every process that
  signs people in: through it a person who accepts an invitation is given its roles in the
  transaction that spends it. No auth is open without it. The {{.Site}} site's browser
  application writes no page for any of it: the library builds the accounts, groups,
  mailed links, sessions, failed sign-ins and audit log pages from the API description
  (`identityRoutes` in its routes). A group of people holds roles the way a person does,
  and a person in it holds the group's roles; the role file gives the groups, their
  members and their roles to the `Administrator`, who manages the people. A group gives
  nobody a power that giving the role directly would not: who is in a group, and what it
  holds, is changed by someone who may give or take those roles directly. The list of
  groups says how many people each group has and the roles it holds, and offers Delete on
  every group, asking first with a count of its people and roles; a person's page lists
  their roles in one list that says "Their own" or names the group each comes through. On
  the Break glass page (`/staff-break-glass`) a person takes a role for a set time and says
  why, when they hold the page's grant and could give themselves that role: the role ends
  by itself, and whoever may take it away ends it early. The role file gives the page's
  lists and its method, and the giving of roles, to the `Administrator` alone.
{{- end}}
- `pkg/sharedresources` is what every site's browser application needs in the same shape
  (the enumerations). The shared generator emits its TypeScript into each site's web
  application and generates nothing else.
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
- `cmd/generate` runs one generator per site (`cmd/generate/<site>generator`) and the
  shared one (`cmd/generate/sharedgenerator`). `impulse check`'s sites-generators check
  fails the build when a generator reads a different schema or the shared generator misses
  a site.
- `schema/migrations` is the one schema; `pkg/auth/staff/roles.json` the staff auth's
  role file: the default roles the release ships, embedded in the binary and validated
  against the union of the sites' generated collections (`config.Collection`) when the
  engine opens, so a release whose roles are wrong does not start: one policy store, one
  role file, one identity across sites. A role is named for its job in PascalCase
  (`Administrator`, `FeatureAdministrator`), never for where it is held: the file's
  structure says that. Every role carries a description, one or two plain sentences saying
  what it is for, which the list of the auth's roles (`StaffRoles`) answers beside the
  name; a role without one is refused. A new resource stays invisible to every login until
  a role in this file is granted it. Every grant in it is proven live by
  `test/integration/grants_test.go`, which opens the auth the way the deployment does and
  asks the engine about each unconditional grant; a conditional grant is proven by a test
  case that names it through `accesstest.ProvesGrant`, and `impulse check` fails on one no
  case names.
- `test/integration` drives the served stack (real router, session, engine) end to end,
  over one database for every site it serves.
