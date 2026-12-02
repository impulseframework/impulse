// Demonstrates: frame.menu-file.
import { TestBed } from '@angular/core/testing';
import { Route } from '@angular/router';
import { apiDescriptor } from '@app/service/zz_gen_api';
import { Methods, Resources } from '@app/service/zz_gen_constants';
import { resourceMeta } from '@app/service/zz_gen_resources';
import {
  here,
  isPage,
  Menu,
  MenuEntry,
  pageDataKey,
  unplacedPages,
} from '@impulseframework/resource-angular/auth-frame';
import { resourcePage } from '@impulseframework/resource-angular/resource-route-generator';
import { identityMenuPages, tenantsConfig } from '@impulseframework/resource-angular/identity-pages';
import { ListViewConfig } from '@impulseframework/resource-angular/types';
import { appMenus, personMenu } from './app.menus';
import { routes } from './app.routes';
import { issueBulletin, sectorsPage } from './configs/issue-bulletin.config';
import { logbookEntriesConfig } from './configs/logbookEntries.config';

/** The menu file as the frame reads it: called once, in an injection context. */
function menus(): Menu[] {
  return TestBed.runInInjectionContext(() => appMenus());
}

/** The person's own menu as the frame draws the console's entries in it (personMenu). */
const person: Menu = { label: 'Person', groups: personMenu };

describe('the menu file', () => {
  it("places every page the routes carry, in the menus or in the person's own menu", () => {
    expect(unplacedPages(routes, [...menus(), person]).map((page) => page.label)).toEqual([]);
  });

  it("places Your logbook in the person's own menu, a page every place has, mounted in Headquarters and in every sector", () => {
    const logbook = resourcePage(logbookEntriesConfig, resourceMeta);
    expect(personMenu).toEqual([{ entries: [logbook] }]);
    expect(logbook.label).toBe('Your logbook');
    expect(logbook.route).toEqual([here, 'logbook-entries']);
    // The route carries the page in both places: under Headquarters and under the sector segment.
    const carried = (found: readonly Route[]): Route[] =>
      found.flatMap((route) => [
        ...(route.data?.[pageDataKey] === logbook ? [route] : []),
        ...carried(route.children ?? []),
      ]);
    expect(carried(routes).map((route) => route.path)).toEqual(['logbook-entries', 'logbook-entries']);
  });

  it("places a sector's pages in System, the last menu, each auth's in its group after the whole service's, and has no People menu", () => {
    expect(menus().map((menu) => menu.label)).toEqual(['Records', 'Operations', 'Decks', 'Sector', 'System']);
    const system = menus().find((menu) => menu.label === 'System');
    expect((system?.groups ?? []).map((group) => group.label)).toEqual(['Crew', 'Members', undefined]);
    // The library answers the same page objects for the same request, so the entries are the
    // file's own: the whole service's side, then the sector's.
    const sides = (auth: string): MenuEntry[] => [
      ...identityMenuPages(apiDescriptor, resourceMeta, { auth, scope: 'global' }),
      ...identityMenuPages(apiDescriptor, resourceMeta, { auth, scope: 'domain' }),
    ];
    expect(system?.groups[0]?.entries).toEqual(sides('Crew'));
    expect(system?.groups[1]?.entries).toEqual(sides('Members'));
  });

  it('names a page the routes carry and no menu places', () => {
    const withoutDecks = [...menus().filter((menu) => menu.label !== 'Decks'), person];
    expect(unplacedPages(routes, withoutDecks).map((page) => page.label)).toEqual([
      'Salvage hold',
      'Call log',
      'Hazard board',
      'Expense manifests',
      'Flight deck',
      'Hangar deck',
      'Squadron roster',
      'Briefing',
    ]);
  });

  it("places All sectors in Records: the library's page over the crew's list of sectors, the invitations waiting above it, and Issue Bulletin on a sector's page", () => {
    const records = menus().find((menu) => menu.label === 'Records');
    const placed = (records?.groups ?? [])
      .flatMap((group) => group.entries)
      .filter(isPage)
      .find((entry) => entry.label === 'All sectors');
    expect(placed?.route).toEqual(['sectors']);
    // The route the page lives at carries the same page: the menu file and the routes pass the same options.
    const carried = (found: readonly Route[]): Route[] =>
      found.flatMap((route) => [
        ...(route.data?.[pageDataKey] === placed ? [route] : []),
        ...carried(route.children ?? []),
      ]);
    expect(carried(routes).map((route) => route.path)).toEqual(['sectors']);

    const config = tenantsConfig(apiDescriptor, resourceMeta, sectorsPage);
    const list = config.parentConfig as ListViewConfig;
    expect([list.primaryResource, list.title]).toEqual([Resources.CrewListedSectors, 'Sectors']);
    expect(list.listColumns.filter((column) => !column.hidden).map((column) => column.header)).toEqual([
      'Name',
      'Region',
      'Established',
      'Disabled',
      'Directory',
      'Directory only',
      'People',
      'Since',
    ]);
    expect(list.above?.map((above) => [above.primaryResource, above.title])).toEqual([
      [Resources.CrewInvitedSectors, 'Invited sectors, waiting for a first sign-in'],
    ]);
    expect(config.rpcConfigs).toEqual([issueBulletin]);
  });

  it("places Invite a sector… in Records after All sectors: an action outside every sector that opens the page with the invitation's dialog", () => {
    const records = menus().find((menu) => menu.label === 'Records');
    const entries = (records?.groups ?? []).flatMap((group) => group.entries);
    const at = entries.findIndex((entry) => entry.label === 'All sectors');
    const action = entries[at + 1];
    expect(action && 'run' in action ? [action.label, action.icon, action.place, action.permission] : action).toEqual([
      'Invite a sector…',
      'send',
      'outside',
      { resource: Methods.InviteCrewSector, permission: 'Execute' },
    ]);
  });
});
