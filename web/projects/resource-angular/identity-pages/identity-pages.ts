import { Route } from '@angular/router';
import {
  ApiDescriptor,
  IdentityDescriptor,
  IdentitySideDescriptor,
  quoteFilterValue,
  ScopeKind,
} from '@impulseframework/resource';
import { AuthorizationGuard } from '@impulseframework/resource-angular/auth-authorization-guard';
import { Page, page, pageRoute } from '@impulseframework/resource-angular/auth-frame';
import { articleFor, filterLink } from '@impulseframework/resource-angular/resource';
import { resourcePage, resourceRoutes } from '@impulseframework/resource-angular/resource-route-generator';
import {
  ChildResourceConfig,
  ColumnConfig,
  computedDisplayField,
  ConfigElement,
  field,
  FieldName,
  ListLink,
  ListPermission,
  listViewConfig,
  ListViewConfig,
  Method,
  MethodPresentation,
  momentFormat,
  nameInLowerWords,
  nameInWords,
  PermissionScope,
  RecordData,
  Resource,
  ResourceMeta,
  roleInWords,
  rootConfig,
  RootConfig,
  section,
  SessionInfo,
} from '@impulseframework/resource-angular/types';
import { format, isSameDay } from 'date-fns';
import { directoryGroupsSaysKey, DirectoryGroupsSays } from './directory-groups-says';
import { lastDay, periodEnds, periodWords } from './periods';
import { recordsOnly } from './sharing';

// The pages over an Auth's people, built from the API's own description.
//
// GenerateIdentity writes an Auth's management as ordinary resources and methods, and the
// generated description names them by what each is (`identity`: the people, the roles
// they hold, the method that disables one). These functions turn that description into
// the configuration the library's list and row pages are drawn from, so an application
// writes no page for it: the people with what the caller may do to each, a person's row
// page with the roles, the ways they sign in and the identities under it, the groups of
// people with a group's people and roles under it, the invitations, and, for the whole
// application, the sessions and the failed sign-ins; on either side the audit log, of what
// was done to the Auth's accounts, roles, groups and sign-in settings; and, for the whole
// application, the Auth's sign-in methods, each invite only or open to sign-up, and Break
// glass, where a person takes a role for a set time and says why. Where a directory
// decides the Auth's roles the Groups entry stays, and its page says whose groups do that
// job. What differs from one application to the next is read from the description: the
// Auth's name and label, the tenant record's name, which side the pages are for, and what
// the Auth's sign-in methods give (a list or a method the description does not name draws
// nothing).
//
// The invitations that make a tenant are no page of these: the tenants page shows them
// above the tenants (tenant-pages.ts), from the configuration built here
// (invitedTenantsConfig).
//
// The pages hold no logic of their own. A row's menu holds the methods the server says
// the caller may run on that row; the words, the icons and the questions are the
// library's, and the one thing the server cannot know is said here: Enable belongs on a
// disabled account and Disable on an enabled one.

/** The pages of one side of an Auth's management, by what each lists. */
export type IdentityPage =
  'users' | 'groups' | 'invitations' | 'sessions' | 'signInAttempts' | 'auditLog' | 'signIn' | 'breakGlass';

/** Which pages to build, and where they go. */
export interface IdentityPagesOptions {
  /** The Auth whose people the pages manage, by the name the description carries (Crew). */
  auth: string;
  /**
   * The side: `global` for the whole application's pages (every person of the Auth),
   * `domain` for a tenant's (the people who hold a role in the open tenant).
   */
  scope: ScopeKind;
  /**
   * The route of a page, where the default is not the one wanted. A tenant's page
   * lives under the API's tenant segment, with the tenant parameter as the router
   * names it (`sectors/:sectorID/people`). By default a page's route is the Auth's
   * name and what the page lists (`crew-accounts`, `sectors/:sectorID/crew-people`).
   */
  routes?: Partial<Record<IdentityPage, string>>;
}

/** The membership kinds the permission store writes: a role held in one tenant, and one held in every tenant. */
const heldInOneTenant = 'domain';
const heldInEveryTenant = 'every';

/**
 * A page of the pages that lists nothing: where it lives, how the menus show it, the
 * grant it needs, and the sentences it says. The Groups page of an Auth whose roles a
 * directory decides is one.
 */
interface SaidPage {
  path: string;
  page: Page;
  scope: PermissionScope;
  says: DirectoryGroupsSays;
}

/** One page of a side, in menu order: a page the library's list draws, or one that says something. */
type BuiltPage = { config: RootConfig } | { said: SaidPage };

/** The pages of one request: every page in menu order, and the configurations among them. */
interface BuiltPages {
  pages: BuiltPage[];
  configs: RootConfig[];
}

// The pages made for each description and request, so the routes and the menu file's
// pages of one request are the same pages (resourcePage answers one per config), and the
// same request answers the same configurations.
const made = new WeakMap<ApiDescriptor, Map<string, BuiltPages>>();

/**
 * The page configurations of one side of an Auth's management, in menu order: the
 * people, the groups, the invitations, for the whole application the sessions and the
 * failed sign-ins, the audit log on either side, and for the whole application the
 * sign-in methods and Break glass, each with its label and icon. A page whose list the
 * description does not name is left out. The same request answers the same
 * configurations. Refused, naming what is missing: an Auth the description does not
 * carry, a side it does not carry, and a tenant's side on an API with no tenant segment.
 *
 * A page that lists nothing has no configuration and is not among them: the Groups page
 * of an Auth whose roles a directory decides, which `identityRoutes` and
 * `identityMenuPages` carry in its place.
 */
export function identityPages(
  descriptor: ApiDescriptor,
  resourceMeta: (resource: Resource) => ResourceMeta | undefined,
  options: IdentityPagesOptions,
): RootConfig[] {
  return builtPages(descriptor, resourceMeta, options).configs;
}

/** The pages of one request, made once (see `made`). */
function builtPages(
  descriptor: ApiDescriptor,
  resourceMeta: (resource: Resource) => ResourceMeta | undefined,
  options: IdentityPagesOptions,
): BuiltPages {
  const requests = made.get(descriptor) ?? new Map<string, BuiltPages>();
  made.set(descriptor, requests);
  const key = JSON.stringify([options.auth, options.scope, options.routes ?? {}]);
  const known = requests.get(key);
  if (known) {
    return known;
  }
  const pages = buildPages(descriptor, resourceMeta, options);
  const built = { pages, configs: pages.flatMap((page) => ('config' in page ? [page.config] : [])) };
  requests.set(key, built);
  return built;
}

function buildPages(
  descriptor: ApiDescriptor,
  resourceMeta: (resource: Resource) => ResourceMeta | undefined,
  options: IdentityPagesOptions,
): BuiltPage[] {
  const { identity, side } = sideOf(descriptor, options);
  const build = new SideBuilder(descriptor, identity, side, resourceMeta, options);
  const listed = (config: RootConfig | undefined): BuiltPage[] => (config ? [{ config }] : []);
  const said = build.directoryGroups();
  return [
    ...listed(build.people()),
    ...listed(build.groups()),
    ...(said ? [{ said }] : []),
    ...listed(build.invitations()),
    ...listed(build.sessions()),
    ...listed(build.signInAttempts()),
    ...listed(build.auditLog()),
    ...listed(build.signIn()),
    ...listed(build.breakGlass()),
  ];
}

/**
 * The routes of one side of an Auth's management: `identityPages` through
 * `resourceRoutes`, which guards each page by the List grant on its resource and carries
 * its page. A tenant's routes go where the application puts its tenant pages; their
 * paths carry the tenant segment already. A page that lists nothing (the Groups page of
 * an Auth whose roles a directory decides) is a route of its own, guarded by the grant
 * its page needs.
 */
export function identityRoutes(
  descriptor: ApiDescriptor,
  resourceMeta: (resource: Resource) => ResourceMeta,
  options: IdentityPagesOptions,
): Route[] {
  return builtPages(descriptor, resourceMeta, options).pages.map((built) =>
    'config' in built ? resourceRoutes(built.config, resourceMeta) : saidRoute(built.said),
  );
}

/**
 * The pages of one side of an Auth's management, for the application's menu file to
 * place: the same pages the routes of the same request carry (identityRoutes), in menu
 * order, each needing the List grant on its resource.
 */
export function identityMenuPages(
  descriptor: ApiDescriptor,
  resourceMeta: (resource: Resource) => ResourceMeta,
  options: IdentityPagesOptions,
): Page[] {
  return builtPages(descriptor, resourceMeta, options).pages.map((built) =>
    'config' in built ? resourcePage(built.config, resourceMeta) : built.said.page,
  );
}

/**
 * The Auth and the side of its management a request names. Refused, naming what is
 * missing: an Auth the description does not carry, and a side it does not carry.
 */
function sideOf(
  descriptor: ApiDescriptor,
  options: IdentityPagesOptions,
): { identity: IdentityDescriptor; side: IdentitySideDescriptor } {
  const identity = (descriptor.identity ?? []).find((candidate) => candidate.auth === options.auth);
  if (!identity) {
    const known = (descriptor.identity ?? []).map((candidate) => candidate.auth).join(', ') || 'none';
    throw new Error(
      `identityPages: the API description carries no generated management of the auth ${options.auth} (it carries: ${known}); the auth is named as GenerateIdentity names it, and its management is served on the outlets that declare or manage it`,
    );
  }
  const side = identity.sides.find((candidate) => candidate.scope === options.scope);
  if (!side) {
    throw new Error(
      `identityPages: the generated management of ${options.auth} has no ${options.scope === 'domain' ? "tenant's" : "whole application's"} side on this API`,
    );
  }
  return { identity, side };
}

// The configurations of the invitations that make a tenant, made for each description and
// Auth, so every caller of one request reads the same configuration.
const madeInvitations = new WeakMap<ApiDescriptor, Map<string, RootConfig | undefined>>();

/**
 * The configuration of the invitations that make a tenant, on the whole application's
 * side of the Auth: the invitations still waiting, each with Withdraw, and the method that
 * sends one, with its words. It is no page of the Auth's: the tenants page shows the list
 * above the tenants and offers the method above its own list (tenant-pages.ts). Undefined
 * where the side names no such list. The same description and Auth answer the same
 * configuration. Refused as identityPages is: an Auth the description does not carry, and
 * one with no whole application's side.
 */
export function invitedTenantsConfig(
  descriptor: ApiDescriptor,
  resourceMeta: (resource: Resource) => ResourceMeta | undefined,
  options: { auth: string },
): RootConfig | undefined {
  const requests = madeInvitations.get(descriptor) ?? new Map<string, RootConfig | undefined>();
  madeInvitations.set(descriptor, requests);
  if (requests.has(options.auth)) {
    return requests.get(options.auth);
  }
  const request: IdentityPagesOptions = { auth: options.auth, scope: 'global' };
  const { identity, side } = sideOf(descriptor, request);
  const config = new SideBuilder(descriptor, identity, side, resourceMeta, request).invitedTenants();
  requests.set(options.auth, config);
  return config;
}

/** The route of a page that says something: guarded by the grant its page needs, carrying the page and its sentences. */
function saidRoute(said: SaidPage): Route {
  return pageRoute(said.page, {
    path: said.path,
    data: { scope: said.scope, [directoryGroupsSaysKey]: said.says },
    canActivate: [AuthorizationGuard],
    loadComponent: () => import('./directory-groups-page.component').then((mod) => mod.DirectoryGroupsPageComponent),
  });
}

/** A column or a row page field: the row's field and the words above it. */
type Named = [field: string, words: string];

/** What a method of a side is: its name in the description's list of the side's methods (`invite`, `assignRole`). */
type MethodKind = keyof IdentitySideDescriptor['methods'];

class SideBuilder {
  private readonly tenant: boolean;
  /** The tenant record in words, lowercase ("sector", "cost center"); "tenant" where the description names none. */
  private readonly tenantWord: string;
  private readonly base: string;
  /** What each of the side's methods is, by the name the server gave it (`InviteCrewUser` is `invite`). */
  private readonly kinds: ReadonlyMap<string, MethodKind>;
  /** What the notice says once a method has run, by what the method is (doneWords). */
  private readonly done: Partial<Record<MethodKind, string>>;

  constructor(
    private readonly descriptor: ApiDescriptor,
    private readonly identity: IdentityDescriptor,
    private readonly side: IdentitySideDescriptor,
    private readonly resourceMeta: (resource: Resource) => ResourceMeta | undefined,
    private readonly options: IdentityPagesOptions,
  ) {
    this.tenant = side.scope === 'domain';
    this.tenantWord = identity.tenant ? nameInLowerWords(identity.tenant) : 'tenant';
    this.base = this.tenant ? `${this.tenantSegment()}/${kebab(identity.auth)}` : kebab(identity.auth);
    this.kinds = new Map(
      (Object.entries(side.methods) as [MethodKind, string | undefined][])
        .filter((entry): entry is [MethodKind, string] => entry[1] !== undefined)
        .map(([kind, name]) => [name, kind]),
    );
    this.done = doneWords;
  }

  /**
   * The people, each with what the caller may do to them, and a person's row page with
   * the roles and the identities under it. A person's roles are one list, each saying
   * where it comes from: their own, or the group it comes through.
   *
   * A row says the person's state in one column, State, a line for each thing there is
   * to say (statesOf): Disabled, Must change password, until when failed tries lock the
   * person's sign-in, and on a tenant's list that another tenant or the whole application
   * also holds the person. It is blank when all is well. Its words come from several
   * fields, so the column neither sorts nor filters. Where the server says what each
   * person holds, a Roles column lists it, a line for each role. Both columns draw each
   * line whole, over as many lines as its words take (`wraps`): a record's name or a
   * state's sentence is longer than a column of one line holds.
   * A person's page is headed by the person (personTitle), and says the same state on
   * one line, where there is any, and whether the email address is confirmed
   * (personFields).
   */
  people(): RootConfig {
    const { lists } = this.side;
    const users = lists.users as Resource;
    const related = [
      this.rolesOf(),
      this.rolesThroughGroupsOf(),
      this.signInWaysOf(),
      this.identitiesOf(),
      this.sessionsOf(),
      this.tokensOf(),
    ].filter((config): config is ChildResourceConfig => config !== undefined);
    return rootConfig({
      page: this.tenant ? { label: 'People', icon: 'group' } : { label: 'Accounts', icon: 'manage_accounts' },
      routeData: { route: this.route('users', this.tenant ? 'people' : 'accounts'), hasViewRoute: true },
      parentConfig: listViewConfig({
        title: this.tenant ? 'People' : this.heading('Accounts'),
        // What the list says of a person who left it while their page was open. A tenant's
        // people are those who hold a role in it and those who sign in through its directory:
        // the last role taken away takes a person off the list unless the tenant's directory
        // signs them in. An account that left the whole application's list was deleted: by
        // its own Delete, or with the tenant it belonged to alone.
        rowGone: this.tenant
          ? (row: RecordData): string => `${String(row['username'] ?? 'This person')} no longer holds a role here.`
          : (row: RecordData): string => {
              const username = row['username'];
              return typeof username === 'string' && username !== ''
                ? `${username}'s account was deleted.`
                : 'This account was deleted.';
            },
        primaryResource: users,
        showRowCount: true,
        // A person's page is headed by the person.
        rowTitle: (row: RecordData) => this.personTitle(row),
        listColumns: [
          ...this.leadingColumns(users),
          // What the person holds, a line for each role, where the server says it. A person
          // who holds no role here and a role on some of the tenant's records is said by
          // the records (recordsOnly): "Voyage Apollo only".
          ...(this.has(users, 'roles')
            ? [
                {
                  id: 'roles' as FieldName,
                  header: 'Roles',
                  lines: true,
                  wraps: true,
                  filterable: false,
                  valueGetter: this.has(users, 'recordsHeld') ? (row: RecordData) => this.rolesHeld(row) : undefined,
                },
              ]
            : []),
          // The person's state, on the field it says first.
          ...(this.has(users, 'disabled')
            ? [
                {
                  id: 'disabled' as FieldName,
                  header: 'State',
                  lines: true,
                  wraps: true,
                  sortable: false,
                  filterable: false,
                  valueGetter: (row: RecordData) => this.statesOf(row),
                },
              ]
            : []),
          // Who manages each account, on the whole application's side where the list says it:
          // the tenant by its name, and the application's own administrators for an account no
          // tenant manages. Which methods a row offers is the server's answer for the row.
          ...(!this.tenant && this.has(users, 'managingTenant')
            ? [this.tenantNamed('managingTenant' as FieldName, 'Managed by', (row) => this.managedBy(row))]
            : []),
          ...this.columns(users, [
            ['lastSignInAt', 'Last sign-in'],
            // Only a tenant's list of its people carries these, and only where the tenant
            // record has a directory-only switch. The first is a mark on each person the
            // switch keeps out while it is on and would keep out while it is off, which the
            // list filters by and the Sign-in settings page links to; the second is the
            // server's sentence for a person the switch keeps out, empty for everyone else.
            ['outsideDirectory', 'Kept out by directory only'],
            ['cannotEnter', 'Cannot enter'],
          ]),
          // Read with each row and not drawn: what the State column says besides Disabled,
          // and on a tenant's side whether the person holds something in the tenant itself
          // and whether the tenant manages the account.
          ...[
            ...this.known(
              users,
              this.stateLines().filter(([name]) => name !== 'disabled'),
            ).map(([name]) => name),
            ...this.lockOf(users),
            ...this.tenantFacts(users),
            ...this.known(users, recordsHeldFields).map(([name]) => name),
          ].map((name) => ({ id: name as FieldName, hidden: true })),
        ],
        rowMethods: this.onPerson(),
        listMethods: this.present([this.inviting()]),
        elements: [
          section({
            label: this.tenant ? 'Person' : 'Account',
            children: this.personFields(users),
          }),
        ],
      }),
      relatedConfigs: related,
    });
  }

