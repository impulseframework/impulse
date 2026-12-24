## Running it

    cp .envrc.template .envrc && direnv allow
    overmind start -l spanner,firestore,{{.Existing}},{{.New}}

That starts fresh Spanner and Firestore emulators, bootstraps the database (schema, roles, the `admin` / `open-the-console-first`
login), and serves each site on its own port: each site's server is the Procfile's process
named for the site, and the first site's bootstraps the database before it serves. The
first run compiles and bootstraps before it listens; wait for "Starting Server" in each
site's pane.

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

Each site has its own Angular workspace, `apps/<site>/web`, that installs the published
`@impulseframework/resource` and `@impulseframework/resource-angular` (pinned in `package.json`). Install them
once with `bun install` in each: it writes the workspace's `bun.lock`, which the
workflows install from (`bun ci`) and the repository keeps, and `impulse check` fails
while a web root has none (`package-manager`). To develop
against a local checkout of the framework, attach its web packages to each through yalc, a local
state that is never committed (the script builds the three packages, publishes them to the
local yalc store, links them, and runs `bun install`; `weblib.sh restore` puts the pins back):

    for w in apps/*/web; do (cd "$w" && ./weblib.sh local); done

`weblib.sh` expects the framework checkout beside this application as `impulse`; set
`IMPULSE` to point elsewhere. Then `overmind start` runs everything, with `ng serve` for each
site's browser applications, proxying the site's API to the site's server: a site's first
browser application in the Procfile's process named `<site>-web`, and any other in the
process named for its project. Any other serves under a path of its own (an outlet's,
`impulse add outlet`) and is forwarded to its own development server from the first one's,
as `angular.json` declares it when the dev server starts, so a link the application mails
for it opens at the first one's address too; live reload works through the forwarding and
hot replacement does not, which is why every start script runs `ng serve` with `--no-hmr`.

The browser files are held to the prettier the workspace pins (`.prettierrc`): `impulse
check` names a file prettier would change, and `impulse check --only prettier --fix` formats
it. Run that once after the first install: the files were written under this application's
names before the formatter was there to wrap their lines.

After a change in the framework's web packages, push the rebuilt packages, restart the dev
servers, and reload the page:

    for w in apps/*/web; do (cd "$w" && ./weblib.sh push); done
    overmind restart {{.Restart}}

The dev server does not watch `node_modules`, so the restart is what picks the new build up.
The two packages are bundled with the application code rather than prebundled by Vite (the
`prebundle` exclusion in `angular.json`), so a plain reload shows the new build in any
browser profile: nothing is held behind an immutable URL, and no cache needs clearing.

Each site's browser application installs as a progressive web app. The production build emits a
service worker (`@angular/service-worker`, configured by its workspace's `ngsw-config.json`)
that keeps the files of the build an open tab loaded, so a release never breaks a tab still
running the previous build, and the library's update notice offers Reload when a new build is
ready; the worker is off under `ng serve`. The manifest and the icons sit in its `public/`
directory (`manifest.webmanifest`, `icons/`): a placeholder set, the skeleton's mark, until the
application's own logo is in place.

The brand is declared once for each browser application, in the `brand.json` of its project
in its site's workspace: the application's name, its logo (`logo.png` beside the declaration,
a square PNG at least 512 pixels a side; `logoSvg` names the same logo as an SVG, which then
is the favicon as it is), a primary color and, optionally, a background color. `impulse brand`
writes from it the favicon and the app icons, the manifest's names and colors, the page's
title and `theme-color`, the name the frame draws, the theme's first palette (generated from
the primary color by Angular Material's own generator, once the workspace's packages are
installed, into `src/_theme-colors.scss`), and what the server says: `pkg/brand`, the name and
the logo each site's `main.go` hands to the maintenance page, and the name the mail says, the
`Application` constant of the auth whose people sign in to it (`pkg/auth/staff`). The
declaration the skeleton carries names the placeholder: put the application's own logo in
its place, set the name and the colors, and run `impulse brand`, then again whenever the
declaration changes; `impulse check` (`brand`) reminds while the placeholder is still there.

The server serves every bundle through the resource package's `BrowserApp`, which sets
the cache headers a worker needs; a build deployed without `ngsw.json` makes every installed
worker unregister itself and drop its caches. `impulse check` (`installable`) holds the wiring.

Each site's production build stamps the release into its bundle (`VERSION=1.2.3 bun run build`;
`bun run build` alone stamps `dev`, as the dev server does), and the application sends it in
`X-Api-Version` with every request. The server answers releases from the outlet's `OldestAnswered` (in
`cmd/generate`) up to its own `APP_VERSION` and refuses the rest with 412, which the update
notice turns into a reload onto the current build; a `dev` build on either side checks
nothing.

Each workspace's component specs run on Angular's unit-test builder (`@angular/build:unit-test`)
with Vitest under jsdom in Node: no browser, no Karma. `bun run test` in a workspace runs
its specs once, the form the Checks section and CI use; `bun ng test` with a project's name
watches one. The specs beside the skeleton's components are the pattern for the application's
own: each dashboard renders a permission digest over a scripted client from
`@impulseframework/resource-angular/testing` (`provideResourceTesting` puts the generated client on
a transport that records every request and answers from the test), and each menu file's
spec holds every page the routes carry to a place in the menus (`unplacedPages`); the
frame itself is the library's, tested there.

