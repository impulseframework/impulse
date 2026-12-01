import { Menu, MenuEntry, isPage, unplacedPages } from '@impulseframework/resource-angular/auth-frame';
import { appMenus } from './app.menus';
import { routes } from './app.routes';

/** Whether an entry is a page of a tenant's: its address names the tenant. */
function isTenantPage(entry: MenuEntry): boolean {
  return isPage(entry) && entry.route.some((part) => part.includes(':tenantID'));
}

describe('the menu file', () => {
  it('places every page the routes carry', () => {
    expect(unplacedPages(routes, appMenus).map((page) => page.label)).toEqual([]);
  });

  it('names a page the routes carry and no menu places', () => {
    const withoutTenantPages: Menu[] = appMenus.map((menu) => ({
      ...menu,
      groups: menu.groups.map((group) => ({
        ...group,
        entries: group.entries.filter((entry) => !isTenantPage(entry)),
      })),
    }));
    expect(unplacedPages(routes, withoutTenantPages).map((page) => page.label)).toEqual([
      'Accounts',
      'Groups',
      'Invitations',
      'Audit log',
    ]);
  });

  it('has one menu, System, and no People menu', () => {
    expect(appMenus.map((menu) => menu.label)).toEqual(['System']);
  });
});