  /**
   * The groups of people, each with what the caller may do to it, and a group's row page
   * with the people in it and the roles it holds under it. Left out where the Auth
   * keeps no groups (directoryGroups says why, where a directory decides the roles).
   *
   * A row says what the group holds: how many people, and its roles, a line each, so
   * nobody opens every group to learn what it is for. Delete is offered on every group.
   * A group that has people in it or holds roles is asked about first in the server's
   * words, which count them, and they go with it. A group's page is headed by the
   * group's name. Outside every tenant the list says where each group
   * is kept, in an application that has tenants.
   */
  groups(): RootConfig | undefined {
    const { lists, methods } = this.side;
    if (!lists.groups) {
      return undefined;
    }
    const groups = lists.groups as Resource;
    const fields: Named[] = [
      ['name', 'Name'],
      ['description', 'Description'],
    ];
    const named = (row: RecordData): string => String(row['name'] ?? 'this group');
    // What the list says each group holds, where the server says it (`people`, `roles`).
    const counted = this.has(groups, 'people') && this.has(groups, 'roles');
    const holds: ColumnConfig[] = counted
      ? [
          { id: 'people' as FieldName, header: 'People', filterable: false },
          { id: 'roles' as FieldName, header: 'Roles', lines: true, filterable: false },
        ]
      : [];
    const related = [this.peopleOfGroup(), this.rolesOfGroup()].filter(
      (config): config is ChildResourceConfig => config !== undefined,
    );
    return rootConfig({
      page: { label: 'Groups', icon: 'groups' },
      routeData: { route: this.route('groups', 'groups'), hasViewRoute: true },
      parentConfig: listViewConfig({
        title: this.tenant ? 'Groups' : this.heading('Groups'),
        primaryResource: groups,
        showRowCount: true,
        // A group's page is headed by its name.
        rowTitle: named,
        listColumns: [
          ...this.columns(groups, fields),
          ...holds,
          // Where the whole application's group is kept: the tenant by its name, where
          // the tenant record can be read, and in words for a group of the whole
          // application. A tenant's own list holds that tenant's groups alone, and an
          // application without tenants keeps every group in the one place.
          ...(this.has(groups, 'kind') && this.identity.tenant
            ? [
                this.tenantNamed('domainId' as FieldName, 'Kept in', (row) => this.heldIn(row)),
                { id: 'kind' as FieldName, hidden: true },
              ]
            : []),
        ],
        rowMethods: this.present([
          [methods.describeGroup, { label: 'Change the description', icon: 'edit' }],
          [
            methods.addGroupMember,
            {
              label: 'Add a person',
              icon: 'person_add',
              labels: { userId: 'Person', ...periodWords },
              throughDay: periodEnds,
            },
          ],
          [
            methods.giveGroupRole,
            {
              label: 'Give a role',
              icon: 'badge',
              labels: { ...this.where(), ...periodWords },
              throughDay: periodEnds,
              fill: (row) => this.keptPlace(row),
              ...this.rolesWhere('role', methods.giveGroupRole),
            },
          ],
          [
            methods.deleteGroup,
            // The delete dialog asks the page's question, then the server's, which counts
            // the people and the roles that go with the group.
            { label: 'Delete', icon: 'delete', deletes: true, confirm: (row) => `Delete ${named(row)}?` },
          ],
        ]),
        listMethods: this.present([
          [methods.createGroup, { label: 'Add a group', icon: 'group_add', labels: this.where() }],
        ]),
        elements: [
          section({
            label: 'About the group',
            children: this.known(groups, fields).map(([name, label]) =>
              field({ name: name as FieldName, label, cols: 6 }),
            ),
          }),
        ],
      }),
      relatedConfigs: related,
    });
  }

  /**
   * The Groups page of an Auth whose roles a directory decides: the Auth keeps no groups
   * of its own, since the directory's groups do that job, and the entry stays in the
   * menus with a page that says so and names the directory, so a person looking for
   * Groups finds the answer in place of a missing entry. It is shown to whoever sees the
   * people, by the List grant on them. Nothing where the Auth keeps its own groups, or
   * where the description names no directory.
   */
  directoryGroups(): SaidPage | undefined {
    const directory = this.identity.rolesFrom;
    if (this.side.lists.groups || !directory) {
      return undefined;
    }
    const path = this.route('groups', 'groups');
    const scope: PermissionScope = { resource: this.side.lists.users as Resource, permission: ListPermission };
    return {
      path,
      scope,
      page: page({ label: 'Groups', icon: 'groups', route: [path], permission: scope }),
      says: {
        title: this.tenant ? 'Groups' : this.heading('Groups'),
        paragraphs: [
          `Here, ${directory} decides who holds which role, so the groups in ${directory} do the job that groups do in other applications.`,
          `To give several people a role at once, or take it away, change who is in the group in ${directory}. Each person's roles follow at their next sign-in.`,
          'There are no groups to keep in this application.',
        ],
      },
    };
  }

  /**
   * A tenant's invitations, or every link the whole application has mailed, each with
   * Withdraw where it still stands. Where the server says each link's state (the list has
   * `state`), the page opens on the links still open and filters by state and kind, a row
   * says the kind in words and who sent an invitation, Send again is offered on an
   * invitation that is open, has expired or could not be mailed, and the whole
   * application's list of an application without tenants carries Invite above it.
   */
  invitations(): RootConfig | undefined {
    const { lists, methods } = this.side;
    if (!lists.invitations) {
      return undefined;
    }
    const resource = lists.invitations as Resource;
    const byState = this.has(resource, 'state');
    // The tenant a link invites into, where the application has tenants.
    const tenantColumn: Named[] = this.identity.tenant ? [['tenantId', nameInWords(this.identity.tenant)]] : [];
    let fields: Named[];
    if (this.tenant) {
      fields = byState
        ? [
            ['email', 'Email'],
            ['name', 'Name'],
            ['roleNames', 'Roles'],
            ['sentBy', 'Sent by'],
            ['createdAt', 'Sent'],
            ['expiresAt', 'Expires'],
            ['state', 'State'],
          ]
        : [
            ['email', 'Email'],
            ['name', 'Name'],
            ['roleNames', 'Roles'],
            ['createdAt', 'Sent'],
            ['expiresAt', 'Expires'],
            ['pending', 'Still open'],
          ];
    } else {
      fields = byState
        ? [
            ['state', 'State'],
            ['kind', 'Kind'],
            ['email', 'Email'],
            ['name', 'Name'],
            ...tenantColumn,
            ['roleNames', 'Roles'],
            ['sentBy', 'Sent by'],
            ['createdAt', 'Sent'],
            ['expiresAt', 'Expires'],
          ]
        : [
            ['kind', 'Kind'],
            ['email', 'Email'],
            ['name', 'Name'],
            ...tenantColumn,
            ['roleNames', 'Roles'],
            ['createdAt', 'Sent'],
            ['expiresAt', 'Expires'],
            ['consumedAt', 'Used'],
          ];
    }
    // Whether the list says where a link that names no tenant gives its roles: the whole
    // application's list, in an application with tenants, where the reader may read the
    // mark of an invitation into every tenant.
    const placed = !this.tenant && this.identity.tenant ? this.has(resource, 'everyTenant') : false;
    // Whether the list can tell the first administrator's own invitation, which nobody
    // sent: where it says the place, and the reader may read who sent a link.
    const sender = placed && this.has(resource, 'invitedByUserId');
    // Whether the list can tell a link whose message could not be mailed: the whole
    // application's list, where the reader may read when the mail failed.
    const unmailed = !this.tenant && this.has(resource, 'mailFailedAt');
    const into = (row: RecordData): string => String(row['tenantId'] ?? '') || this.invitedInto(row, placed, sender);
    // Read with each row and not drawn. Where the server says each link's state, the
    // whole application's list reads each of these it has, and a tenant's the mark of an
    // invitation that makes a tenant, where it has it.
    let unseen: string[];
    if (byState) {
      unseen = (
        this.tenant ? ['makesTenant'] : ['everyTenant', 'invitedByUserId', 'mailFailedAt', 'makesTenant']
      ).filter((name) => this.has(resource, name));
    } else {
      unseen = [
        ...(placed ? ['everyTenant'] : []),
        ...(sender ? ['invitedByUserId'] : []),
        ...(unmailed ? ['mailFailedAt'] : []),
      ];
    }
    return rootConfig({
      page: this.tenant ? { label: 'Invitations', icon: 'mail' } : { label: 'Mailed links', icon: 'forward_to_inbox' },
      routeData: {
        route: this.route('invitations', this.tenant ? 'invitations' : 'mailed-links'),
        hasViewRoute: false,
      },
      parentConfig: listViewConfig({
        title: this.tenant ? 'Invitations' : this.heading('Mailed links'),
        primaryResource: resource,
        showViewButton: false,
        showRowCount: true,
        ...(byState ? { opensWith: [{ field: 'state', operator: 'eq', value: 'open' }] } : {}),
        // The tenant a link invites into is named, where the tenant record can be read,
        // and a link that names none says where its roles are held instead. A link whose
        // message could not be mailed says so where its dates would be. Where the server
        // says each link's state, its state and kind are said in words, and who sent it
        // is said but not filtered by.
        listColumns: [
          ...this.columns(resource, fields).map((column): ColumnConfig => {
            if (column.id === 'tenantId') {
              return this.tenantNamed(column.id, column.header ?? '', into);
            }
            if (column.id === 'state' && byState) {
              return { ...linkStateColumn };
            }
            if (column.id === 'kind' && byState) {
              return { ...linkKindColumn };
            }
            if (column.id === 'sentBy') {
              return { ...column, filterable: false };
            }
            return unmailed ? this.unmailedCell(column) : column;
          }),
          ...unseen.map((name) => ({ id: name as FieldName, hidden: true })),
        ],
        rowMethods: this.present([
          [
            methods.withdrawInvitation,
            {
              label: 'Withdraw',
              icon: 'cancel_schedule_send',
              // An invitation that was used or withdrawn has nothing left to withdraw;
              // where the server says each link's state, an open invitation of a person
              // alone has.
              when: (row) => {
                if (byState) {
                  return row['state'] === 'open' && this.personInvitation(row);
                }
                return this.tenant ? row['pending'] === true : !row['consumedAt'];
              },
              confirm: (row) => `Withdraw the invitation sent to ${String(row['email'])}?`,
            },
          ],
          ...(byState ? [this.sendAgain()] : []),
        ]),
        // A tenant's list carries Invite, and so does the whole application's of an
        // application without tenants, where the server says each link's state.
        listMethods: this.tenant
          ? this.present([
              [
                methods.invite,
                { label: 'Invite', icon: 'send', says: inviteSays, ...this.rolesWhere('roles', methods.invite) },
              ],
            ])
          : this.present(byState && !this.identity.tenant ? [this.inviting()] : []),
        elements: [],
      }),
    });
  }

  /**
   * Invite as the Accounts page and a tenant's People page present it, and the Mailed
   * links page of an application without tenants: one presentation, so the two cannot
   * differ.
   */
  private inviting(): [string | undefined, Omit<MethodPresentation, 'method'>] {
    const { methods } = this.side;
    return [
      methods.invite,
      {
        label: 'Invite',
        icon: 'send',
        says: inviteSays,
        labels: this.where(),
        ...this.rolesWhere('roles', methods.invite),
      },
    ];
  }

  /**
   * Send again, on a mailed link that is an invitation of a person and is open, has
   * expired or could not be mailed: it mails a new link, and the one mailed before stops
   * working, which the question says of an open one.
   */
  private sendAgain(): [string | undefined, Omit<MethodPresentation, 'method'>] {
    return [
      this.side.methods.resendInvitation,
      {
        label: 'Send again',
        icon: 'send',
        when: (row) => resendable.includes(String(row['state'] ?? '')) && this.personInvitation(row),
        confirm: (row) =>
          row['state'] === 'open'
            ? `Send the invitation to ${String(row['email'])} again? The link mailed before stops working.`
            : `Send the invitation to ${String(row['email'])} again?`,
        answered: mailed('The invitation is on its way.'),
      },
    ];
  }

  /**
   * Whether a mailed link is an invitation of a person, which Withdraw and Send again act
   * on: every row of a tenant's list is one; on the whole application's list a row whose
   * kind is an invitation and whose first sign-in does not make a tenant, where the list
   * marks that.
   */
  private personInvitation(row: RecordData): boolean {
    return (this.tenant || row['kind'] === 'invitation') && row['makesTenant'] !== true;
  }

  /**
   * The invitations that make a tenant and still stand, each with Withdraw, and above the
   * list the method that sends one: staff bring an organization in by inviting one
   * person, and that person's first sign-in makes the tenant, so nobody creates a tenant
   * directly. The whole application's alone, for the Auth whose people make the tenants.
   *
   * The list and the method's form are the server's: a row carries the tenant record's
   * fields as staff entered them, each under the record's name (`sectorName`), and the
   * method takes the same fields, so the columns and the form's inputs follow the record
   * with nothing written here for it. The starting role is picked from the roles the
   * server lists for the invitation, each by its name and description. A field the
   * caller may not read on the tenant record is absent from a row, and its cell is
   * empty. The caller sees an action only while their roles grant its method, as on
   * every list. To change an invitation's details, it is withdrawn and another sent,
   * which the question before a withdrawal says.
   */
  invitedTenants(): RootConfig | undefined {
    const { lists, methods } = this.side;
    if (!lists.invitedTenants) {
      return undefined;
    }
    const resource = lists.invitedTenants as Resource;
    const record = this.identity.tenant ?? 'Tenant';
    // The fields of the tenant record, as the list and the method name them: the
    // record's name, then the field's.
    const prefix = record.charAt(0).toLowerCase() + record.slice(1);
    const directoryOnly = `${prefix}DirectoryOnly`;
    const ofRecord = (this.resourceMeta(resource)?.fields ?? [])
      .map((candidate) => String(candidate.fieldName))
      .filter(
        (name) => name !== directoryOnly && name.startsWith(prefix) && /^[A-Z0-9]/.test(name.slice(prefix.length)),
      );
    const fields: Named[] = [
      ...ofRecord.map((name): Named => [name, nameInWords(name)]),
      [directoryOnly, 'Directory only'],
      ['defaultRole', 'Starting role'],
      ['email', 'Invited'],
      ['name', 'Name'],
      ['createdAt', 'Sent'],
      ['expiresAt', 'Expires'],
    ];
    // What the tenants are called, many of them: the list's own name says it
    // (CrewInvitedSectors), since the generator names the list for the record.
    const listed = lists.invitedTenants.startsWith(`${this.identity.auth}Invited`)
      ? lists.invitedTenants.slice(`${this.identity.auth}Invited`.length)
      : `${record}s`;
    const title = `Invited ${nameInLowerWords(listed)}`;
    // The tenant a row would make, by the name staff gave it where the caller may read it.
    const nameField = this.identity.tenantResource
      ? this.resourceMeta(this.identity.tenantResource as Resource)?.nameField
      : undefined;
    const nameKey = nameField ? `${prefix}${nameField.charAt(0).toUpperCase()}${nameField.slice(1)}` : undefined;
    const made = (row: RecordData): string => {
      const name = nameKey ? row[nameKey] : undefined;
      return typeof name === 'string' && name !== '' ? name : `the ${this.tenantWord}`;
    };
    return rootConfig({
      page: { label: title, icon: 'domain_add' },
      // No page lives at it: the tenants page draws the list (invitedTenantsConfig).
      routeData: { route: `${this.base}-invited-${kebab(listed)}`, hasViewRoute: false },
      parentConfig: listViewConfig({
        title,
        primaryResource: resource,
        showViewButton: false,
        showRowCount: true,
        listColumns: [
          ...this.columns(resource, fields),
          // Read with each row and not drawn: what Withdraw is filled from.
          ...this.columns(resource, [['id', 'Id']]).map((column) => ({ ...column, hidden: true })),
        ],
        rowMethods: this.present([
          [
            methods.withdrawInvitedTenant,
            {
              label: 'Withdraw',
              icon: 'cancel_schedule_send',
              fill: (row) => ({ invitationId: row['id'] }),
              confirm: (row) =>
                `Withdraw the invitation sent to ${String(row['email'])}? Its link stops working, and ${made(row)} is not set up. To change an invitation's details, withdraw it and send another.`,
              successMessage: 'The invitation is withdrawn.',
            },
          ],
        ]),
        listMethods: this.present([
          [
            methods.inviteTenant,
            {
              label: `Invite ${withArticle(this.tenantWord)}`,
              icon: 'send',
              labels: {
                email: "Person's email",
                name: "Person's name",
                [directoryOnly]: 'Entered through its directory only',
                defaultRole: "Role its directory's people start with",
              },
              shows: { defaultRole: ['name', 'description'] },
            },
          ],
        ]),
        elements: [],
      }),
    });
  }

  /**
   * Every session of the Auth's people, each with End the session: the whole application's
   * alone. A tenant's side names its people's sessions too, for the list under a person,
   * and gets no page of them. Where the server says each session's state in one word (the
   * list has `state`), the page opens on the live sessions and a row says whose the
   * session is, how it signed in, the browser, marking the session the reader is using,
   * and its state, by which the list filters (Live, Timed out, Ended); the username opens
   * the account where the person's id names the list of the accounts. Otherwise a row
   * says whether the session ended.
   */
  sessions(): RootConfig | undefined {
    const { lists } = this.side;
    if (!lists.sessions || this.tenant) {
      return undefined;
    }
    const resource = lists.sessions as Resource;
    const byState = this.has(resource, 'state');
    const opensAccount = byState && this.namesAccount(resource);
    const listColumns: ColumnConfig[] = byState
      ? [
          ...this.columns(resource, [['username', 'Username']]).map((column) => ({ ...column, opensRow: true })),
          ...this.columns(resource, [['name', 'Name']]),
          ...this.sessionDetails(resource),
          ...this.columns(resource, sessionColumns),
          { ...sessionStateColumn },
          // Read with each row and not drawn: the Browser cell marks the reader's own by it.
          ...(this.has(resource, 'id') ? [{ id: 'id' as FieldName, hidden: true }] : []),
        ]
      : this.columns(resource, [['username', 'Username'], ...sessionColumns, ['expired', 'Expired']]);
    return rootConfig({
      page: { label: 'Sessions', icon: 'devices' },
      routeData: { route: this.route('sessions', 'sessions'), hasViewRoute: false },
      parentConfig: listViewConfig({
        title: this.heading('Sessions'),
        primaryResource: resource,
        showViewButton: opensAccount,
        ...(opensAccount ? { rowRoute: 'userId' as FieldName } : {}),
        ...(byState ? { opensWith: [{ field: 'state', operator: 'eq', value: 'live' }] } : {}),
        showRowCount: true,
        listColumns,
        rowMethods: this.onSession(),
        elements: [],
      }),
    });
  }

  /**
   * The names whose failed sign-ins are being counted or are locked out, each with Unlock:
   * the whole application's alone. Where the server says what each row counts (the list
   * has `kind`), a row says it in words (a name, mail to an address, wrong codes), the
   * account the count is kept for, the count against its limit or as how many were sent or
   * wrong, and how long it is locked, and the list filters by whether it is locked; the
   * account opens where the person's id names the list of the accounts. Otherwise a row
   * says the name, the count and the lock as they are stored.
   */
  signInAttempts(): RootConfig | undefined {
    const { lists, methods } = this.side;
    if (!lists.signInAttempts) {
      return undefined;
    }
    const resource = lists.signInAttempts as Resource;
    const byKind = this.has(resource, 'kind');
    const opensAccount = byKind && this.namesAccount(resource);
    const listColumns: ColumnConfig[] = byKind
      ? [
          ...this.columns(resource, [['subject', 'Username']]).map((column) => ({
            ...column,
            valueGetter: (row: RecordData) => attemptSubject(row),
          })),
          ...this.columns(resource, [['account', 'Account']]).map((column) => ({
            ...column,
            opensRow: true,
            filterable: false,
            sortable: false,
            valueGetter: (row: RecordData) => attemptAccount(row),
          })),
          ...this.columns(resource, [['failures', 'Count']]).map((column) => ({
            ...column,
            filterable: false,
            valueGetter: (row: RecordData) => attemptCount(row),
          })),
          ...this.columns(resource, [['state', 'State']]).map((column) => ({
            ...column,
            sortable: false,
            filterChoices: attemptStateWords,
            valueGetter: (row: RecordData) => attemptState(row, Date.now()),
          })),
          ...this.columns(resource, [['updatedAt', 'Last change']]),
          // Read with each row and not drawn: the cells above say them.
          ...this.known(resource, [
            ['name', ''],
            ['kind', ''],
            ['failureLimit', ''],
            ['lockedUntil', ''],
          ]).map(([name]) => ({ id: name as FieldName, hidden: true })),
        ]
      : this.columns(resource, [
          ['name', 'Name'],
          ['failures', 'Failed tries'],
          ['lockedUntil', 'Locked until'],
          ['updatedAt', 'Last try'],
        ]);
    return rootConfig({
      page: { label: 'Failed sign-ins', icon: 'gpp_bad' },
      routeData: { route: this.route('signInAttempts', 'failed-sign-ins'), hasViewRoute: false },
      parentConfig: listViewConfig({
        title: this.heading('Failed sign-ins'),
        primaryResource: resource,
        showViewButton: opensAccount,
        ...(opensAccount ? { rowRoute: 'userId' as FieldName } : {}),
        ...(byKind ? { emptyMessage: 'No sign-in is locked or being counted.' } : {}),
        showRowCount: true,
        listColumns,
        rowMethods: this.present([
          [
            methods.unlockSignIn,
            {
              label: 'Unlock',
              icon: 'lock_open',
              confirm: (row) =>
                byKind ? unlockQuestion(row) : `Unlock ${String(row['name'])}? The count of failed tries starts over.`,
            },
          ],
        ]),
        elements: [],
      }),
    });
  }

  /**
   * The audit log: what was done to the Auth's accounts, roles, groups and sign-in
   * settings, newest first, a row for each act: when, who acted, what was done, to whom or
   * to what, the role it names, on the whole application's side the tenant it was done
   * in, and why. A tenant's side lists the rows done in that tenant. The server writes the
   * words of a row (`who`, `what`, `doneTo`) as it reads the row, so the page holds no
   * sentence of the log: its own words are the labels and the act filter's choices
   * (auditActWords). Who acted and what was done are drawn over as many lines as their
   * words take (`wraps`), since a row is read for them whole; every other column is one
   * line. A row done to an account opens the account where the person's id names the
   * list of the accounts. The list is built as it is read, so the page asks for
   * no total and sorts by the time alone. It draws no search box: a box would search the
   * names a row stores, not the words its cells draw.
   */
  auditLog(): RootConfig | undefined {
    const { lists } = this.side;
    if (!lists.auditLog) {
      return undefined;
    }
    const resource = lists.auditLog as Resource;
    const opensAccount = this.namesAccount(resource);
    // A column of the row's field that draws the words the server wrote beside it.
    const drawn = (field: string, header: string, words: string): ColumnConfig[] =>
      this.columns(resource, [[field, header]]).map((column) => ({
        ...column,
        sortable: false,
        valueGetter: (row: RecordData) => rowText(row, words),
      }));
    const listColumns: ColumnConfig[] = [
      ...this.columns(resource, [['at', 'When']]),
      ...drawn('actorUsername', 'Who', 'who').map((column) => ({ ...column, wraps: true })),
      ...drawn('act', 'What', 'what').map((column) => ({ ...column, wraps: true, filterChoices: auditActWords })),
      ...drawn('subjectName', 'Done to', 'doneTo').map((column) => ({ ...column, opensRow: true })),
      ...this.columns(resource, [['role', 'Role']]).map((column) => ({ ...column, sortable: false })),
      ...(this.tenant
        ? []
        : this.columns(resource, [['tenantName', nameInWords(this.identity.tenant ?? 'Tenant')]]).map((column) => ({
            ...column,
            sortable: false,
            filterable: false,
          }))),
      ...this.columns(resource, [['reason', 'Reason']]).map((column) => ({
        ...column,
        sortable: false,
        filterable: false,
      })),
      // Read with each row and not drawn: the cells above say them, and a row opens by its person's id.
      ...this.known(resource, [
        ['who', ''],
        ['what', ''],
        ['doneTo', ''],
        ['userId', ''],
        ['subjectKind', ''],
      ]).map(([name]) => ({ id: name as FieldName, hidden: true })),
    ];
    return rootConfig({
      page: { label: 'Audit log', icon: 'fact_check' },
      routeData: { route: this.route('auditLog', 'audit-log'), hasViewRoute: false },
      parentConfig: listViewConfig({
        title: this.tenant ? 'Audit log' : this.heading('Audit log'),
        primaryResource: resource,
        showViewButton: opensAccount,
        ...(opensAccount ? { rowRoute: 'userId' as FieldName } : {}),
        emptyMessage: 'Nothing has been recorded yet.',
        showRowCount: false,
        showSearchBox: false,
        listColumns,
        rowMethods: false,
        elements: [],
      }),
    });
  }

  /**
   * The Auth's sign-in methods, one row each: who can sign in with it, which is how wide
   * the method is and is fixed in the application's code, and whether a person with no
   * invitation is admitted, which an administrator chooses here. The whole application's
   * alone. A method that is invite only offers Open sign-up, and one that is open
   * offers Make invite only; a method whose directory gives the roles offers neither,
   * nor does one whose registration carries a rule of its own, which the application's
   * code decides, and the row says why. A method that was opened when its registration
   * admitted someone else is invite only until it is opened again: the server says for
   * whom it was opened, and the row offers Open sign-up. The caller sees an action only
   * while their roles grant the method, as on every list.
   *
   * Opening a method is a warning the server writes for that method (who will be
   * admitted, and what each of them gets), confirmed by typing a word: the method
   * declares both, and the library's dialog draws them. Without tenants the dialog also
   * asks for the role each new person gets, listed with its description, from the roles
   * the caller may give a person directly, which is what the server lists; with tenants a
   * person who signs up creates a tenant of their own and gets no role here. While a
   * method is open the page says so above the list, in the warning colors.
   *
   * Where the description names the Auth's sign-in settings, the page opens with them,
   * above the methods: whether everyone is asked for a second factor, and for how long a
   * remembered browser skips it (secondFactor).
   */
  signIn(): RootConfig | undefined {
    const { lists, methods } = this.side;
    if (!lists.signInMethods) {
      return undefined;
    }
    const resource = lists.signInMethods as Resource;
    const fromRow = (row: RecordData): Record<string, unknown> => ({ name: row['name'] });
    const settings = lists.signInSettings ? { above: [this.secondFactor(lists.signInSettings as Resource)] } : {};
    return rootConfig({
      page: { label: 'Sign-in', icon: 'login' },
      routeData: { route: this.route('signIn', 'sign-in'), hasViewRoute: false },
      parentConfig: listViewConfig({
        title: this.heading('Sign-in'),
        primaryResource: resource,
        showViewButton: false,
        showRowCount: false,
        ...settings,
        notice: openToSignUp,
        listColumns: [
          ...this.columns(resource, [
            ['label', 'Sign-in method'],
            ['admits', 'Who can sign in with it'],
          ]),
          ...this.columns(resource, [['openSignUp', 'Sign-up']]).map((column) => ({
            ...column,
            valueGetter: signUpChoice,
            filterable: false,
          })),
          // The role a new person gets is chosen where the application has no tenants.
          ...(lists.signUpRoles ? this.columns(resource, [['defaultRole', 'Role a new person gets']]) : []),
          ...this.columns(resource, [['says', 'A person with no invitation']]),
          // Whether a person may ask for a reset link themselves, where the Auth has a
          // password to reset: the password method's row says, and the other rows say nothing.
          ...(methods.setSelfServiceReset
            ? this.columns(resource, [['selfServiceReset', 'People can reset their own password']]).map((column) => ({
                ...column,
                valueGetter: ownReset,
                filterable: false,
              }))
            : []),
          // Read with each row and not drawn: what the actions are offered by and filled from.
          ...this.columns(resource, [
            ['name', 'Name'],
            ['directoryGivesRoles', 'Directory gives roles'],
            ['ownRule', 'Decided by its own rule'],
          ]).map((column) => ({ ...column, hidden: true })),
        ],
        rowMethods: this.present([
          [
            methods.openSignUp,
            {
              label: 'Open sign-up',
              icon: 'public',
              // A method that is open already has nothing to open, and a directory that
              // gives the roles, or the registration's own rule, decides who signs in.
              when: (row) => row['openSignUp'] !== true && !decidedElsewhere(row),
              fill: fromRow,
              labels: { defaultRole: 'Role each new person gets' },
              shows: { defaultRole: ['name', 'description'] },
              successMessage: 'The method is open to sign-up.',
            },
          ],
          [
            methods.makeInviteOnly,
            {
              label: 'Make invite only',
              icon: 'lock',
              when: (row) => row['openSignUp'] === true,
              fill: fromRow,
              confirm: 'People who already have accounts keep them. New people will need an invitation.',
              successMessage: 'The method is invite only.',
            },
          ],
          // Whether people may reset their own password is the password method's alone, and
          // one method says it either way: the page offers the change that is left to make.
          [
            methods.setSelfServiceReset,
            {
              label: 'Let people reset their own password',
              icon: 'lock_reset',
              when: (row) => row['name'] === 'password' && row['selfServiceReset'] !== true,
              fill: () => ({ on: true }),
              confirm:
                'The sign-in page will offer "Forgot your password?". A person who asks is mailed a link to the email address on their account.',
              successMessage: 'People can now ask for a reset link at the sign-in page.',
            },
          ],
          [
            methods.setSelfServiceReset,
            {
              label: 'Stop people resetting their own password',
              icon: 'lock',
              when: (row) => row['name'] === 'password' && row['selfServiceReset'] === true,
              fill: () => ({ on: false }),
              confirm:
                'The sign-in page will no longer offer "Forgot your password?". A link already mailed still works, and an administrator can still send one.',
              successMessage: 'People can no longer ask for a reset link at the sign-in page.',
            },
          ],
        ]),
        elements: [],
      }),
    });
  }

  /**
   * The Sign-in page's first list, "Second factor": the Auth's sign-in settings as the
   * server says them, one line whether everyone is asked for a second factor and one for
   * how long a remembered browser skips it, each in a sentence. The second factor's line
   * offers Stop requiring it while it is required, which the server's warning and typed
   * word confirm, and Require it while it is not, which a plain question confirms; the
   * remembered browser's line offers Change how long, picked from the lengths the server
   * lists. The caller sees an action only while their roles grant the method. None of
   * the three names a target row, so each is filled from the row, with nothing: a list
   * offers a method that names no row on its rows only where the page fills it. While the
   * second factor is not required the list says so above it, in the warning colors.
   */
  private secondFactor(resource: Resource): ListViewConfig {
    const { methods } = this.side;
    return listViewConfig({
      title: 'Second factor',
      primaryResource: resource,
      showViewButton: false,
      showRowCount: false,
      collapsible: false,
      showSearchBox: false,
      notice: secondFactorOff,
      listColumns: [
        ...this.columns(resource, [['says', 'What happens at sign-in']]).map((column) => ({
          ...column,
          filterable: false,
          sortable: false,
        })),
        // Read with each row and not drawn: what the actions are offered by.
        ...this.columns(resource, [
          ['name', 'Name'],
          ['requireSecondFactor', 'Second factor required'],
          ['rememberBrowserDays', 'Days a browser is remembered'],
        ]).map((column) => ({ ...column, hidden: true })),
      ],
      rowMethods: this.present([
        [
          methods.stopRequiringSecondFactor,
          {
            label: 'Stop requiring it',
            icon: 'lock_open',
            when: (row) => row['name'] === secondFactorLine && row['requireSecondFactor'] === true,
            fill: () => ({}),
            successMessage: 'A second factor is no longer required.',
          },
        ],
        [
          methods.requireSecondFactor,
          {
            label: 'Require it',
            icon: 'lock',
            when: (row) => row['name'] === secondFactorLine && row['requireSecondFactor'] !== true,
            fill: () => ({}),
            confirm:
              'Everyone will be asked for a mailed code at their next sign-in, unless their directory already asked for one or their browser is remembered.',
            successMessage: 'A second factor is required again.',
          },
        ],
        [
          methods.setRememberedBrowsers,
          {
            label: 'Change how long',
            icon: 'schedule',
            when: (row) => row['name'] === rememberedBrowserLine,
            fill: () => ({}),
            labels: { length: 'Remember a browser for' },
            successMessage: 'How long a browser is remembered is changed.',
          },
        ],
      ]),
      elements: [],
    });
  }

  /**
   * Break glass: a person takes a role for a set time and says why. The whole
   * application's alone, for an Auth whose roles the application gives by hand; in an
   * application with tenants the role is taken in one tenant, and without them it is a
   * role of the whole application, with no tenant to choose.
   *
   * "Take a role" above the first list opens the method's dialog: the tenant, the role,
   * how long, and why, each the method's own request field, the role and the length
   * picked from the lists the server offers. The role goes to the person who asks and
   * nobody else: the method names no person. "Held right now" lists the roles held for a
   * set time with a reason, whoever holds them, each with who, where, why, when it ends
   * and how long is left, and End now, which is the ordinary removal of the role and is
   * offered to whoever may run it. "Ended" lists the ones whose time is over, which the
   * server keeps until the person next signs in. The page is shown to whoever may list
   * the roles held for a set time, as every list page is.
   */
  breakGlass(): RootConfig | undefined {
    const { lists, methods } = this.side;
    if (this.tenant || !lists.takenRoles) {
      return undefined;
    }
    const taken = lists.takenRoles as Resource;
    const tenant = nameInWords(this.identity.tenant ?? 'Tenant');
    // Who holds which role where, and why: what both lists say of a row.
    const held: ColumnConfig[] = [
      ...this.columns(taken, [
        ['username', 'Username'],
        ['name', 'Name'],
      ]),
      ...(this.identity.tenant && this.has(taken, 'kind')
        ? [this.tenantNamed('domainId' as FieldName, tenant, (row) => this.heldIn(row))]
        : []),
      ...this.columns(taken, [
        ['role', 'Role'],
        ['reason', 'Why'],
      ]),
      // Read with each row and not drawn: what End now is filled from.
      ...this.columns(taken, [
        ['kind', 'Kind'],
        ['userId', 'User'],
        ...(this.identity.tenant ? [] : ([['domainId', 'Domain']] as Named[])),
      ]).map((column) => ({ ...column, hidden: true })),
    ];
    // No format of the page's own: the list writes each as it writes every moment, a
    // far-off one with its whole year (momentFormat).
    const when = (id: string, header: string): ColumnConfig[] =>
      this.has(taken, id) ? [{ id: id as FieldName, header, filterable: false }] : [];
    const ended = listViewConfig({
      title: 'Ended',
      primaryResource: taken,
      showViewButton: false,
      showRowCount: true,
      collapsible: false,
      showSearchBox: false,
      filter: () => 'ended:eq:true',
      listColumns: [...held, ...when('startsAt', 'From'), ...when('endsAt', 'Ended')],
      rowMethods: false,
      elements: [],
    });
    return rootConfig({
      page: { label: 'Break glass', icon: 'lock_open' },
      routeData: { route: this.route('breakGlass', 'break-glass'), hasViewRoute: false },
      parentConfig: listViewConfig({
        title: 'Held right now',
        primaryResource: taken,
        showViewButton: false,
        showRowCount: true,
        showSearchBox: false,
        filter: () => 'ended:eq:false',
        listColumns: [
          ...held,
          // When it ends and how long is left, as the page was read.
          ...(this.has(taken, 'endsAt')
            ? [
                {
                  id: 'endsAt' as FieldName,
                  header: 'Ends',
                  valueGetter: (row: RecordData): string => endsIn(row['endsAt'], Date.now()),
                  filterable: false,
                },
              ]
            : []),
        ],
        rowMethods: this.present([
          [
            methods.removeRole,
            {
              label: 'End now',
              icon: 'timer_off',
              fill: (row) => this.heldRole(row),
              successMessage: 'The role is ended.',
            },
          ],
        ]),
        listMethods: this.present([
          [
            methods.takeRole,
            {
              label: 'Take a role',
              icon: 'lock_open',
              labels: { domain: tenant, length: 'For how long', reason: 'Why you need it' },
              shows: { role: ['name', 'description'] },
              successMessage: 'You hold the role. It ends by itself when the time is over.',
            },
          ],
        ]),
        below: [ended],
        elements: [],
      }),
    });
  }

  /**
   * The columns a list of people leads with: the person's name, which is the link to the
   * person's page, then the username and the email address. A person with no name is
   * named by the username, so every row has words to press. Where the list has no name,
   * the username leads and is the link. The address is drawn whole (`wraps`): a list of
   * people is read for who someone is, and an address cut short hides its domain.
   */
  private leadingColumns(users: Resource): ColumnConfig[] {
    const username = this.columns(users, [['username', 'Username']]);
    const email = this.columns(users, [['email', 'Email']]).map((column) => ({ ...column, wraps: true }));
    if (!this.has(users, 'name')) {
      return [...username.map((column) => ({ ...column, opensRow: true })), ...email];
    }
    const name: ColumnConfig = {
      id: 'name' as FieldName,
      header: 'Name',
      opensRow: true,
      valueGetter: (row: RecordData) => {
        const named = row['name'];
        return typeof named === 'string' && named !== '' ? named : String(row['username'] ?? '');
      },
    };
    return [name, ...username, ...email];
  }

  /**
   * What a person's page is headed by: the name with the username beside it ("Ada
   * Lovelace (ada)"), the one of the two the row holds where it holds one, and the page's
   * word, "Person" or "Account", where the reader is shown neither.
   */
  private personTitle(row: RecordData): string {
    const name = typeof row['name'] === 'string' ? row['name'] : '';
    const username = typeof row['username'] === 'string' ? row['username'] : '';
    if (name !== '' && username !== '') {
      return `${name} (${username})`;
    }
    return name || username || (this.tenant ? 'Person' : 'Account');
  }

  /**
   * The fields of a person's page, each where the schema carries the field it reads. The
   * page says the state as the list does (statesOf), on one line, drawn only where there
   * is something to say, and whether the email address is confirmed (emailConfirmed). The
   * fields those two read are held by the page's form and not drawn: a field the page
   * says in words reads the form's values, and the form holds a field the page names.
   * Where the list says how many devices the person trusts (trustedDevices), the page
   * says the number beside the last sign-in.
   */
  private personFields(users: Resource): ConfigElement[] {
    const drawn = (named: Named[]): ConfigElement[] =>
      this.known(users, named).map(([name, label]) => field({ name: name as FieldName, label, cols: 4 }));
    return [
      ...drawn([
        ['username', 'Username'],
        ['name', 'Name'],
        ['email', 'Email'],
      ]),
      ...(this.has(users, 'emailVerifiedAt')
        ? [
            computedDisplayField({
              label: 'Email confirmed',
              cols: 4,
              calculatedValue: (values: RecordData | undefined) => emailConfirmed(values),
              shouldRender: (values: RecordData | undefined) => emailConfirmed(values) !== '',
            }),
          ]
        : []),
      // The state, where the schema carries the field the list's State column is on.
      ...(this.has(users, 'disabled')
        ? [
            computedDisplayField({
              label: 'State',
              cols: 4,
              calculatedValue: (values: RecordData | undefined) => this.statesOf(values).join(', '),
              shouldRender: (values: RecordData | undefined) => this.statesOf(values).length > 0,
            }),
          ]
        : []),
      ...drawn([
        ['lastSignInAt', 'Last sign-in'],
        ['trustedDevices', 'Trusted devices'],
        ['cannotEnter', 'Cannot enter'],
        ['createdAt', 'Created'],
      ]),
      // Held by the form for the words above and for the methods offered, and not drawn.
      ...[
        ...this.known(users, [...this.stateLines(), ['emailVerifiedAt', 'Email confirmed']]).map(([name]) => name),
        ...this.lockOf(users),
        ...this.tenantFacts(users),
      ].map((name) => field({ name: name as FieldName, cols: 4, shouldRender: false })),
    ];
  }

  /**
   * The roles a person holds, under the person's row: one list, each role saying where
   * it comes from. A role of the person's own says "Their own", carries the reason it
   * was given for beside when it ends, and is taken away here, after the server's own
   * question (the method's warning): whose role goes, and where it is held. A role that
   * comes through a group names the group and links to the group's page, where it is
   * changed: the group loses the role there, or the person leaves the group. Where the
   * server's list holds a person's own roles alone (a description from before the one
   * list), the roles held through a group are a second list under it
   * (rolesThroughGroupsOf). Give a role is offered above the list as well
   * as in the person's menu (giveRole), the same dialog in both places.
   */
  private rolesOf(): ChildResourceConfig | undefined {
    const { lists, methods } = this.side;
    if (!lists.roles) {
      return undefined;
    }
    const resource = lists.roles as Resource;
    // Whether the list holds the roles that come through a group too, each naming it:
    // the Auth keeps groups, and the list says which group a role comes through. An Auth
    // that keeps none has nothing to say of where a role comes from.
    const oneList = lists.groups !== undefined && this.has(resource, 'groupName');
    const own = (row: RecordData): boolean => !row['groupId'];
    // A row that comes through a group opens the group's page, where the application
    // mounts one and the row names a group of it (linksToGroup).
    const link = oneList ? this.linksToGroup(resource) : undefined;
    const comesFrom: ColumnConfig[] = oneList
      ? [
          { id: 'groupName' as FieldName, header: 'Comes from', valueGetter: (row: RecordData) => this.comesFrom(row) },
          // Read with each row and not drawn: which rows are the person's own, for a
          // tenant's row whether the group is the whole application's, and what the row
          // opens its group's page by.
          ...this.columns(resource, [
            ['groupId', 'Group'],
            ['globalGroup', 'Group of the whole application'],
            ...(link && link !== 'groupId' ? ([[link, 'Group page']] as Named[]) : []),
          ]).map((column) => ({ ...column, hidden: true })),
        ]
      : [];
    if (this.tenant) {
      return listViewConfig({
        title: 'Roles held here',
        primaryResource: resource,
        parentRelation: { parentKey: 'id' as FieldName, childKey: 'userId' as FieldName },
        showViewButton: link !== undefined,
        ...(link ? { rowRoute: link } : {}),
        collapsible: false,
        emptyMessage: 'This person holds no role here.',
        listColumns: [
          ...this.columns(resource, [['role', 'Role']]),
          ...comesFrom,
          ...this.columns(resource, [
            ['everyDomain', `In every ${this.tenantWord}`],
            ['createdAt', 'Given'],
            ...periodColumns,
            ['reason', 'Why'],
          ]),
        ],
        rowMethods: this.present([
          [
            methods.removeRole,
            {
              label: 'Take the role away',
              icon: 'person_remove',
              // A role that comes through a group is not the person's to lose here.
              when: own,
            },
          ],
        ]),
        listMethods: this.present([[methods.assignRole, this.giveRole()]]),
        elements: [],
      });
    }
    // The whole application's roles are held by the person's account, in the whole
    // application, in one tenant, or in every tenant: a role row names its person by the
    // id of their account, and the methods that give and take one take that id, which
    // the page fills from the row.
    return listViewConfig({
      title: 'Roles held',
      primaryResource: resource,
      parentRelation: { parentKey: 'id' as FieldName, childKey: 'userId' as FieldName },
      showViewButton: link !== undefined,
      ...(link ? { rowRoute: link } : {}),
      collapsible: false,
      emptyMessage: 'This person holds no role.',
      listColumns: [
        ...this.columns(resource, [['role', 'Role']]),
        ...comesFrom,
        // Where the role is held: the tenant by its name, where the tenant record can
        // be read, and in words for a role held in every tenant or the whole application.
        // An application without tenants holds every role in one place, and says none.
        ...(this.has(resource, 'kind') && this.identity.tenant
          ? [
              this.tenantNamed('domainId' as FieldName, 'Held in', (row) => this.heldIn(row)),
              // Read with each row and not drawn: what the words and the methods are filled from.
              { id: 'kind' as FieldName, hidden: true },
            ]
          : []),
        ...this.columns(resource, [['createdAt', 'Given'], ...periodColumns, ['reason', 'Why']]),
      ],
      rowMethods: this.present([
        [
          methods.removeRole,
          {
            label: 'Take the role away',
            icon: 'person_remove',
            // A role that comes through a group is not the person's to lose here. The
            // question is the server's: it names the person, whom a role row carries only
            // by an id.
            when: own,
            fill: (row) => this.heldRole(row),
          },
        ],
      ]),
      listMethods: this.present([[methods.assignRole, this.giveRole()]]),
      elements: [],
    });
  }

  /**
   * The roles a person holds through a group, under the person's row, where the server's
   * list of a person's roles holds their own alone (a description from before the one
   * list): each names its group. Nothing is changed from here: a group's role is taken
   * away on the group's page, and a person leaves a group there. Nothing where the one
   * list holds them (rolesOf).
   */
  private rolesThroughGroupsOf(): ChildResourceConfig | undefined {
    const { lists } = this.side;
    if (!lists.rolesThroughGroups || (lists.roles && this.has(lists.roles as Resource, 'groupName'))) {
      return undefined;
    }
    const resource = lists.rolesThroughGroups as Resource;
    const named: Named[] = [
      ['role', 'Role'],
      ['groupName', 'Group'],
    ];
    return listViewConfig({
      title: this.tenant ? 'Roles held here through a group' : 'Roles held through a group',
      primaryResource: resource,
      parentRelation: { parentKey: 'id' as FieldName, childKey: 'userId' as FieldName },
      showViewButton: false,
      collapsible: false,
      emptyMessage: 'No role comes to this person through a group.',
      listColumns: this.tenant
        ? this.columns(resource, [
            ...named,
            ['globalGroup', 'Group of the whole application'],
            ['everyDomain', `In every ${this.tenantWord}`],
            ...periodColumns,
          ])
        : [
            ...this.columns(resource, named),
            ...(this.has(resource, 'kind') && this.identity.tenant
              ? [
                  this.tenantNamed('domainId' as FieldName, 'Held in', (row) => this.heldIn(row)),
                  { id: 'kind' as FieldName, hidden: true },
                ]
              : []),
            ...this.columns(resource, periodColumns),
          ],
      rowMethods: false,
      elements: [],
    });
  }

  /** The people in a group, under the group's row. Removing one asks first in the server's words (the method's warning): who leaves which group. */
  private peopleOfGroup(): ChildResourceConfig | undefined {
    const { lists, methods } = this.side;
    if (!lists.groupUsers) {
      return undefined;
    }
    const resource = lists.groupUsers as Resource;
    return listViewConfig({
      title: 'People in the group',
      primaryResource: resource,
      parentRelation: { parentKey: 'id' as FieldName, childKey: 'groupId' as FieldName },
      showViewButton: false,
      collapsible: false,
      emptyMessage: 'Nobody is in the group.',
      listColumns: this.columns(resource, [
        ['username', 'Username'],
        ['name', 'Name'],
        ['createdAt', 'Added'],
        ...periodColumns,
      ]),
      rowMethods: this.present([
        [
          methods.removeGroupMember,
          {
            label: 'Remove from the group',
            icon: 'person_remove',
          },
        ],
      ]),
      // The method runs against the group the list sits under.
      listMethods: this.present([
        [
          methods.addGroupMember,
          {
            label: 'Add a person',
            icon: 'person_add',
            labels: { userId: 'Person', ...periodWords },
            throughDay: periodEnds,
          },
        ],
      ]),
      elements: [],
    });
  }

  /** The roles a group holds, under the group's row. */
  private rolesOfGroup(): ChildResourceConfig | undefined {
    const { lists, methods } = this.side;
    if (!lists.groupRoles) {
      return undefined;
    }
    const resource = lists.groupRoles as Resource;
    // How many people lose the role, where the server counts them (`losing`): the people
    // in the group who hold the role in no other way. Read with each row and not drawn.
    const counted = this.columns(resource, [['losing', 'People who lose it']]).map((column) => ({
      ...column,
      hidden: true,
    }));
    // The method runs against the group the list sits under, and picks the role as the
    // same method does from the group's row: among the roles that group may hold in the
    // place the dialog holds.
    const give = this.present([
      [
        methods.giveGroupRole,
        {
          label: 'Give a role',
          icon: 'badge',
          labels: { ...this.where(), ...periodWords },
          throughDay: periodEnds,
          fill: (row) => this.keptPlace(row),
          ...this.rolesWhere('role', methods.giveGroupRole),
        },
      ],
    ]);
    if (this.tenant) {
      return listViewConfig({
        title: 'Roles the group holds',
        primaryResource: resource,
        parentRelation: { parentKey: 'id' as FieldName, childKey: 'groupId' as FieldName },
        showViewButton: false,
        collapsible: false,
        emptyMessage: 'The group holds no role.',
        listColumns: [
          ...this.columns(resource, [['role', 'Role'], ['createdAt', 'Given'], ...periodColumns]),
          ...counted,
        ],
        rowMethods: this.present([
          [
            methods.takeGroupRole,
            {
              label: 'Take the role away',
              icon: 'remove_moderator',
              confirm: (row) => `Take ${roleInWords(String(row['role']))} away from the group? ${whoLoses(row)}`,
            },
          ],
        ]),
        listMethods: give,
        elements: [],
      });
    }
    // The whole application's group holds a role in the whole application, in one tenant
    // or in every tenant: the method that takes one away takes the group's id and where
    // the role is held, which the page fills from the row.
    return listViewConfig({
      title: 'Roles the group holds',
      primaryResource: resource,
      parentRelation: { parentKey: 'id' as FieldName, childKey: 'groupId' as FieldName },
      showViewButton: false,
      collapsible: false,
      emptyMessage: 'The group holds no role.',
      listColumns: [
        ...this.columns(resource, [['role', 'Role']]),
        ...(this.has(resource, 'kind') && this.identity.tenant
          ? [
              this.tenantNamed('domainId' as FieldName, 'Held in', (row) => this.heldIn(row)),
              { id: 'kind' as FieldName, hidden: true },
            ]
          : []),
        ...this.columns(resource, [['createdAt', 'Given'], ...periodColumns]),
        ...counted,
      ],
      rowMethods: this.present([
        [
          methods.takeGroupRole,
          {
            label: 'Take the role away',
            icon: 'remove_moderator',
            fill: (row) => ({ groupId: row['groupId'], role: row['role'], ...this.heldPlace(row) }),
            confirm: (row) =>
              `Take ${roleInWords(String(row['role']))}${this.heldWhere(row)} away from the group? ${whoLoses(row)}`,
          },
        ],
      ]),
      listMethods: give,
      elements: [],
    });
  }

  /**
   * How a person signs in, under the person's row: the password, where they hold one, and
   * each identity linked to them that can sign them in, as the server judges it. An
   * identity left from a sign-in the Auth no longer has is in the list of identities
   * below and not here. The removal of the password is offered above this list and runs
   * against the person the list sits under. It is offered where the list shows a
   * password and an identity that counts, which is where the server lets it through, so
   * a person with no password, or with no other way in, is offered none. The list is
   * read again once the removal ran, and the offer goes with the password. The question
   * names what is left by the words of the rows, the ones the login page's buttons
   * carry. Where the server serves no such list, the removal is not offered.
   */
  private signInWaysOf(): ChildResourceConfig | undefined {
    const { lists, methods } = this.side;
    if (!lists.signInWays) {
      return undefined;
    }
    const resource = lists.signInWays as Resource;
    return listViewConfig({
      title: 'Ways to sign in',
      primaryResource: resource,
      parentRelation: { parentKey: 'id' as FieldName, childKey: 'userId' as FieldName },
      showViewButton: false,
      collapsible: false,
      // A role file may keep a shared person's password and identities from a tenant's
      // reader, so an empty list there says what is shown, not what is.
      emptyMessage: this.tenant
        ? 'Nothing of how this person signs in is shown here.'
        : 'This person has no way to sign in.',
      listColumns: this.columns(resource, [
        ['through', 'Signs in with'],
        ['connection', 'Connection'],
      ]),
      // No method runs against a way: the password's removal runs against the person.
      rowMethods: false,
      listMethods: this.present([
        [
          methods.removePassword,
          {
            label: 'Remove password',
            icon: 'key_off',
            when: (_person, ways) => holdsPassword(ways ?? []) && otherWays(ways ?? []).length > 0,
            confirm: (person, ways) =>
              `Remove the password of ${String(person['username'] ?? 'this person')}? ${leftToSignInThrough(ways ?? [])}`,
          },
        ],
      ]),
      elements: [],
    });
  }

  /**
   * The identities linked to a person, under the person's row, each with the method
   * that unlinks it. Which of them can sign the person in is the list above
   * (`signInWaysOf`).
   */
  private identitiesOf(): ChildResourceConfig | undefined {
    const { lists, methods } = this.side;
    if (!lists.identities) {
      return undefined;
    }
    const resource = lists.identities as Resource;
    return listViewConfig({
      title: 'Sign-in identities',
      primaryResource: resource,
      parentRelation: { parentKey: 'id' as FieldName, childKey: 'userId' as FieldName },
      showViewButton: false,
      collapsible: false,
      emptyMessage: this.tenant ? 'No directory sign-in is shown here.' : 'No directory sign-in is linked.',
      listColumns: this.columns(resource, [
        ['method', 'Sign-in method'],
        ['connection', 'Connection'],
        ['emailAtLink', 'Email when linked'],
        ['createdAt', 'Linked'],
        ['lastUsedAt', 'Last used'],
      ]),
      rowMethods: this.present([
        [
          methods.unlinkIdentity,
          {
            label: 'Unlink',
            icon: 'link_off',
            confirm: 'Unlink this sign-in identity? The person can no longer sign in with it.',
          },
        ],
      ]),
      elements: [],
    });
  }

  /**
   * A person's live sessions, under the person's row, on both sides. The list is the
   * sessions the server says are live, each with how it signed in and its browser where
   * the list says them, the session the reader is using marked, and End the session on
   * each row. On the whole application's side a link under it opens the Sessions page
   * filtered by the person's username, where every session of theirs is; a tenant has no
   * Sessions page, so a tenant's list has no link, and its empty list says what is shown,
   * not what is. Where the server's list does not say which are live (a description from
   * before it did), the list is every session, as it was.
   */
  private sessionsOf(): ChildResourceConfig | undefined {
    const { lists } = this.side;
    if (!lists.sessions) {
      return undefined;
    }
    const resource = lists.sessions as Resource;
    if (!this.has(resource, 'live')) {
      return listViewConfig({
        title: 'Sessions',
        primaryResource: resource,
        parentRelation: { parentKey: 'id' as FieldName, childKey: 'userId' as FieldName },
        showViewButton: false,
        collapsible: false,
        emptyMessage: 'This person has no session.',
        listColumns: this.columns(resource, [...sessionColumns, ['expired', 'Expired']]),
        rowMethods: this.onSession(),
        elements: [],
      });
    }
    const sessionsPage = this.route('sessions', 'sessions');
    const allSessions = (person: RecordData | undefined): ListLink | undefined => {
      const username = person?.['username'];
      if (typeof username !== 'string' || username === '') {
        return undefined;
      }
      return {
        label: `All of ${username}'s sessions`,
        route: sessionsPage,
        ...filterLink([{ field: 'username', operator: 'eq', value: username }], this.resourceMeta(resource)),
      };
    };
    return listViewConfig({
      title: 'Live sessions',
      primaryResource: resource,
      parentRelation: { parentKey: 'id' as FieldName, childKey: 'userId' as FieldName },
      // The list's own filter, sent beside the one by the person's id.
      filter: () => 'live:eq:true',
      showViewButton: false,
      collapsible: false,
      // A role file may keep a person's sessions from a tenant's reader, so an empty list
      // there says what is shown, not what is.
      emptyMessage: this.tenant ? 'No live session is shown here.' : 'This person has no live session.',
      listColumns: [
        ...this.sessionDetails(resource),
        ...this.columns(resource, sessionColumns),
        // Read with each row and not drawn: the Browser cell marks the reader's own by it.
        ...(this.has(resource, 'browser') && this.has(resource, 'id') ? [{ id: 'id' as FieldName, hidden: true }] : []),
      ],
      // A tenant has no Sessions page to link to.
      more: this.tenant ? undefined : allSessions,
      rowMethods: this.onSession(),
      elements: [],
    });
  }

  /**
   * A person's API keys, under the person's row, on both sides: the tokens the server says
   * are live, each named and said as the person's own API keys page says it, with when it
   * was issued and when it expires. Each row offers Revoke, and Revoke all stands above the
   * list while it shows a key; each is drawn where the server's answer for the row offers
   * it. Where the side names no list of the tokens (the application issues the Auth's
   * people none), there is no such list.
   */
  private tokensOf(): ChildResourceConfig | undefined {
    const { lists, methods } = this.side;
    if (!lists.tokens) {
      return undefined;
    }
    const resource = lists.tokens as Resource;
    return listViewConfig({
      title: 'API keys',
      primaryResource: resource,
      parentRelation: { parentKey: 'id' as FieldName, childKey: 'userId' as FieldName },
      // The list's own filter, sent beside the one by the person's id.
      filter: () => 'live:eq:true',
      showViewButton: false,
      collapsible: false,
      // A role file may keep a person's keys from a tenant's reader, so an empty list there
      // says what is shown, not what is.
      emptyMessage: this.tenant ? 'No API key is shown here.' : 'This person has no API keys.',
      listColumns: [
        {
          id: 'name' as FieldName,
          header: 'Name',
          sortable: false,
          filterable: false,
          valueGetter: (row: RecordData) => tokenNamed(row),
        },
        {
          id: 'kind' as FieldName,
          header: 'Kind',
          sortable: false,
          filterable: false,
          valueGetter: (row: RecordData) => tokenKindWords(row),
        },
        ...this.columns(resource, [
          ['createdAt', 'Created'],
          ['expiresAt', 'Expires'],
        ]),
        // Read with each row and not drawn: a program's token is named by its client.
        { id: 'clientId' as FieldName, hidden: true },
      ],
      rowMethods: this.present([
        [methods.revokeToken, { label: 'Revoke', icon: 'delete', confirm: (row) => revokeTokenQuestion(row) }],
      ]),
      listMethods: this.present([
        [
          methods.revokeUserTokens,
          {
            label: 'Revoke all',
            icon: 'delete_sweep',
            when: (_person, keys) => (keys ?? []).length > 0,
            confirm: (person) =>
              `Revoke all of ${String(person['username'] ?? 'this person')}'s API keys? Every device or program using one stops working at once.`,
          },
        ],
      ]),
      elements: [],
    });
  }

  /**
   * How Give a role is presented, in the person's menu and above the list of the
   * person's roles. A tenant's method names the person's row; the whole application's
   * takes the id of the person's account, which the person's row fills: the row offered
   * on in the menu, and the row the list sits under above it.
   */
  private giveRole(): Omit<MethodPresentation, 'method'> {
    const { methods } = this.side;
    return this.tenant
      ? {
          label: 'Give a role',
          icon: 'badge',
          labels: periodWords,
          throughDay: periodEnds,
          ...this.rolesWhere('role', methods.assignRole),
        }
      : {
          label: 'Give a role',
          icon: 'badge',
          fill: (row) => ({ userId: row['id'] }),
          labels: { ...this.where(), ...periodWords },
          throughDay: periodEnds,
          ...this.rolesWhere('role', methods.assignRole),
        };
  }

  /** How the methods that run against a person are presented, in four groups a menu draws apart: the roles, who the person is, how they sign in, and the account itself. */
  private onPerson(): MethodPresentation[] {
    const { methods } = this.side;
    const named = (row: RecordData): string => String(row['username'] ?? 'this person');
    return this.present([
      // The group is the menu entry's alone: giveRole() draws the button above the person's
      // roles too, which is in no menu.
      [methods.assignRole, { ...this.giveRole(), group: 'roles' }],
      // A person has two names: the one people read, and the username they sign in under.
      [methods.setName, { label: 'Change the name', icon: 'person', group: 'person' }],
      [methods.rename, { label: 'Change the username', icon: 'edit', group: 'person' }],
      // An address changes when the person confirms it from the new mailbox, and a reset
      // link changes nothing until it is used: each answers whether its message went.
      [
        methods.setEmail,
        {
          label: 'Change the email address',
          icon: 'mail',
          group: 'person',
          answered: mailed(
            'A link to confirm the new address is on its way to it. The account keeps its address until the link is used.',
          ),
        },
      ],
      [
        methods.sendPasswordResetLink,
        {
          label: 'Send a password reset link',
          icon: 'lock_reset',
          group: 'sign-in',
          confirm:
            'A link to choose a new password is mailed to the email address on the account. Nothing changes until the link is used.',
          answered: mailed('The reset link is on its way.'),
        },
      ],
      [
        methods.requirePasswordChange,
        {
          label: 'Require a new password',
          icon: 'lock_reset',
          group: 'sign-in',
          confirm: (row) =>
            `Make ${named(row)} choose a new password? They are asked at once, in any session they have open, and can do nothing else until they have.`,
        },
      ],
      // Offered above the ways the person signs in, on the person's page.
      [methods.removePassword, { hidden: true, group: 'sign-in' }],
      // Offered above the person's API keys, on the person's page.
      [methods.revokeUserTokens, { hidden: true, group: 'sign-in' }],
      [
        methods.endUserSessions,
        {
          label: 'Sign out everywhere',
          icon: 'logout',
          group: 'sign-in',
          confirm: (row) => `Sign ${named(row)} out of every browser and device?`,
        },
      ],
      [
        methods.revokeTrustedDevices,
        {
          label: 'Forget trusted devices',
          icon: 'phonelink_erase',
          group: 'sign-in',
          confirm: (row) => `Forget the devices ${named(row)} trusted? They are asked for a second factor again.`,
        },
      ],
      [
        methods.disable,
        {
          label: 'Disable',
          icon: 'block',
          group: 'account',
          when: (row) => row['disabled'] === false,
          // A row whose State says another tenant also holds the person (statesOf's own
          // test) is told the account is the whole application's.
          confirm: (row) =>
            this.tenant && row['heldElsewhere'] === true && row['heldInEveryTenant'] !== true
              ? `Disable ${named(row)}? They cannot sign in to any ${this.tenantWord} until the account is enabled again.`
              : `Disable ${named(row)}? They cannot sign in until the account is enabled again.`,
        },
      ],
      [
        methods.enable,
        {
          label: 'Enable',
          icon: 'check_circle',
          group: 'account',
          when: (row) => row['disabled'] === true,
          confirm: (row) => `Enable ${named(row)}? They can sign in again.`,
        },
      ],
      // A tenant's administrator takes a person out of the tenant: the method warns in the
      // server's words, so it carries no confirm of its own. A row that says the person
      // holds nothing in the tenant itself does not offer it; a row without the field does.
      [
        methods.removeFromTenant,
        {
          label: `Remove from the ${this.tenantWord}`,
          icon: 'person_remove',
          group: 'account',
          when: (row) => row['heldHere'] !== false,
        },
      ],
      // Delete is the account's own delete, drawn wherever the row's answer lists it; the
      // removal from the tenant beside it takes what the person holds there and leaves the
      // account standing. Where the method warns before it runs (on a tenant's side whose
      // server says what the delete does, and whether the person can come back through the
      // directory), the page asks only whom, and the server's words follow in the dialog.
      // Where it does not, the page says all of it. It runs through the delete dialog:
      // where the application's records go with the account, the server's question counts
      // them before anything is deleted.
      [
        methods.delete,
        {
          label: 'Delete',
          icon: 'delete',
          group: 'account',
          deletes: true,
          confirm: (row, _listed, meta) => {
            if (meta?.warning !== undefined) {
              return `Delete ${named(row)}?`;
            }
            return this.identity.tenant
              ? `Delete ${named(row)}? The account is removed from every ${this.tenantWord}, with its sign-ins and its sessions. To keep the account and stop them signing in, choose Disable instead.`
              : `Delete ${named(row)}? The account, its sign-ins and its sessions are removed. To keep the account and stop them signing in, choose Disable instead.`;
          },
        },
      ],
    ]);
  }

  /**
   * How the method that ends one session is presented. It asks no question of its own:
   * the method declares a warning, so the dialog asks the server, whose words say when
   * the session is the reader's own.
   */
  private onSession(): MethodPresentation[] {
    return this.present([[this.side.methods.endSession, { label: 'End the session', icon: 'logout' }]]);
  }

  /**
   * The words for where a role is held, on the whole application's methods that take a
   * tenant: the tenant record's name for the tenant, and for the switch that says every
   * tenant. None in an application without tenants, whose methods have no field that
   * says where.
   */
  private where(): Record<string, string> {
    if (!this.identity.tenant) {
      return {};
    }
    return { domain: nameInWords(this.identity.tenant), everyDomain: `In every ${this.tenantWord}` };
  }

  /**
   * How a dialog that gives a role offers the roles: the role field's picker lists the
   * roles the caller could give with the dialog's own method. The generated list of the
   * roles to give answers for one method at a time, the one its filter names
   * (`method:eq:InviteCrewUser`), so each dialog offers what its own request is allowed
   * and nothing that only another method's is. The whole application's dialog also asks
   * where the role is to be held first (the tenant, "In every tenant", or neither for
   * the whole application), and its picker lists the roles that exist there: the filter
   * names the place beside the method (heldWhere). Every such dialog asks the same,
   * the invitation's too, so a role is given in every tenant only where the person said
   * so. A tenant's own dialogs pick from that tenant's roles, and an application
   * without tenants holds every role for the whole application: neither names a place.
   * A list that carries no `method` field lists the same roles for every method (a
   * tenant's roles, where nothing answers what the caller could give), and is asked for
   * none.
   *
   * The dialog that gives a group a role names the group too, by the id the dialog was
   * opened with, where the list takes one (`group`): the server then lists the roles
   * that group may hold, by the rule its method keeps, so the page holds no copy of it.
   */
  private rolesWhere(field: 'roles' | 'role', method: string | undefined): Pick<MethodPresentation, 'narrows'> {
    const list = this.side.lists.rolesToGive as Resource | undefined;
    const asked = method !== undefined && list !== undefined && this.has(list, 'method') ? `method:eq:${method}` : '';
    const placed = !this.tenant && this.identity.tenant !== undefined;
    const grouped =
      asked !== '' && method === this.side.methods.giveGroupRole && list !== undefined && this.has(list, 'group');
    if (!asked && !placed) {
      return {};
    }
    return {
      narrows: {
        [field]: (values) =>
          [asked, grouped ? ofGroup(values) : '', placed ? heldWhere(values) : '']
            .filter((part) => part !== '')
            .join(','),
      },
    };
  }

  /**
   * Where a group is given a role without the dialog asking: a group kept in one tenant
   * holds roles in that tenant alone, so the whole application's dialog is opened with
   * the tenant the group's row names and puts no question a person could only answer one
   * way. A group kept for the whole application holds a role anywhere a person can, and
   * its dialog asks where. The roles offered are the server's either way (rolesWhere).
   * Nothing in a tenant's own pages, whose method names no place, nor in an application
   * without tenants, whose methods have no field that says where.
   */
  private keptPlace(row: RecordData): Record<string, unknown> {
    if (this.tenant || !this.identity.tenant || row['kind'] !== heldInOneTenant) {
      return {};
    }
    return { domain: row['domainId'], everyDomain: false };
  }

  /**
   * The presentations of the methods the description names; one it does not name presents
   * nothing. Each carries what every offer of its method shares, wherever a page makes it
   * (shared).
   */
  private present(
    entries: [method: string | undefined, presentation: Omit<MethodPresentation, 'method'>][],
  ): MethodPresentation[] {
    return entries
      .filter((entry): entry is [string, Omit<MethodPresentation, 'method'>] => entry[0] !== undefined)
      .map(([method, presentation]) => ({ method: method as Method, ...this.shared(method, presentation) }));
  }

  /**
   * A method's presentation with what every offer of the method shares. The notice says
   * what happened once the method has run, in a sentence a person would say: a method
   * that sends an invitation reads its answer (invited), and every other the words for
   * what it is (doneWords); an offer that carries words of its own keeps them.
   */
  private shared(method: string, presentation: Omit<MethodPresentation, 'method'>): Omit<MethodPresentation, 'method'> {
    const kind = this.kinds.get(method);
    if (!kind) {
      return presentation;
    }
    const said: Omit<MethodPresentation, 'method'> = {};
    if (presentation.successMessage === undefined && presentation.answered === undefined) {
      const words = this.done[kind];
      if (invitations.includes(kind)) {
        said.answered = invited;
      } else if (words !== undefined) {
        said.successMessage = words;
      }
    }
    return { ...said, ...presentation };
  }

  /**
   * Where a role of the whole application's list is held, or a group of it is kept, in
   * words, for a row that names no tenant, and for one whose tenant has no name to
   * show (the tenant record marks none): a role held in one tenant then falls back to the
   * tenant's key, which is all there is. A tenant that has a name the reader may not
   * read is said by tenantNamed, in words and never by its key.
   */
  private heldIn(row: RecordData): string {
    switch (row['kind']) {
      case heldInOneTenant:
        return `${nameInWords(this.identity.tenant ?? 'Tenant')} ${String(row['domainId'])}`;
      case heldInEveryTenant:
        return `Every ${this.tenantWord}`;
      default:
        return 'The whole application';
    }
  }

  /**
   * Who manages an account of the whole application's list, in words, for a row that names
   * no tenant: the application's own administrators. For a row whose tenant has no name to
   * show (the tenant record marks none) it is the tenant's key, as heldIn says it, which is
   * all there is. A tenant that has a name the reader may not read is said by tenantNamed.
   */
  private managedBy(row: RecordData): string {
    const tenant = row['managingTenant'];
    if (tenant === undefined || tenant === null || tenant === '') {
      return 'Application administrators';
    }
    return `${nameInWords(this.identity.tenant ?? 'Tenant')} ${String(tenant)}`;
  }

  /**
   * Where a mailed link that names no tenant gives its roles, in words: every tenant, or
   * the whole application, or both for the first administrator's own invitation, which
   * nobody sent and which gives the Super Administrator role (told where the list reads
   * who sent a link: sender). A link that gives no role says nothing, since nothing is held
   * anywhere: a verification, and an invitation that makes a tenant, which the list of
   * invited tenants shows. Nothing either where the list does not say the place (placed
   * is false): without the mark of an invitation into every tenant the two could not be
   * told apart.
   */
  private invitedInto(row: RecordData, placed: boolean, sender: boolean): string {
    if (!placed) {
      return '';
    }
    if (row['everyTenant'] === true) {
      return `Every ${this.tenantWord}`;
    }
    const roles: unknown = row['roleNames'];
    if (!Array.isArray(roles) || roles.length === 0) {
      return '';
    }
    // The first administrator's own invitation: its acceptance gives roles in the whole
    // application and in every tenant, so the row says both.
    const first =
      sender && row['kind'] === 'invitation' && !row['invitedByUserId'] && roles.includes(superAdministrator);
    return first ? `The whole application and every ${this.tenantWord}` : 'The whole application';
  }

  /**
   * Where a role of the one list of a person's roles comes from: "Their own" for a role
   * of the person's own, and the name of the group it comes through otherwise. A tenant's
   * row says when that group is the whole application's, which the tenant does not keep.
   */
  private comesFrom(row: RecordData): string {
    if (!row['groupId']) {
      return 'Their own';
    }
    const group = String(row['groupName'] || 'A group');
    return row['globalGroup'] === true ? `${group}, a group of the whole application` : group;
  }

  /**
   * The field of the one list of a person's roles a row opens its group's page by, where
   * rows can open one: the field names the groups this side lists (the metadata's
   * `enumeratedResource`), which the pages mount a row page for. A tenant's list names
   * the group's page by a field of its own (`groupPage`), empty for a group the tenant
   * does not keep; the whole application's by the group's id. Nothing where the Auth
   * keeps no groups or the list names no such field: the rows then open nowhere.
   */
  private linksToGroup(resource: Resource): FieldName | undefined {
    const groups = this.side.lists.groups;
    if (!groups) {
      return undefined;
    }
    const fields = this.resourceMeta(resource)?.fields ?? [];
    for (const name of ['groupPage', 'groupId']) {
      if (fields.some((candidate) => candidate.fieldName === name && candidate.enumeratedResource === groups)) {
        return name as FieldName;
      }
    }
    return undefined;
  }

  /**
   * Whether the list's person's id (`userId`) names the list of this side's accounts (the
   * metadata's `enumeratedResource`), so a row can open the person's account by it.
   */
  private namesAccount(resource: Resource): boolean {
    const users = this.side.lists.users;
    return (this.resourceMeta(resource)?.fields ?? []).some(
      (candidate) => candidate.fieldName === 'userId' && users !== undefined && candidate.enumeratedResource === users,
    );
  }

  /**
   * The columns of a list of sessions that say how each session signed in and the
   * browser it was signed in from, each where the list has its field. The Browser cell of
   * the session the reader is using says so (sessionBrowser).
   */
  private sessionDetails(resource: Resource): ColumnConfig[] {
    return [
      ...this.columns(resource, [['signedInWith', 'Signed in with']]),
      ...(this.has(resource, 'browser')
        ? [
            {
              id: 'browser' as FieldName,
              header: 'Browser',
              filterable: false,
              sortable: false,
              valueGetter: (row: RecordData, reader: SessionInfo) => sessionBrowser(row, reader),
            },
          ]
        : []),
    ];
  }

  /**
   * What the whole application's method that takes a role from a person takes, from a
   * row that names the role and where it is held.
   */
  private heldRole(row: RecordData): Record<string, unknown> {
    return { userId: row['userId'], role: row['role'], ...this.heldPlace(row) };
  }

  /**
   * Where the role of a row is held, as the whole application's methods that take a role
   * away name it in their requests. A role held for the whole application or in every
   * tenant names no tenant: the page fills that with nothing (null), so the dialog asks
   * for none and puts its question. Left undefined, the dialog would ask the person for
   * it. In an application without tenants the methods have no field that says where,
   * and the server refuses a field a method does not have: the request names no place.
   */
  private heldPlace(row: RecordData): Record<string, unknown> {
    if (!this.identity.tenant) {
      return {};
    }
    return {
      domain: row['kind'] === heldInOneTenant ? row['domainId'] : null,
      everyDomain: row['kind'] === heldInEveryTenant,
    };
  }

  /**
   * Where the role of a row is held, as the question before it is taken away says it.
   * The row the person clicked names the tenant; the question says no key.
   */
  private heldWhere(row: RecordData): string {
    switch (row['kind']) {
      case heldInOneTenant:
        return ` in this ${this.tenantWord}`;
      case heldInEveryTenant:
        return ` in every ${this.tenantWord}`;
      default:
        return '';
    }
  }

  /**
   * A column over a field that holds a tenant's key, showing the tenant's name: a plain
   * column on the key that says how it words a row with no name. Where the list carries
   * the name beside the key (the generator points the key to the tenant record where
   * every outlet that serves the Auth's management serves the record, and the server then
   * reads the name with each row), the list shows the name, sorts by it and filters by
   * it, where the person may list it. Where the list carries none, or the person may not
   * list it, a row says the name the person's own list of tenants holds, for a tenant they
   * hold a role in (`tenantKey`), and otherwise says in words that the reader cannot see
   * the tenant (tenantUnseen), never the key, an id nobody reads; the column then neither
   * sorts nor filters. Under a heading that is not the tenant's word the name follows the
   * word ("Sector Anvil" under "Held in"), and under the word itself it stands alone.
   * `otherwise` says what a row shows that names no tenant; it is all a row shows where
   * the record marks no name, since the key is then all there is.
   */
  private tenantNamed(id: FieldName, header: string, otherwise: (row: RecordData) => string): ColumnConfig {
    const record = this.identity.tenantResource as Resource | undefined;
    const meta = record ? this.resourceMeta(record) : undefined;
    const key = meta?.fields.find((candidate) => candidate.primaryKey)?.fieldName;
    if (!this.identity.tenant || (record && (!meta?.nameField || !key))) {
      // An application without tenants has no key to name, and where the tenant record
      // marks no name the key is all there is to say.
      return { id, header, valueGetter: otherwise, filterable: false };
    }
    const word = nameInWords(this.identity.tenant ?? 'Tenant');
    const worded = header.trim().toLowerCase() !== word.toLowerCase();
    return {
      id,
      header,
      tenantKey: true,
      ...(worded ? { said: (name: string) => `${word} ${name}` } : {}),
      fallback: (row: RecordData) => (String(row[id] ?? '') === '' ? otherwise(row) : this.tenantUnseen()),
    };
  }

  /**
   * What a cell says of a tenant that has a name the reader may not read, because they
   * hold no List on the tenant record and no role in the tenant: "A sector you cannot
   * see".
   */
  private tenantUnseen(): string {
    const one = withArticle(this.tenantWord);
    return `${one.charAt(0).toUpperCase()}${one.slice(1)} you cannot see`;
  }

  /** Whether the resource has the field, by its metadata. */
  private has(resource: Resource, name: string): boolean {
    return (this.resourceMeta(resource)?.fields ?? []).some((candidate) => candidate.fieldName === name);
  }

  /** The named fields the resource has, in the order given: a field this Auth's schema does not carry is left out. */
  private known(resource: Resource, named: Named[]): Named[] {
    return named.filter(([name]) => this.has(resource, name));
  }

  /**
   * A column for each named field the resource has. The end of a period is shown as its
   * last day (lastDay), the day a person picked for it.
   */
  private columns(resource: Resource, named: Named[]): ColumnConfig[] {
    return this.known(resource, named).map(([name, header]) =>
      periodEnds.includes(name)
        ? { id: name as FieldName, header, valueGetter: (row: RecordData) => lastDay(row[name]) }
        : { id: name as FieldName, header },
    );
  }

  /**
   * A column of the whole application's mailed links that says when a link's message
   * could not be mailed. Such a link ended where the mail failed, so its Sent cell says
   * "Not mailed", its Expires cell "Ended" and its Used cell nothing: the dates the row
   * keeps would say it was sent, still waits and was used. Every other row shows its
   * dates, and every other column is left as it is.
   */
  private unmailedCell(column: ColumnConfig): ColumnConfig {
    const id: string = column.id;
    if (!(id in unmailedWords)) {
      return column;
    }
    const said = unmailedWords[id];
    return {
      id: column.id,
      header: column.header,
      valueGetter: (row: RecordData) => (row['mailFailedAt'] ? said : String(row[id] ?? '')),
    };
  }

  /**
   * The fields a person's state is said from on this side, each with the line a row
   * says where the field is true, in the order the lines are said: Disabled; Must change
   * password, where the side has a password method; and on a tenant's side that another
   * tenant also holds the person, that they hold a role in every tenant at once (In every
   * tenant, in the application's word, short enough for the State column), that they
   * hold a role in the whole application, or that they sign in through another tenant's
   * directory, which manages their account. What a tenant's administrator may do to a
   * person is the server's answer for the row, by who manages the account; the lines say
   * why a row offers less.
   */
  private stateLines(): Named[] {
    const password = this.side.methods.requirePasswordChange !== undefined;
    return [
      ['disabled', 'Disabled'],
      ...(password ? ([['passwordChangeRequired', 'Must change password']] as Named[]) : []),
      ...(this.tenant
        ? ([
            ['heldElsewhere', `Also in another ${this.tenantWord}`],
            ['heldInEveryTenant', `In every ${this.tenantWord}`],
            ['heldGlobally', 'Also holds a role in the whole application'],
            ['managedByAnotherDirectory', `Signs in through another ${this.tenantWord}'s directory`],
          ] as Named[])
        : []),
    ];
  }

  /**
   * What a person's row says of their state, a line each (stateLines): a line for each
   * field the row holds as true, so a field the reader's role leaves out of the row says
   * nothing. A row that says the person holds a role in every tenant does not also say
   * they are in another: the first says the second. A sign-in that failed tries lock says
   * until when (lockLine), after the account's own lines and before what a tenant's list
   * says of the other places that hold the person, since the lock is the account's state
   * as Disabled is. Empty when all is well, and for no row.
   */
  private statesOf(row: RecordData | undefined): string[] {
    if (!row) {
      return [];
    }
    const said = this.stateLines()
      .filter(([name]) => row[name] === true)
      .filter(([name]) => !(name === 'heldElsewhere' && row['heldInEveryTenant'] === true));
    const lines = said.map(([, line]) => line);
    const lock = lockLine(row['lockedUntil'], Date.now());
    if (lock) {
      // The account's own lines lead stateLines, so the lock goes after the last of them.
      const own = said.filter(([name]) => name === 'disabled' || name === 'passwordChangeRequired').length;
      lines.splice(own, 0, lock);
    }
    return lines;
  }

  /**
   * The field the State reads a lock from, read with a person and not drawn: until when
   * failed tries lock their sign-in. Only where the list has it.
   */
  private lockOf(resource: Resource): string[] {
    return this.has(resource, 'lockedUntil') ? ['lockedUntil'] : [];
  }

  /**
   * What the Roles cell of the people list says of a person: the roles they hold, a line
   * each, and for a person who holds none here and a role on some of the tenant's records,
   * the one line that says which (recordsOnly).
   */
  private rolesHeld(row: RecordData): string[] {
    const roles = Array.isArray(row['roles']) ? (row['roles'] as unknown[]).map((role) => String(role)) : [];
    if (roles.length > 0) {
      return roles;
    }
    const only = recordsOnly(row, this.side.sharing);
    return only === undefined ? [] : [only];
  }

  /**
   * The field a tenant's side reads with a person and does not draw besides the State's:
   * whether the person holds something in the tenant itself (heldHere), by which the
   * removal from the tenant is offered. Only where the list has it.
   */
  private tenantFacts(resource: Resource): string[] {
    return this.tenant && this.has(resource, 'heldHere') ? ['heldHere'] : [];
  }

  /** The route of a page: the one the options give, or the Auth's name and what the page lists. */
  private route(page: IdentityPage, lists: string): string {
    return this.options.routes?.[page] ?? `${this.base}-${lists}`;
  }

  /**
   * The heading of a page of the whole application's side: what the page lists, with the
   * Auth's label before it ("Crew sessions") only where the description carries the
   * management of more than one Auth, since with one there is no other Auth's page to
   * tell it from ("Sessions").
   */
  private heading(words: string): string {
    if (this.descriptor.identity?.length === 1) {
      return words;
    }
    return `${this.identity.label} ${words.charAt(0).toLowerCase()}${words.slice(1)}`;
  }

  /** The API's tenant segment with the tenant parameter as the router names it (`sectors/:sectorID`). */
  private tenantSegment(): string {
    const route = this.descriptor.domainRoute;
    if (!route) {
      throw new Error(
        `identityPages: a tenant's pages of ${this.identity.auth} live under the API's tenant segment, and the API description declares none (domainRoute)`,
      );
    }
    return `${route.segment}/:${route.param}`;
  }
}

/**
 * The filter the list of the roles to give is asked with for where a role is to be held,
 * from the dialog's values: one tenant's roles where a tenant is chosen; where none is,
 * the roles held in every tenant or for the whole application, as "In every tenant"
 * says. The request then says the same place, and the server holds it to that place: a
 * request that names neither a tenant nor every tenant gives roles of the whole
 * application alone, so a role of a tenant's kind is given in every tenant only by a
 * person who ticked that.
 */
function heldWhere(values: RecordData): string {
  const domain = values['domain'];
  if (typeof domain === 'string' && domain !== '') {
    return `domain:eq:${quoteFilterValue(domain)}`;
  }
  return `everyDomain:eq:${values['everyDomain'] === true}`;
}

/**
 * The filter that names the group a dialog gives a role to, from the id the dialog was
 * opened with (`groupId`, the method's target). Nothing where the dialog holds none:
 * the server then lists no role for the method, which gives a role to a group alone.
 */
function ofGroup(values: RecordData): string {
  const group = values['groupId'];
  return typeof group === 'string' && group !== '' ? `group:eq:${quoteFilterValue(group)}` : '';
}

/**
 * Reads the answer of a method that sends an invitation (`{ id, sent }`). Where the
 * message could not be sent the server has ended the invitation, not mailed, so that no
 * link stands that nobody holds: the notice says so, as a failure, with what to do.
 */
function invited(answer: unknown): { message: string; failed?: boolean } {
  if (((answer ?? {}) as { sent?: unknown }).sent === true) {
    return { message: 'The invitation is on its way.' };
  }
  return {
    message: 'The invitation was not mailed, so it is ended. Invite the person again.',
    failed: true,
  };
}

/** The methods that send an invitation, whose notice reads the answer (invited). */
const invitations: readonly MethodKind[] = ['invite', 'inviteTenant'];

/**
 * What Invite's dialog says it does, above what it asks: nothing is chosen for the person,
 * and nothing is given until they follow the link.
 */
const inviteSays = 'The person is mailed a link. They sign in or sign up with it, and are then given the roles.';

/**
 * What the notice says once a method has run, by what the method is: what happened, as a
 * person would say it, in place of the method's label and "done". A method that is not
 * here says its own: the ones that mail a person read their answer, and the Sign-in
 * page's and a withdrawn tenant invitation's carry their words where they are offered.
 */
const doneWords: Partial<Record<MethodKind, string>> = {
  withdrawInvitation: 'The invitation is withdrawn.',
  assignRole: 'The role was given.',
  removeRole: 'The role was taken away.',
  disable: 'The account is disabled.',
  enable: 'The account is enabled.',
  delete: 'The account was deleted.',
  removeFromTenant: 'The person was removed.',
  rename: 'The username was changed.',
  setName: 'The name was changed.',
  requirePasswordChange: 'The person is asked for a new password.',
  endUserSessions: 'The person is signed out everywhere.',
  revokeTrustedDevices: 'The trusted devices are forgotten.',
  unlinkIdentity: 'The sign-in identity is unlinked.',
  removePassword: 'The password is removed.',
  endSession: 'The session is ended.',
  revokeToken: 'The API key is revoked.',
  revokeUserTokens: 'The API keys are revoked.',
  unlockSignIn: 'The name is unlocked.',
  createGroup: 'The group was added.',
  describeGroup: 'The description was changed.',
  deleteGroup: 'The group was deleted.',
  addGroupMember: 'The person was added to the group.',
  removeGroupMember: 'The person was removed from the group.',
  giveGroupRole: 'The role was given to the group.',
  takeGroupRole: 'The role was taken away from the group.',
};

/**
 * Whether who signs in through a method is decided outside this page: by the directory
 * that gives the roles, or by the account rule the registration carries in the
 * application's code. Such a method is neither opened to sign-up nor made invite only.
 */
function decidedElsewhere(row: RecordData): boolean {
  return row['directoryGivesRoles'] === true || row['ownRule'] === true;
}

/** What a sign-in method's row says of sign-up: who decides, or what an administrator chose. */
function signUpChoice(row: RecordData): string {
  if (row['directoryGivesRoles'] === true) {
    return 'Set by the directory';
  }
  if (row['ownRule'] === true) {
    return 'Set by the application';
  }
  return row['openSignUp'] === true ? 'Open' : 'Invite only';
}

/** Whether people may ask for a link that resets their own password, in the Sign-in page's words: the password method's row says, and no other. */
function ownReset(row: RecordData): string {
  if (row['name'] !== 'password') {
    return '';
  }
  return row['selfServiceReset'] === true ? 'Yes' : 'No';
}

/** The Sign-in page's line that says whether everyone is asked for a second factor, by the name the server gives it. */
const secondFactorLine = 'second-factor';
/** The line that says for how long a remembered browser skips the second factor. */
const rememberedBrowserLine = 'remembered-browser';

/** The words the server opens the second factor's line with while it is not required, which the notice says its own way. */
const notRequiredPrefix = 'Not required: ';

/**
 * The second factor's standing notice: one sentence while its line says it is not
 * required, and nothing while it is. The sentence says the server's line its own way:
 * what the line says after its opening words, up to its first period, and no more than
 * that a second factor is not required where the line says nothing after them.
 */
function secondFactorOff(rows: RecordData[]): string | undefined {
  const off = rows.find((row) => row['name'] === secondFactorLine && row['requireSecondFactor'] === false);
  if (off === undefined) {
    return undefined;
  }
  const says = typeof off['says'] === 'string' ? off['says'] : '';
  const rest = says.startsWith(notRequiredPrefix) ? says.slice(notRequiredPrefix.length).trim() : '';
  if (rest === '') {
    return 'A second factor is not required.';
  }
  const period = rest.indexOf('.');
  return `A second factor is not required: ${period < 0 ? rest : rest.slice(0, period + 1)}`;
}

/** The words the server opens an open method's sentence with, which the notice says its own way. */
const openPrefix = 'Open: ';

/**
 * The Sign-in page's standing notice: one sentence for each method that is open to
 * sign-up, naming the method and saying, in the server's words for it, who is admitted
 * and what each new person gets. Nothing while every method is invite only.
 */
function openToSignUp(rows: RecordData[]): string | undefined {
  const open = rows.filter((row) => row['openSignUp'] === true);
  if (open.length === 0) {
    return undefined;
  }
  return open
    .map((row) => {
      const says = String(row['says'] ?? '');
      const consequence = says.startsWith(openPrefix) ? says.slice(openPrefix.length) : says;
      return `${String(row['label'] ?? row['name'])} is open to sign-up. ${consequence}`.trim();
    })
    .join('\n');
}

/**
 * Who loses a role a group stops holding, as the question before it is taken away says
 * it: how many people, by the server's count of the people in the group who hold the
 * role in no other way. Where the row carries no count (a description from before it),
 * the question says the rule in place of the number.
 */
function whoLoses(row: RecordData): string {
  const losing = row['losing'];
  if (typeof losing !== 'number') {
    return 'Everyone in the group loses it, unless they hold it some other way.';
  }
  switch (losing) {
    case 0:
      return 'Nobody loses it: everyone in the group who holds it holds it some other way too, or nobody holds it through the group yet.';
    case 1:
      return '1 person loses it. Anyone else in the group holds it some other way and keeps it.';
    default:
      return `${losing} people lose it. Anyone else in the group holds it some other way and keeps it.`;
  }
}

/**
 * The period of a role, of a place in a group or of a group's role, as a list shows it
 * and as a method that gives one asks for it: the first day it counts and the last day
 * it does. Each is empty where there is none, and a list that carries no period (an
 * Auth whose schema holds none) shows neither.
 */
const periodColumns: Named[] = [
  ['startsAt', 'From'],
  ['endsAt', 'Until'],
];

/**
 * Reads the answer of a method that mails a person (`{ sent, reason }`): `sent` once the
 * message went, and where it did not, the server's sentence for why, drawn as a failure.
 */
function mailed(sent: string): (answer: unknown) => { message: string; failed?: boolean } | undefined {
  return (answer) => {
    const said = (answer ?? {}) as { sent?: unknown; reason?: unknown };
    if (said.sent === true) {
      return { message: sent };
    }
    const reason =
      typeof said.reason === 'string' && said.reason !== '' ? said.reason : 'The message could not be sent.';
    return { message: reason, failed: true };
  };
}

/**
 * The role the deployment's first administrator is invited to hold, as the server names
 * it. The invitation that gives it and that nobody sent is the first administrator's own.
 */
const superAdministrator = 'SuperAdministrator';

/**
 * The fields a tenant's people list says the records a person holds a role on by, where
 * the Auth's role file holds a role on a record: how many, their kind, and the one
 * record's name. The Roles cell reads them (recordsOnly).
 */
const recordsHeldFields: Named[] = [
  ['recordsHeld', 'Records held'],
  ['recordsHeldKind', 'Kind of records held'],
  ['recordHeldName', 'Record held'],
];

/**
 * What the Sent, Expires and Used cells of a mailed link say when its message could not
 * be mailed: it was never sent, it waits for no deadline and nobody used it.
 */
const unmailedWords: Readonly<Record<string, string>> = {
  createdAt: 'Not mailed',
  expiresAt: 'Ended',
  consumedAt: '',
};

/** The words for each state the server says a mailed link is in, in the order the State column's filter offers them. */
const linkStateWords: readonly { value: string; label: string }[] = [
  { value: 'open', label: 'Open' },
  { value: 'accepted', label: 'Accepted' },
  { value: 'withdrawn', label: 'Withdrawn' },
  { value: 'expired', label: 'Expired' },
  { value: 'notMailed', label: 'Not mailed' },
];

/**
 * The words for each kind of link the server mails, in the order the Kind column's
 * filter offers them.
 */
const linkKindWords: readonly { value: string; label: string }[] = [
  { value: 'invitation', label: 'Invitation' },
  { value: 'verification', label: 'Address confirmation' },
  { value: 'sign-up', label: 'Sign-up' },
  { value: 'first-password', label: 'First password code' },
  { value: 'password-reset', label: 'Password reset' },
  { value: 'address-change', label: 'Address change' },
];

/** The states of an invitation Send again is offered on: open, expired, or not mailed. */
const resendable: readonly string[] = ['open', 'expired', 'notMailed'];

/**
 * A column that says a stored word of a mailed link in the words given for it, offers
 * those words in its filter and does not sort; a word it has none for is written as
 * stored.
 */
function linkWordsColumn(id: string, header: string, words: readonly { value: string; label: string }[]): ColumnConfig {
  return {
    id: id as FieldName,
    header,
    sortable: false,
    filterChoices: words,
    valueGetter: (row: RecordData) => {
      const stored = typeof row[id] === 'string' ? row[id] : '';
      return words.find((said) => said.value === stored)?.label ?? stored;
    },
  };
}

/**
 * The words for a token of a person's API keys, as the person's own API keys page says
 * them: an application token by its name, a program's token by its client.
 */
function tokenNamed(row: RecordData): string {
  const said = row['kind'] === 'application' ? row['name'] : row['clientId'];
  return typeof said === 'string' ? said : '';
}

/** What a token is, by the word stored for its kind, in the words of the person's own API keys page; a word it has none for is written as stored. */
function tokenKindWords(row: RecordData): string {
  switch (row['kind']) {
    case 'application':
      return 'Application token';
    case 'access':
      return 'Access token of a program';
    case 'refresh':
      return 'Refresh token of a program';
    default:
      return typeof row['kind'] === 'string' ? row['kind'] : '';
  }
}

/**
 * The question before a token is revoked: what stops working, and for a program's token
 * that its access and refresh tokens go together.
 */
function revokeTokenQuestion(row: RecordData): string {
  return row['kind'] === 'application'
    ? `Revoke ${tokenNamed(row)}? A device or a program using it stops working at once.`
    : `Revoke ${tokenNamed(row)}? Its access and refresh tokens go together, and the program holding them stops working at once.`;
}

/** The State column of the mailed links and a tenant's invitations (linkStateWords). */
const linkStateColumn: ColumnConfig = linkWordsColumn('state', 'State', linkStateWords);

/** The Kind column of the whole application's mailed links (linkKindWords). */
const linkKindColumn: ColumnConfig = linkWordsColumn('kind', 'Kind', linkKindWords);

/**
 * How a page writes the day of an instant, in the viewer's time zone and with the year,
 * so a day of last year is not read as one of this year: "Nov 15, 2026".
 */
const dayWithYear = 'MMM d, yyyy';

/**
 * Whether a person's email address is confirmed, as their page says it: the day it was
 * ("Nov 15, 2026"); "Not confirmed" beside an address with no such day; and nothing where
 * the page holds neither, as a page holds a field the reader's role does not show, and
 * before the page's form is made.
 */
function emailConfirmed(values: RecordData | undefined): string {
  if (!values) {
    return '';
  }
  const at = values['emailVerifiedAt'];
  if (typeof at === 'string' || at instanceof Date) {
    const instant = new Date(at);
    if (!Number.isNaN(instant.getTime())) {
      return format(instant, dayWithYear);
    }
  }
  const email = values['email'];
  return typeof email === 'string' && email !== '' ? 'Not confirmed' : '';
}

/**
 * When a role held for a set time ends and how long is left, as a list says it in one
 * cell: the day and the time of day, then the time left in words ("11/18/26 3:00 PM,
 * 45 minutes left"). The day and time alone once the instant has passed, and empty for
 * no instant.
 */
function endsIn(end: unknown, now: number): string {
  if (typeof end !== 'string' && !(end instanceof Date)) {
    return '';
  }
  const instant = new Date(end);
  if (Number.isNaN(instant.getTime())) {
    return '';
  }
  const at = format(instant, momentFormat(instant, now));
  const left = timeLeft(instant.getTime() - now);
  return left ? `${at}, ${left} left` : at;
}

/**
 * The State's line for a person whose sign-in failed tries lock: "Locked until" and when
 * the lock passes, in the viewer's time zone, the time alone where it passes on the day
 * of `now` ("Locked until 3:15 PM") and with the day otherwise, as every list writes a
 * moment (momentFormat): a lock that no time ends reads with its whole year. Empty where
 * the lock is no moment or has passed.
 */
function lockLine(until: unknown, now: number): string {
  if (typeof until !== 'string' && !(until instanceof Date)) {
    return '';
  }
  const instant = new Date(until);
  if (Number.isNaN(instant.getTime()) || instant.getTime() <= now) {
    return '';
  }
  return `Locked until ${format(instant, isSameDay(instant, now) ? 'h:mm a' : momentFormat(instant, now))}`;
}

/** The kinds of count whose budget is mail sent (or codes mailed), each with what the row counts. */
const attemptMailKinds: Record<string, string> = {
  mail: 'Mail to',
  code: 'Sign-in codes to',
  reset: 'Password reset links to',
  invitationCode: 'Codes for the invitation to',
};

/** The kinds of count whose budget is wrong codes entered, each with what the row counts. */
const attemptGuessKinds: Record<string, string> = {
  invitationGuess: 'Wrong codes for the invitation to',
  addressGuess: 'Wrong codes for',
  codeGuess: 'Wrong sign-in codes for',
  firstPassword: 'Wrong first-password codes for',
};

/** The words of a failed sign-in's state, in the order the State column's filter offers them. */
const attemptStateWords: readonly { value: string; label: string }[] = [
  { value: 'locked', label: 'Locked' },
  { value: 'counting', label: 'Counting' },
];

/**
 * The acts of the audit log, each by its stored name, in the words the server's
 * `auditlog.Act.Words` gives it, in its order: the Audit log page's filter of what was done
 * offers one choice for each.
 */
const auditActWords: readonly { value: string; label: string }[] = [
  { value: 'invited', label: 'Invited' },
  { value: 'invitationWithdrawn', label: 'Invitation withdrawn' },
  { value: 'invitationSentAgain', label: 'Invitation sent again' },
  { value: 'invitationAccepted', label: 'Invitation accepted' },
  { value: 'passwordResetLinkSent', label: 'Password reset link sent' },
  { value: 'passwordChosen', label: 'Password chosen' },
  { value: 'passwordChanged', label: 'Password changed' },
  { value: 'passwordRemoved', label: 'Password removed' },
  { value: 'passwordChangeRequired', label: 'New password required' },
  { value: 'identityUnlinked', label: 'Sign-in identity unlinked' },
  { value: 'addressChangeAsked', label: 'Address change asked' },
  { value: 'addressChanged', label: 'Address changed' },
  { value: 'usernameChanged', label: 'Username changed' },
  { value: 'accountDisabled', label: 'Account disabled' },
  { value: 'accountEnabled', label: 'Account enabled' },
  { value: 'accountDeleted', label: 'Account deleted' },
  { value: 'tokenMade', label: 'Token made' },
  { value: 'tokenRevoked', label: 'Token revoked' },
  { value: 'browsersForgotten', label: 'Remembered browsers forgotten' },
  { value: 'roleGiven', label: 'Role given' },
  { value: 'roleTaken', label: 'Role taken' },
  { value: 'roleEnded', label: 'Role ended' },
  { value: 'groupMade', label: 'Group made' },
  { value: 'groupChanged', label: 'Group changed' },
  { value: 'groupRemoved', label: 'Group removed' },
  { value: 'groupMemberAdded', label: 'Put in a group' },
  { value: 'groupMemberRemoved', label: 'Taken out of a group' },
  { value: 'groupPlaceEnded', label: 'Place in a group ended' },
  { value: 'groupRoleGiven', label: 'Group given a role' },
  { value: 'groupRoleTaken', label: 'Role taken from a group' },
  { value: 'directoryTaken', label: 'Directory taken' },
  { value: 'directoryRemoved', label: 'Directory removed' },
  { value: 'directoryOnlyOn', label: 'Directory only on' },
  { value: 'directoryOnlyOff', label: 'Directory only off' },
  { value: 'directoryOpened', label: 'Opened to its directory' },
  { value: 'directoryInviteOnly', label: 'Made invite only for its directory' },
  { value: 'directorySecondFactorVouched', label: "Directory's second factor vouched for" },
  { value: 'directorySecondFactorUnvouched', label: "Directory's second factor no longer vouched for" },
  { value: 'signUpOpened', label: 'Sign-up opened' },
  { value: 'signUpClosed', label: 'Made invite only' },
  { value: 'secondFactorRequired', label: 'Second factor required' },
  { value: 'secondFactorNotRequired', label: 'Second factor no longer required' },
  { value: 'rememberedBrowsersSet', label: 'Remembered browsers set' },
  { value: 'selfServiceResetOn', label: 'Own password reset turned on' },
  { value: 'selfServiceResetOff', label: 'Own password reset turned off' },
];

/** A field of a row as text: the empty text where the row holds none, or holds no text. */
function rowText(row: RecordData, field: string): string {
  const value = row[field];
  return typeof value === 'string' ? value : '';
}

/** A row of the failed sign-ins: its kind and what it is for as the server says them, as text. */
function attemptOf(row: RecordData): { kind: string; subject: string } {
  return {
    kind: typeof row['kind'] === 'string' ? row['kind'] : '',
    subject: typeof row['subject'] === 'string' ? row['subject'] : '',
  };
}

/**
 * What a row of the failed sign-ins counts, in words: the name a person typed for a
 * sign-in ("ada"), "Mail to ada@fleet.example" for mail and codes sent, "Wrong codes for
 * ada@fleet.example" for wrong codes entered, and the subject alone for a kind it does not
 * know.
 */
function attemptSubject(row: RecordData): string {
  const { kind, subject } = attemptOf(row);
  const said = attemptMailKinds[kind] ?? attemptGuessKinds[kind];
  return said === undefined ? subject : `${said} ${subject}`;
}

/**
 * The account a row of the failed sign-ins is kept for, by its name: "No such account"
 * on a name a person typed that no account holds, and nothing on any other row with none.
 */
function attemptAccount(row: RecordData): string {
  const account = row['account'];
  if (typeof account === 'string' && account !== '') {
    return account;
  }
  return attemptOf(row).kind === 'signIn' ? 'No such account' : '';
}

/**
 * The count of a row of the failed sign-ins: for a name, against the limit that locks it
 * ("3 of 5"); for mail, how many were sent ("3 sent"); for codes, how many were wrong
 * ("3 wrong"); and the count alone otherwise.
 */
function attemptCount(row: RecordData): string {
  const { kind } = attemptOf(row);
  const failures = String(row['failures'] ?? '');
  if (kind in attemptMailKinds) {
    return `${failures} sent`;
  }
  if (kind in attemptGuessKinds) {
    return `${failures} wrong`;
  }
  const limit = row['failureLimit'];
  return kind === 'signIn' && typeof limit === 'number' ? `${failures} of ${limit}` : failures;
}

/** The longest a lock is said with its time: one that passes later is a count no time resets. */
const attemptLockSaid = 366 * 24 * 60 * 60_000;

/**
 * The State of a row of the failed sign-ins: for a locked one, until when and how long is
 * left ("Locked until 3:15 PM, 12 minutes left", lockLine and timeLeft); "Locked" alone
 * where the lock passes more than 366 days from now, a count no time resets, or the row
 * carries no time; "Counting" for the rest.
 */
function attemptState(row: RecordData, now: number): string {
  if (row['state'] !== 'locked') {
    return attemptStateWords.find((words) => words.value === row['state'])?.label ?? String(row['state'] ?? '');
  }
  const until = row['lockedUntil'];
  const instant = typeof until === 'string' || until instanceof Date ? new Date(until) : undefined;
  const line = lockLine(until, now);
  if (instant === undefined || line === '' || instant.getTime() - now > attemptLockSaid) {
    return 'Locked';
  }
  return `${line}, ${timeLeft(instant.getTime() - now)} left`;
}

/**
 * What Unlock asks of a row of the failed sign-ins, by what it counts: of a name, that
 * its count starts over; of mail, that it can be sent again at once; of wrong codes,
 * that codes can be entered again.
 */
function unlockQuestion(row: RecordData): string {
  const { kind, subject } = attemptOf(row);
  if (kind in attemptMailKinds) {
    return `Clear this count? Mail to ${subject} can be sent again at once.`;
  }
  if (kind in attemptGuessKinds) {
    return 'Clear this count? Codes can be entered again.';
  }
  return `Unlock ${subject}? The count of failed tries starts over.`;
}

/**
 * A length of time in words a person reads at a glance: "45 minutes", "3 hours 10
 * minutes", "1 day", rounded down to the unit, and "less than a minute" at the very end.
 * Empty for none.
 */
function timeLeft(left: number): string {
  if (Number.isNaN(left) || left <= 0) {
    return '';
  }
  const minutes = Math.floor(left / 60_000);
  if (minutes < 1) {
    return 'less than a minute';
  }
  const count = (n: number, unit: string): string => `${n} ${unit}${n === 1 ? '' : 's'}`;
  if (minutes < 60) {
    return count(minutes, 'minute');
  }
  const hours = Math.floor(minutes / 60);
  if (hours < 24) {
    const rest = minutes % 60;
    return rest === 0 ? count(hours, 'hour') : `${count(hours, 'hour')} ${count(rest, 'minute')}`;
  }
  return count(Math.floor(hours / 24), 'day');
}

/** The columns of a session both lists of sessions draw, beside whose it is. */
const sessionColumns: Named[] = [
  ['authenticatedAt', 'Signed in'],
  ['updatedAt', 'Last active'],
];

/** The words for each state the server says a session is in, in the order the State column's filter offers them. */
const sessionStateWords: readonly { value: string; label: string }[] = [
  { value: 'live', label: 'Live' },
  { value: 'timedOut', label: 'Timed out' },
  { value: 'ended', label: 'Ended' },
];

/**
 * The Sessions page's State column: the state the server says a session is in, in the
 * words its filter offers (sessionStateWords); a state it does not know is written as
 * stored.
 */
const sessionStateColumn: ColumnConfig = {
  id: 'state' as FieldName,
  header: 'State',
  sortable: false,
  filterChoices: sessionStateWords,
  valueGetter: (row: RecordData) => {
    const state = typeof row['state'] === 'string' ? row['state'] : '';
    return sessionStateWords.find((words) => words.value === state)?.label ?? state;
  },
};

/**
 * What a session's Browser cell says: the browser's name, and of the session the reader
 * is using (the session read's `sessionId`), ", this browser" after it ("Chrome on macOS,
 * this browser"), or "This browser" where the session keeps no browser's name.
 */
function sessionBrowser(row: RecordData, reader: SessionInfo): string {
  const name = typeof row['browser'] === 'string' ? row['browser'] : '';
  const own = typeof reader.sessionId === 'string' && reader.sessionId !== '' && row['id'] === reader.sessionId;
  if (!own) {
    return name;
  }
  return name === '' ? 'This browser' : `${name}, this browser`;
}

/** The key of the password among the ways a person signs in (the row's `way`); every other way is an identity. */
const passwordWay = 'password';

/** Whether the ways a person signs in hold their password. */
function holdsPassword(ways: readonly RecordData[]): boolean {
  return ways.some((way) => way['way'] === passwordWay);
}

/** The ways a person signs in other than their password: the identities that can sign them in. */
function otherWays(ways: readonly RecordData[]): readonly RecordData[] {
  return ways.filter((way) => way['way'] !== passwordWay);
}

/**
 * What a person whose password is removed is left to sign in through: the words of the
 * ways the server listed beside the password (`through`, what the login page's button
 * carries for each), each once, in the list's order.
 */
function leftToSignInThrough(ways: readonly RecordData[]): string {
  const labels = [...new Set(otherWays(ways).map((way) => String(way['through'] ?? '')))].filter(
    (label) => label !== '',
  );
  if (labels.length === 0) {
    return 'They will sign in only through the other ways listed here.';
  }
  const last = labels[labels.length - 1];
  return `They will sign in through ${labels.length === 1 ? last : `${labels.slice(0, -1).join(', ')} or ${last}`} only.`;
}

/** A word with its article: "a sector", "an office". */
function withArticle(word: string): string {
  return `${articleFor(word)} ${word}`;
}

/** A PascalCase name as a route segment: `FleetStaff` is "fleet-staff". */
function kebab(name: string): string {
  return name
    .replace(/([a-z0-9])([A-Z])/g, '$1-$2')
    .replace(/([A-Z]+)([A-Z][a-z])/g, '$1-$2')
    .toLowerCase();
}
