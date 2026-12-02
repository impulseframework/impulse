import { Location, PlatformLocation } from '@angular/common';
import { ApplicationRef, signal } from '@angular/core';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import { filter, firstValueFrom } from 'rxjs';
import { By } from '@angular/platform-browser';
import { ActivatedRoute, NavigationEnd, Router } from '@angular/router';
import {
  ApiDescriptor,
  ClientBase,
  createClient,
  Domain,
  FieldMeta,
  PermissionDigest,
  Resource,
  ResourceDescriptor,
  ResourceMeta,
  TransportRequest,
  TransportResponse,
} from '@impulseframework/resource';
import { scriptedTransport, ScriptedTransport } from '@impulseframework/resource/testing';
import { here } from '@impulseframework/resource-angular/auth-frame';
import { AuthService } from '@impulseframework/resource-angular/auth-service';
import { AppGridComponent, ColumnFilter } from '@impulseframework/resource-angular/grid';
import { RESOURCE_CLIENT } from '@impulseframework/resource-angular/resource-client';
import { registerResourcePage, registerRowPage } from '@impulseframework/resource-angular/resource-nav';
import { provideResourceTesting } from '@impulseframework/resource-angular/testing';
import {
  ColumnConfig,
  FieldName,
  FieldSort,
  iconCellKey,
  listViewConfig,
  ListViewConfigOptions,
  RecordData,
  RESOURCE_DOMAIN,
  RESOURCE_META,
  rootConfig,
  SessionInfo,
} from '@impulseframework/resource-angular/types';

import { notNamedFor } from '../../auth-frame/frame-testing';
import { CompoundResourceComponent } from '../compound-resource/compound-resource.component';
import {
  DeleteConfirmation,
  deleteQuestion,
  DeleteResourceConfirmationModalComponent,
} from '../delete-resource-confirmation-modal/delete-resource-confirmation-modal.component';
import { fragmentFilters } from './address-filters';
import { ResourceListComponent } from './resource-list.component';

// The list page over a key-less resource: the whole list as one page, every row identified
// by its position, and a config asking for a page size, a row expansion, or a row route
// the page cannot honor refused when the page is built, naming the resource. A keyed
// resource's page is untouched by the same checks.

const field = (fieldName: string, extra: Partial<FieldMeta> = {}): FieldMeta =>
  ({ fieldName, displayType: 'string', required: false, isIndex: false, ...extra }) as FieldMeta;

const orders = 'StandingOrders' as Resource;
const ships = 'Ships' as Resource;
const calls = 'DistressCalls' as Resource;
const clients = 'Clients' as Resource;
const contacts = 'ClientContacts' as Resource;
const patrols = 'Patrols' as Resource;
const squadrons = 'Squadrons' as Resource;

/** The base64 of 32 zero bytes: a SHA-256 digest. */
const digest32 = btoa(String.fromCharCode(...new Array<number>(32).fill(0)));

const metas: Record<string, ResourceMeta> = {
  [orders]: {
    route: 'standing-orders',
    readDisabled: true,
    createDisabled: true,
    updateDisabled: true,
    deleteDisabled: true,
    fields: [field('section', { filterable: 'always' }), field('directive')],
  } as ResourceMeta,
  [ships]: {
    route: 'ships',
    fields: [
      field('id', { primaryKey: { ordinalPosition: 0 } }),
      field('name'),
      field('cargoBays', { displayType: 'number[]', sortable: false }),
      // A list of roles' names: the metadata lists the roles it may hold.
      field('crewRoles', { displayType: 'string[]', sortable: false, roles: ['NightShiftLead', 'Reader'] }),
      // A role's name the server filters by, and one it does not.
      field('dutyRole', { isIndex: true, filterable: 'always', roles: ['NightShiftLead', 'Reader'] }),
      field('reliefRole', { roles: ['Reader'] }),
      // A role's name the server filters by, on a resource whose role file names none it may hold.
      field('watchRole', { isIndex: true, filterable: 'always', roles: [] }),
      field('digest', { displayType: 'bytes', sortable: false }),
      field('lastRefitAt', { displayType: 'date' }),
      field('decommissioned', { displayType: 'boolean' }),
      field('flagged', { displayType: 'nullboolean' }),
      field('limitStatus'),
      field('activeLearners', { displayType: 'number' }),
      field('partnerLimit', { displayType: 'number' }),
      field('clientId', { isIndex: true, filterable: 'always' }),
      field('homePort', { isIndex: true, filterable: 'always' }),
      field('registry', { isIndex: true, filterable: 'always' }),
      // A field the server filters only beside an indexed filter, and matches no text in.
      field('berthNote', { filterable: 'withIndexed' }),
      // A field that takes one of a fixed set of values: the metadata lists each stored
      // key beside its name.
      field('statusId', {
        displayType: 'enumerated',
        isIndex: true,
        filterable: 'always',
        enumeration: [
          { id: 'docked', display: 'Docked' },
          { id: 'in_refit', display: 'In refit' },
          { id: 'on_patrol', display: 'On patrol' },
        ],
      }),
    ],
  } as ResourceMeta,
  [calls]: {
    route: 'distress-calls',
    rowWords: { one: 'distress call', many: 'distress calls' },
    fields: [
      field('id', { primaryKey: { ordinalPosition: 0 } }),
      field('summary'),
      field('transcript', { writeOnly: true }),
    ],
  } as ResourceMeta,
  // A resource with a search box: its token columns answer the matches, the contact
  // email is PII, and a contact's name reaches the box through @searchAlso under its
  // dotted name, governed by the contact resource's grant on displayName.
  [clients]: {
    route: 'clients',
    fields: [
      field('id', { primaryKey: { ordinalPosition: 0 }, isIndex: true, filterable: 'always' }),
      field('name', { isIndex: true, filterable: 'always', search: ['contains', 'startswith', 'endswith'] }),
      field('contactEmail', { filterable: 'withIndexed', search: ['contains'], pii: true }),
      field('notes', { filterable: 'withIndexed', search: ['contains'] }),
    ],
    searchFields: ['name', 'contactEmail', 'clientContact.displayName'],
    searchBranches: [{ field: 'clientContact.displayName', resource: contacts, fieldName: 'displayName' }],
  } as ResourceMeta,
  // A patrol's squadron is a row with a name (the squadrons' @name), which the server
  // answers beside the id and filters and matches text in; its level is one of a fixed
  // set, whose names have a name field beside the id too.
  [patrols]: {
    route: 'patrols',
    fields: [
      field('id', { primaryKey: { ordinalPosition: 0 } }),
      field('name'),
      field('squadronId', {
        displayType: 'enumerated',
        isIndex: true,
        filterable: 'always',
        enumeratedResource: squadrons,
      }),
      field('levelId', {
        displayType: 'enumerated',
        isIndex: true,
        filterable: 'always',
        enumeration: [
          { id: 'run', display: 'Run' },
          { id: 'visit', display: 'Visit' },
        ],
      }),
    ],
    nameFields: [
      { fieldName: 'squadronName', of: 'squadronId', filterable: 'always', search: ['contains'] },
      { fieldName: 'levelName', of: 'levelId', filterable: 'always' },
    ],
  } as ResourceMeta,
  [squadrons]: {
    route: 'squadrons',
    nameField: 'name',
    fields: [field('id', { primaryKey: { ordinalPosition: 0 } }), field('name')],
  } as ResourceMeta,
};

/** The generated descriptor as the console's would read: the key-less list over an empty key tuple, the ships keyed. */
const descriptor: ApiDescriptor = {
  permissionDigestRoute: 'permission-digest',
  userDomainsRoute: 'user-domains',
  features: { route: 'features' },
  resources: {
    [orders]: {
      resource: orders,
      property: 'standingOrders',
      route: 'standing-orders',
      scope: 'global',
      consolidated: false,
      keys: [],
      operations: ['list'],
      page: { default: 50 },
    },
    [ships]: {
      resource: ships,
      property: 'ships',
      route: 'ships',
      scope: 'global',
      consolidated: false,
      keys: ['id'],
      operations: ['list', 'read'],
      page: { default: 25, max: 200 },
    },
    [calls]: {
      resource: calls,
      property: 'distressCalls',
      route: 'distress-calls',
      scope: 'global',
      consolidated: false,
      keys: ['id'],
      operations: ['list', 'read'],
      page: { default: 10, max: 100 },
    },
    [clients]: {
      resource: clients,
      property: 'clients',
      route: 'clients',
      scope: 'global',
      consolidated: false,
      keys: ['id'],
      operations: ['list', 'read'],
      page: { default: 25, max: 200 },
    },
    [patrols]: {
      resource: patrols,
      property: 'patrols',
      route: 'patrols',
      scope: 'global',
      consolidated: false,
      keys: ['id'],
      operations: ['list', 'read'],
      page: { default: 25, max: 200 },
      order: [{ field: 'name', direction: 'asc' }],
    },
  },
  methods: {},
};

describe('ResourceListComponent', () => {
  let fixture: ComponentFixture<ResourceListComponent>;
  let transport: ScriptedTransport;

  const create = async (
    options: Omit<ListViewConfigOptions, 'elements'>,
    rows: Record<string, unknown>[] = [],
    server?: (request: TransportRequest) => TransportResponse | Promise<TransportResponse>,
  ): Promise<void> => {
    const config = listViewConfig({ elements: [], ...options });
    transport = scriptedTransport(
      server ?? { status: 200, body: rows, headers: { 'total-count': String(rows.length) } },
    );
    await TestBed.configureTestingModule({
      imports: [ResourceListComponent],
      providers: [
        provideResourceTesting({
          transport,
          client: (t) => createClient(descriptor, { baseUrl: '/api', transport: t }),
        }),
        { provide: RESOURCE_META, useValue: (resource: Resource): ResourceMeta => metas[resource] },
        {
          provide: ActivatedRoute,
          useValue: {
            snapshot: { data: { config: rootConfig({ parentConfig: config }) }, params: {}, queryParams: {} },
          },
        },
      ],
    }).compileComponents();
    fixture = TestBed.createComponent(ResourceListComponent);
    fixture.componentRef.setInput('compoundResourceComponent', CompoundResourceComponent);
    fixture.componentRef.setInput('resourceConfig', config);
  };

  const columns = [{ id: 'section' as FieldName }, { id: 'directive' as FieldName }];

  describe('refuses a config asking a key-less resource for what its page cannot have', () => {
    const cases: { name: string; options: Omit<ListViewConfigOptions, 'elements'>; want: RegExp }[] = [
      {
        name: 'a page size: the list is served whole',
        options: { primaryResource: orders, listColumns: columns, pageSize: 10 },
        want: /^StandingOrders: pageSize 10 is set, .* served whole, no page size$/,
      },
      {
        name: 'a row expansion: no key to open a row by',
        options: { primaryResource: orders, listColumns: columns, enableRowExpansion: true },
        want: /^StandingOrders: enableRowExpansion is set, .* no key to open a row by$/,
      },
      {
        name: 'a row route naming a field with no target, as on any resource',
        options: { primaryResource: orders, listColumns: columns, rowRoute: 'section' as FieldName },
        want: /^StandingOrders: rowRoute names section, which names no resource in the metadata/,
      },
    ];

    for (const tt of cases) {
      it(tt.name, async () => {
        await create(tt.options);
        expect(() => fixture.detectChanges()).toThrow(tt.want);
      });
    }
  });

  describe('over a key-less resource with a config it can honor', () => {
    beforeEach(async () => {
      await create({ primaryResource: orders, listColumns: columns, enableVirtualScroll: true });
      fixture.detectChanges();
      await TestBed.inject(ApplicationRef).whenStable();
    });

    it('identifies rows by position and opens nothing', () => {
      const component = fixture.componentInstance;
      expect(component.keyless()).toBe(true);
      expect(component.rowKey()).toBeUndefined();
      expect(component.expansionKey()).toBeUndefined();
      expect(component.rowTarget()).toBeUndefined();
      expect(component.canView()).toBe(false);
      expect(component.deletesFromList()).toBe(false);
      expect(component.columns().map((col) => col.id)).toEqual(['section', 'directive']);
    });

    it('asks for the whole list once, with no limit and no cursor', () => {
      expect(transport.requests.map((request) => `${request.method} ${request.url}`)).toEqual([
        'GET /api/standing-orders?columns=section%2Cdirective&count=true',
      ]);
    });
  });

  /** Waits for the store's page request, a plain promise the application's stability does not track, to land. */
  const settle = async (): Promise<void> => {
    await TestBed.inject(ApplicationRef).whenStable();
    for (let i = 0; i < 50 && fixture.componentInstance.store.pageStatus() !== 'resolved'; i++) {
      await new Promise((resolve) => setTimeout(resolve, 0));
    }
    fixture.detectChanges();
  };

  describe("writes each cell by its field's display type", () => {
    it('a number array as its elements, a bytes value as its size, a date as its day and time of day, and nothing configured otherwise', async () => {
      const kestrel = {
        id: 's-1',
        name: 'Kestrel',
        cargoBays: [60, 60, 30],
        digest: digest32,
        // No offset: a moment on the viewer's clock, written the same wherever the spec runs.
        lastRefitAt: '2026-09-21T12:00:00',
      };
      await create(
        {
          primaryResource: ships,
          listColumns: [
            { id: 'name' as FieldName },
            { id: 'cargoBays' as FieldName },
            { id: 'digest' as FieldName },
            { id: 'lastRefitAt' as FieldName },
          ],
        },
        [kestrel],
      );
      fixture.detectChanges();
      await settle();
      const row = fixture.componentInstance.processedRowData()[0];
      expect(row['name']).toBe('Kestrel');
      expect(row['cargoBays']).toBe('60, 60, 30');
      expect(row['digest']).toBe('32 B');
      expect(row['lastRefitAt']).toBe('9/21/26 12:00 PM');
      const cells = Array.from(
        (fixture.nativeElement as HTMLElement).querySelectorAll('tr.impulse-row td.data-col'),
      ).map((td) => td.textContent?.trim());
      expect(cells).toEqual(['Kestrel', '60, 60, 30', '32 B', '9/21/26 12:00 PM']);
      expect((fixture.nativeElement as HTMLElement).textContent).not.toContain(digest32);
    });

    it('a date by the format of a column that configures one, as it always has', async () => {
      await create(
        {
          primaryResource: ships,
          listColumns: [{ id: 'name' as FieldName }, { id: 'lastRefitAt' as FieldName, formatType: 'yyyy-MM-dd' }],
        },
        [{ id: 's-1', name: 'Kestrel', lastRefitAt: '2026-09-21T12:00:00' }],
      );
      fixture.detectChanges();
      await settle();
      expect(fixture.componentInstance.processedRowData()[0]['lastRefitAt']).toBe('2026-09-21');
    });
  });

  describe('writes a field that takes fixed values by the name of each value', () => {
    const listRequests = (): string[] => transport.requests.map((request) => `${request.method} ${request.url}`);

    it('in the cell and in the filter menu, never the stored key, and asks the server by the key', async () => {
      await create(
        {
          primaryResource: ships,
          listColumns: [{ id: 'name' as FieldName }, { id: 'statusId' as FieldName, header: 'Status' }],
        },
        [
          { id: 's-1', name: 'Kestrel', statusId: 'in_refit' },
          { id: 's-2', name: 'Osprey', statusId: 'on_patrol' },
          { id: 's-3', name: 'Heron', statusId: 'mothballed' },
          { id: 's-4', name: 'Tern', statusId: null },
        ],
      );
      fixture.detectChanges();
      await settle();
      const element = fixture.nativeElement as HTMLElement;
      const cells = Array.from(element.querySelectorAll('tr.impulse-row')).map((row) =>
        Array.from(row.querySelectorAll('td.data-col')).map((td) => td.textContent?.trim()),
      );

      // A value the metadata does not list is written as it is, and a row with none is empty.
      expect(cells).toEqual([
        ['Kestrel', 'In refit'],
        ['Osprey', 'On patrol'],
        ['Heron', 'mothballed'],
        ['Tern', ''],
      ]);

      // The table is handed the same names for the column's filter menu, each beside the
      // key the server filters by, in the metadata's order.
      const grid = fixture.debugElement.query(By.directive(AppGridComponent)).componentInstance as AppGridComponent;
      expect(grid.filterChoices()).toEqual({
        statusId: [
          { value: 'docked', label: 'Docked' },
          { value: 'in_refit', label: 'In refit' },
          { value: 'on_patrol', label: 'On patrol' },
        ],
      });

      // What the menu emits for two names ticked is asked of the server by their keys, and
      // the heading still asks for a sort by the field.
      fixture.componentInstance.onFilterChange([{ field: 'statusId', operator: 'in', value: 'docked,in_refit' }]);
      await settle();
      expect(listRequests().at(-1)).toBe(
        'GET /api/ships?filter=statusId%3Ain%3A%28docked%2Cin_refit%29&columns=name%2CstatusId%2Cid&count=true',
      );
      const headings = Array.from(element.querySelectorAll('th.data-col'))
        .filter((th) => th.querySelector('.col-header'))
        .map(
          (th) =>
            `${th.querySelector('.col-header')?.textContent?.trim()}: ${th.querySelector('button.header-label') ? 'a button' : 'words'}`,
        );
      expect(headings).toEqual(['Name: a button', 'Status: a button']);
    });
  });

  describe('offers the words a column of its config names for the values it filters by', () => {
    const listRequests = (): string[] => transport.requests.map((request) => `${request.method} ${request.url}`);
    const registries = [
      { value: 'naval', label: 'Navy' },
      { value: 'civil', label: 'Civilian' },
    ];
    const grid = (): AppGridComponent =>
      fixture.debugElement.query(By.directive(AppGridComponent)).componentInstance as AppGridComponent;

    it("in the column's filter menu, in the config's order, and asks the server by the value", async () => {
      await create(
        {
          primaryResource: ships,
          listColumns: [{ id: 'name' as FieldName }, { id: 'registry' as FieldName, filterChoices: registries }],
        },
        [{ id: 's-1', name: 'Kestrel', registry: 'naval' }],
      );
      fixture.detectChanges();
      await settle();
      expect(grid().filterChoices()).toEqual({ registry: registries });

      fixture.componentInstance.onFilterChange([{ field: 'registry', operator: 'eq', value: 'civil' }]);
      await settle();
      expect(listRequests().at(-1)).toBe(
        'GET /api/ships?filter=registry%3Aeq%3Acivil&columns=name%2Cregistry%2Cid&count=true',
      );
    });

    it('in place of the Yes and No a yes-or-no field offers', async () => {
      const service = [
        { value: 'false', label: 'In service' },
        { value: 'true', label: 'Retired' },
      ];
      await create(
        {
          primaryResource: ships,
          listColumns: [
            { id: 'name' as FieldName },
            { id: 'decommissioned' as FieldName, filterChoices: service },
            { id: 'flagged' as FieldName },
          ],
        },
        [{ id: 's-1', name: 'Kestrel', decommissioned: false, flagged: null }],
      );
      fixture.detectChanges();
      await settle();
      expect(grid().filterChoices()).toEqual({
        decommissioned: service,
        flagged: [
          { value: 'true', label: 'Yes' },
          { value: 'false', label: 'No' },
        ],
      });
    });
  });

  describe("hands a column's getter the session read beside the row", () => {
    const rows = [
      { id: 's-1', name: 'Kestrel' },
      { id: 's-2', name: 'Osprey' },
    ];
    /** The session the server says the browser is signed in with, at each read of it. */
    let signedInWith = 's-1';
    const server = (request: TransportRequest): TransportResponse => {
      const path = request.url.split('?')[0];
      if (path === '/api/user/session') {
        return { status: 200, body: { authenticated: true, username: 'gale', sessionId: signedInWith } };
      }
      if (path === '/api/permission-digest') {
        const digest: PermissionDigest = {
          [ships]: { List: 'granted' },
          [`${ships}.id`]: { List: 'granted' },
          [`${ships}.name`]: { List: 'granted' },
        };
        return { status: 200, body: digest };
      }
      if (path === '/api/user-domains') {
        return { status: 200, body: [] };
      }
      return { status: 200, body: rows, headers: { 'total-count': String(rows.length) } };
    };
    const names = (): (string | undefined)[] =>
      Array.from((fixture.nativeElement as HTMLElement).querySelectorAll('tr.impulse-row')).map((row) =>
        row.querySelector('td.data-col')?.textContent?.trim(),
      );

    it('so a cell says which row is the reader’s own, and the rows are drawn again when the read changes', async () => {
      const handed: { id: unknown; reader: SessionInfo }[] = [];
      await create(
        {
          primaryResource: ships,
          listColumns: [
            {
              id: 'name' as FieldName,
              valueGetter: (row: RecordData, reader: SessionInfo): string => {
                handed.push({ id: row['id'], reader });
                return row['id'] === reader.sessionId ? `${String(row['name'])}, yours` : String(row['name']);
              },
            },
          ],
        },
        rows,
        server,
      );
      const auth = TestBed.inject(AuthService);
      signedInWith = 's-1';
      await firstValueFrom(auth.checkUserSession());
      fixture.detectChanges();
      await settle();
      expect(names()).toEqual(['Kestrel, yours', 'Osprey']);
      expect(handed.at(-1)?.reader).toBe(auth.sessionInfo());

      signedInWith = 's-2';
      await firstValueFrom(auth.checkUserSession());
      fixture.detectChanges();
      await settle();
      expect(names()).toEqual(['Kestrel', 'Osprey, yours']);
    });
  });

  describe('draws a column on an id by the name of the row it points to', () => {
    const listRequests = (): string[] => transport.requests.map((request) => `${request.method} ${request.url}`);
    const headingButton = (words: string): HTMLElement | undefined =>
      Array.from(
        (fixture.nativeElement as HTMLElement).querySelectorAll<HTMLElement>('th.data-col button.header-label'),
      ).find((button) => button.textContent?.includes(words));
    const grid = (): AppGridComponent =>
      fixture.debugElement.query(By.directive(AppGridComponent)).componentInstance as AppGridComponent;

    it('asks for the name beside the id, draws it or the id where a row has none, sorts by it from its heading and filters by it', async () => {
      await create(
        { primaryResource: patrols, listColumns: [{ id: 'name' as FieldName }, { id: 'squadronId' as FieldName }] },
        [
          { id: 'p-1', name: 'Dawn', squadronId: 'q-1', squadronName: 'Hammer' },
          { id: 'p-2', name: 'Dusk', squadronId: 'q-2', squadronName: null },
        ],
      );
      fixture.detectChanges();
      await settle();
      const element = fixture.nativeElement as HTMLElement;

      expect(listRequests()).toEqual(['GET /api/patrols?columns=name%2CsquadronId%2CsquadronName%2Cid&count=true']);
      const cells = Array.from(element.querySelectorAll('tr.impulse-row')).map((row) =>
        Array.from(row.querySelectorAll('td.data-col')).map((td) => td.textContent?.trim()),
      );
      expect(cells).toEqual([
        ['Dawn', 'Hammer'],
        ['Dusk', 'q-2'],
      ]);
      expect(
        Array.from(element.querySelectorAll('th.data-col .col-header')).map((th) => th.textContent?.trim()),
      ).toEqual(['Name', 'Squadron']);
      expect(grid().filterability()).toMatchObject({ squadronName: 'always' });
      expect(grid().searches()).toEqual({ squadronName: ['contains'] });

      headingButton('Squadron')?.click();
      fixture.detectChanges();
      await settle();
      expect(fixture.componentInstance.store.sorts()).toEqual([{ field: 'squadronName', direction: 'asc' }]);
      expect(new URL(transport.requests.at(-1)?.url ?? '', 'http://list.test').searchParams.get('sort')).toBe(
        'squadronName:asc',
      );

      fixture.componentInstance.onFilterChange([{ field: 'squadronName', operator: 'contains', value: 'ham' }]);
      await settle();
      expect(new URL(transport.requests.at(-1)?.url ?? '', 'http://list.test').searchParams.get('filter')).toBe(
        'squadronName:contains:ham',
      );
    });

    it("a heading press on a fixed set's column sorts by the names beside it, and the table's arrow stands on that column", async () => {
      await create(
        {
          primaryResource: patrols,
          listColumns: [{ id: 'name' as FieldName }, { id: 'levelId' as FieldName, header: 'Level' }],
        },
        [{ id: 'p-1', name: 'Dawn', levelId: 'visit' }],
      );
      fixture.detectChanges();
      await settle();
      expect(listRequests()).toEqual(['GET /api/patrols?columns=name%2ClevelId%2Cid&count=true']);

      headingButton('Level')?.click();
      fixture.detectChanges();
      await settle();
      expect(fixture.componentInstance.store.sorts()).toEqual([{ field: 'levelName', direction: 'asc' }]);
      expect(grid().sorts()).toEqual([{ field: 'levelId', direction: 'asc' }]);
      const cells = Array.from(
        (fixture.nativeElement as HTMLElement).querySelectorAll('tr.impulse-row td.data-col'),
      ).map((td) => td.textContent?.trim());
      expect(cells).toEqual(['Dawn', 'Visit']);
    });
  });

  describe('filters beside the key of the record it is under', () => {
    it("draws a companion-only column's control enabled where the page's own filter holds an indexed field, and keeps a filter on that column alone", async () => {
      await create(
        {
          primaryResource: ships,
          listColumns: [{ id: 'name' as FieldName }, { id: 'berthNote' as FieldName, header: 'Berth' }],
        },
        [{ id: 's-1', name: 'Kestrel', berthNote: 'aft' }],
      );
      // A child list's parent key comes in as the list's filter; no column shows it.
      fixture.componentRef.setInput('filter', 'homePort:eq:Anvil');
      fixture.detectChanges();
      await settle();
      const heading = Array.from((fixture.nativeElement as HTMLElement).querySelectorAll('th.data-col')).find(
        (th) => th.querySelector('.col-header')?.textContent?.trim() === 'Berth',
      );
      const control = heading?.querySelector<HTMLButtonElement>('button.filter-trigger');

      expect(control).toBeTruthy();
      expect(control?.disabled).toBe(false);

      fixture.componentInstance.onFilterChange([{ field: 'berthNote', operator: 'eq', value: 'aft' }]);
      await settle();

      expect(fixture.componentInstance.store.columnFilters()).toEqual([
        { field: 'berthNote', operator: 'eq', value: 'aft' },
      ]);
      expect(new URL(transport.requests.at(-1)?.url ?? '', 'http://list.test').searchParams.get('filter')).toBe(
        '((homePort:eq:Anvil)),(berthNote:eq:aft)',
      );
    });
  });

  describe('offers no sort the server refuses', () => {
    it('draws the heading of a column whose field the metadata marks sortable: false as words, and every other as a button', async () => {
      await create(
        {
          primaryResource: ships,
          listColumns: [
            { id: 'name' as FieldName },
            { id: 'cargoBays' as FieldName },
            { id: 'digest' as FieldName },
            { id: 'lastRefitAt' as FieldName },
          ],
        },
        [
          {
            id: 's-1',
            name: 'Kestrel',
            cargoBays: [60, 60, 30],
            digest: digest32,
            lastRefitAt: '2026-09-21T12:00:00Z',
          },
        ],
      );
      fixture.detectChanges();
      await settle();
      const element = fixture.nativeElement as HTMLElement;
      const headings = Array.from(element.querySelectorAll('th.data-col'))
        .filter((th) => th.querySelector('.col-header'))
        .map(
          (th) =>
            `${th.querySelector('.col-header')?.textContent?.trim()}: ${th.querySelector('button.header-label') ? 'a button' : 'words'}`,
        );

      // The server orders text and moments, and answers 400 to a sort by a list or by
      // bytes: the metadata says which, and the table offers the first two alone.
      expect(headings).toEqual(['Name: a button', 'Cargo Bays: words', 'Digest: words', 'Last Refit At: a button']);

      // A click on the words asks the server for nothing.
      const before = transport.requests.length;
      (element.querySelectorAll('th.data-col .header-words')[0] as HTMLElement).click();
      fixture.detectChanges();
      await settle();
      expect(transport.requests.length).toBe(before);
      expect(fixture.componentInstance.store.sorts()).toEqual([]);
    });

    describe('asks a computed resource for no configured sort by a field the digest lists as conditional', () => {
      // The server orders a computed resource by its real values and refuses the whole
      // list for a sort by a field the caller holds as conditional: the name here, beside
      // the notes held outright. A table sorts over what the caller may see.
      const digest: PermissionDigest = {
        [clients]: { List: 'granted' },
        [`${clients}.id`]: { List: 'granted' },
        [`${clients}.name`]: { List: 'conditional' },
        [`${clients}.notes`]: { List: 'granted' },
      };
      const nameThenNotes: FieldSort[] = [
        { field: 'name' as FieldName, direction: 'asc' },
        { field: 'notes' as FieldName, direction: 'desc' },
      ];
      /** The digest the transport answers at each read of it. */
      let answer: PermissionDigest;
      beforeEach(() => {
        answer = digest;
      });
      /** The sort of each of the page's requests for the clients, in the order asked. */
      const clientsSorts = (): (string | null)[] =>
        transport.requests
          .filter((request) => request.url.split('?')[0] === '/api/clients')
          .map((request) => new URL(request.url, 'http://list.test').searchParams.get('sort'));
      /** The sort of the page's first request for the clients, with the name and the notes listed. */
      const firstSort = async (
        computedClients: boolean,
        sorts: FieldSort[] = nameThenNotes,
        clientsDescriptor: ResourceDescriptor = descriptor.resources[clients],
      ): Promise<string | null> => {
        const config = listViewConfig({
          elements: [],
          primaryResource: clients,
          listColumns: [{ id: 'name' as FieldName }, { id: 'notes' as FieldName }],
          sorts,
        });
        transport = scriptedTransport((request: TransportRequest): TransportResponse =>
          request.url.startsWith('/api/permission-digest')
            ? { status: 200, body: answer }
            : { status: 200, body: [], headers: { 'total-count': '0' } },
        );
        const described: ApiDescriptor = {
          ...descriptor,
          resources: { ...descriptor.resources, [clients]: clientsDescriptor },
        };
        await TestBed.configureTestingModule({
          imports: [ResourceListComponent],
          providers: [
            provideResourceTesting({
              transport,
              client: (t) => createClient(described, { baseUrl: '/api', transport: t }),
            }),
            {
              provide: RESOURCE_META,
              useValue: (resource: Resource): ResourceMeta =>
                computedClients && resource === clients ? { ...metas[clients], computed: true } : metas[resource],
            },
            {
              provide: ActivatedRoute,
              useValue: {
                snapshot: { data: { config: rootConfig({ parentConfig: config }) }, params: {}, queryParams: {} },
              },
            },
          ],
        }).compileComponents();
        await TestBed.inject<ClientBase>(RESOURCE_CLIENT).permissions.loadDigest();
        fixture = TestBed.createComponent(ResourceListComponent);
        fixture.componentRef.setInput('compoundResourceComponent', CompoundResourceComponent);
        fixture.componentRef.setInput('resourceConfig', config);
        fixture.detectChanges();
        await settle();
        return clientsSorts()[0] ?? null;
      };
      /** Reads the digest again, with the transport answering `next`, and lets the page ask what follows. */
      const readAgain = async (next: PermissionDigest): Promise<void> => {
        answer = next;
        await TestBed.inject<ClientBase>(RESOURCE_CLIENT).permissions.loadDigest();
        fixture.detectChanges();
        await settle();
      };

      it('over a computed resource, the sort by the granted field alone', async () => {
        expect(await firstSort(true)).toBe('notes:desc');
      });

      it('over a table, both sorts', async () => {
        expect(await firstSort(false)).toBe('name:asc,notes:desc');
      });

      it('over a computed resource with no declared order, whose every configured sort is cut, the key ascending', async () => {
        expect(await firstSort(true, [nameThenNotes[0]])).toBe('id:asc');
      });

      it('over a computed resource with a declared order, whose every configured sort is cut, no sort: the declared order applies', async () => {
        const ordered: ResourceDescriptor = {
          ...descriptor.resources[clients],
          order: [{ field: 'notes', direction: 'asc' }],
        };

        expect(await firstSort(true, [nameThenNotes[0]], ordered)).toBeNull();
      });

      it('follows the digest: a sort by a field the digest lists as conditional is cut when it is read again, and asked again where it is granted', async () => {
        const granted: PermissionDigest = { ...digest, [`${clients}.name`]: { List: 'granted' } };
        answer = granted;

        expect(await firstSort(true)).toBe('name:asc,notes:desc');

        const before = clientsSorts().length;
        await readAgain(digest);
        expect(clientsSorts().at(-1)).toBe('notes:desc');
        expect(
          clientsSorts()
            .slice(before)
            .filter((sort) => sort?.includes('name')),
        ).toEqual([]);

        await readAgain(granted);
        expect(clientsSorts().at(-1)).toBe('name:asc,notes:desc');

        const asked = fixture.componentInstance.store.sorts();
        await readAgain(granted);
        expect(fixture.componentInstance.store.sorts()).toBe(asked);
      });
    });

    it("asks for no configured sort by a field the role's List does not name: one request, by the key, and its rows drawn", async () => {
      // The digest names the clients' name and not their notes, and the server refuses the
      // whole list for a sort by a field the caller may not list, a table's as a computed
      // resource's.
      const digest: PermissionDigest = {
        [clients]: { List: 'granted' },
        [`${clients}.id`]: { List: 'granted' },
        [`${clients}.name`]: { List: 'granted' },
      };
      const rows = [
        { id: 'c-1', name: 'Meridian' },
        { id: 'c-2', name: 'Halyard' },
      ];
      await create(
        {
          primaryResource: clients,
          listColumns: [{ id: 'name' as FieldName }],
          sorts: [{ field: 'notes' as FieldName, direction: 'desc' }],
        },
        [],
        (request) =>
          request.url.startsWith('/api/permission-digest')
            ? { status: 200, body: digest }
            : { status: 200, body: rows, headers: { 'total-count': '2' } },
      );
      await TestBed.inject<ClientBase>(RESOURCE_CLIENT).permissions.loadDigest();
      fixture.detectChanges();
      await settle();

      const asked = transport.requests
        .filter((request) => request.url.split('?')[0] === '/api/clients')
        .map((request) => new URL(request.url, 'http://list.test').searchParams.get('sort'));
      expect(asked).toEqual(['id:asc']);
      const cells = Array.from(
        (fixture.nativeElement as HTMLElement).querySelectorAll('tr.impulse-row td.data-col'),
      ).map((cell) => cell.textContent?.trim());
      expect(cells).toEqual(['Meridian', 'Halyard']);
    });

    it('asks for no configured sort by a name field the digest does not list, though it lists the id beside it', async () => {
      // The digest lists the patrol's squadron and not the squadron's name, so the server
      // refuses a sort by the name; the patrols' declared order applies.
      const digest: PermissionDigest = {
        [patrols]: { List: 'granted' },
        [`${patrols}.name`]: { List: 'granted' },
        [`${patrols}.squadronId`]: { List: 'granted' },
        [squadrons]: { List: 'granted' },
        [`${squadrons}.callSign`]: { List: 'granted' },
      };
      await create(
        {
          primaryResource: patrols,
          listColumns: [{ id: 'name' as FieldName }, { id: 'squadronId' as FieldName }],
          sorts: [{ field: 'squadronName' as FieldName, direction: 'asc' }],
        },
        [],
        (request) =>
          request.url.startsWith('/api/permission-digest')
            ? { status: 200, body: digest }
            : { status: 200, body: [], headers: { 'total-count': '0' } },
      );
      await TestBed.inject<ClientBase>(RESOURCE_CLIENT).permissions.loadDigest();
      fixture.detectChanges();
      await settle();

      const asked = transport.requests
        .filter((request) => request.url.split('?')[0] === '/api/patrols')
        .map((request) => new URL(request.url, 'http://list.test').searchParams.get('sort'));
      expect(asked).toEqual([null]);
    });
  });

  describe('draws its heading once it knows what the heading says', () => {
    /** Answers the list's request, which the server holds until the spec lets it go. */
    let answer: (response: TransportResponse) => void;
    const held = (): Promise<TransportResponse> =>
      new Promise((resolve) => {
        answer = resolve;
      });
    const twoShips: TransportResponse = {
      status: 200,
      body: [
        { id: 's-1', name: 'Kestrel' },
        { id: 's-2', name: 'Merlin' },
      ],
      headers: { 'total-count': '2' },
    };
    const container = (): HTMLElement =>
      (fixture.nativeElement as HTMLElement).querySelector('.impulse-resource-list-page-container') as HTMLElement;
    const title = (): string | undefined =>
      (fixture.nativeElement as HTMLElement).querySelector('h1.impulse-resource-list-title')?.textContent?.trim();
    /** What the list's stylesheet declares in the rules whose selector names every one of `names`. */
    const declares = (names: string[]): string => {
      const sheet = Array.from(document.querySelectorAll('style'))
        .map((style) => style.textContent ?? '')
        .join('\n');
      return Array.from(sheet.matchAll(/([^{}]+)\{([^{}]*)\}/g))
        .filter(([, selector]) => names.every((name) => selector.includes(name)))
        .map(([, , declarations]) => declarations)
        .join('\n');
    };
    /** The list as its page opens it, with its request out and not answered. */
    const open = async (options: Partial<ListViewConfigOptions>): Promise<void> => {
      await create(
        { primaryResource: ships, title: 'Ships', listColumns: [{ id: 'name' as FieldName }], ...options },
        [],
        held,
      );
      fixture.detectChanges();
      await TestBed.inject(ApplicationRef).whenStable();
      fixture.detectChanges();
      expect(transport.requests.length).toBe(1);
    };

    it('holds a title that carries the count of the rows until the first answer, and draws it once, with its count', async () => {
      await open({ showRowCount: true });

      // Nothing has been answered: the heading is not drawn, and it keeps its room.
      expect(container().classList.contains('impulse-resource-list-heading-held')).toBe(true);
      expect(declares(['.impulse-resource-list-heading-held', '.impulse-resource-list-header-container'])).toMatch(
        /visibility:\s*hidden/,
      );
      expect(declares(['.impulse-resource-list-heading-held', '.impulse-resource-list-search-container'])).toMatch(
        /visibility:\s*hidden/,
      );

      answer(twoShips);
      await settle();

      expect(container().classList.contains('impulse-resource-list-heading-held')).toBe(false);
      expect(title()).toBe('Ships (2)');
    });

    it('draws it without a count once the list is refused: a refusal is an answer too', async () => {
      await open({ showRowCount: true });
      expect(container().classList.contains('impulse-resource-list-heading-held')).toBe(true);

      answer({ status: 403, body: { message: 'the caller may not list ships' } });
      await settle();

      expect(fixture.componentInstance.store.pageStatus()).toBe('error');
      expect(container().classList.contains('impulse-resource-list-heading-held')).toBe(false);
      expect(title()).toBe('Ships');
    });

    it('draws a title that carries no count from the start: nothing of it waits for the rows', async () => {
      await open({ showRowCount: false });

      expect(container().classList.contains('impulse-resource-list-heading-held')).toBe(false);
      expect(title()).toBe('Ships');

      answer(twoShips);
      await settle();
      expect(title()).toBe('Ships');
    });

    it('keeps a heading a person has seen while the list is asked again', async () => {
      await open({ showRowCount: true });
      answer(twoShips);
      await settle();
      expect(title()).toBe('Ships (2)');

      // A sort asks for the rows again, and the answer is held.
      fixture.componentInstance.onSortChange([{ field: 'name', direction: 'desc' }]);
      fixture.detectChanges();
      await TestBed.inject(ApplicationRef).whenStable();
      fixture.detectChanges();

      expect(transport.requests.length).toBe(2);
      expect(fixture.componentInstance.store.pageStatus()).toBe('loading');
      expect(container().classList.contains('impulse-resource-list-heading-held')).toBe(false);
      expect(title()).toBe('Ships (2)');
    });
  });

  describe('asks the server for its total only where the page draws one', () => {
    // Three ships over two pages. The server answers a total only to a request that asks
    // for one, as it does: a count costs it a read of every row the filter admits.
    const firstUrl = (count: boolean): string => `/api/ships?columns=name%2Cid${count ? '&count=true' : ''}`;
    const secondUrl = '/api/ships?columns=name%2Cid&cursor=v4.local.two';
    const server = (request: TransportRequest): TransportResponse => {
      if (request.url === secondUrl) {
        return {
          status: 200,
          body: [{ id: 's-3', name: 'Vega' }],
          headers: { link: `<${firstUrl(false)}>; rel="prev"` },
        };
      }
      const counted = new URL(request.url, 'http://list.test').searchParams.get('count') === 'true';
      return {
        status: 200,
        body: [
          { id: 's-1', name: 'Kestrel' },
          { id: 's-2', name: 'Merlin' },
        ],
        headers: { ...(counted ? { 'total-count': '3' } : {}), link: `<${secondUrl}>; rel="next"` },
      };
    };
    const urls = (): string[] => transport.requests.map((request) => request.url);
    const title = (): string | undefined =>
      (fixture.nativeElement as HTMLElement).querySelector('h1.impulse-resource-list-title')?.textContent?.trim();
    const pager = (): string | undefined =>
      (fixture.nativeElement as HTMLElement).querySelector('.impulse-grid-pager .pager-rows')?.textContent?.trim();
    const open = async (options: Partial<ListViewConfigOptions>): Promise<void> => {
      await create(
        { primaryResource: ships, title: 'Ships', listColumns: [{ id: 'name' as FieldName }], ...options },
        [],
        server,
      );
      fixture.detectChanges();
      await settle();
    };
    const turn = async (direction: 'next' | 'prev'): Promise<void> => {
      fixture.componentInstance.onPageTurn(direction);
      await settle();
    };

    it("a page that draws no total asks for none, and pages forward and back by the server's cursor", async () => {
      await open({ showRowCount: false });

      expect(urls()).toEqual([firstUrl(false)]);
      expect(title()).toBe('Ships');
      expect(fixture.componentInstance.store.page().total).toBeUndefined();
      expect(pager()).toBe('1–2');

      await turn('next');
      expect(urls()).toEqual([firstUrl(false), secondUrl]);
      expect(fixture.componentInstance.store.page()).toMatchObject({ offset: 2, hasPrev: true, hasNext: false });
      expect(pager()).toBe('3–3');

      await turn('prev');
      expect(urls()).toEqual([firstUrl(false), secondUrl, firstUrl(false)]);
      expect(fixture.componentInstance.store.page()).toMatchObject({ offset: 0, hasPrev: false, hasNext: true });
      expect(pager()).toBe('1–2');
      expect(title()).toBe('Ships');
    });

    it('a page left at the default asks for the total and draws it, and keeps it while turning', async () => {
      await open({});

      expect(urls()).toEqual([firstUrl(true)]);
      expect(title()).toBe('Ships (3)');
      expect(pager()).toBe('1–2 of 3');

      await turn('next');
      expect(urls()).toEqual([firstUrl(true), secondUrl]);
      expect(pager()).toBe('3–3 of 3');
      expect(title()).toBe('Ships (3)');
    });

    it('a page that draws no total in its title asks for one while its search box says how many rows match', async () => {
      const matches = (): string | undefined =>
        (fixture.nativeElement as HTMLElement).querySelector('impulse-search-box mat-hint')?.textContent?.trim();
      await create(
        { primaryResource: clients, title: 'Clients', showRowCount: false, listColumns: [{ id: 'name' as FieldName }] },
        [],
        (request: TransportRequest): TransportResponse => {
          const counted = new URL(request.url, 'http://list.test').searchParams.get('count') === 'true';
          return {
            status: 200,
            body: [{ id: 'c-1', name: 'Meridian' }],
            headers: counted ? { 'total-count': '1' } : {},
          };
        },
      );
      fixture.detectChanges();
      await settle();
      const asked = (): (string | null)[] =>
        transport.requests.map((request) => new URL(request.url, 'http://list.test').searchParams.get('count'));
      expect(asked()).toEqual([null]);

      fixture.componentInstance.onSearchChange('merid');
      await settle();
      expect(asked()).toEqual([null, 'true']);
      expect(matches()).toBe('1 row matches');
      expect(title()).toBe('Clients');

      fixture.componentInstance.onSearchChange('');
      await settle();
      expect(asked()).toEqual([null, 'true', null]);
    });
  });

  describe('hands a yes-or-no value to the table as it is', () => {
    const fleet = [
      { id: 's-1', name: 'Kestrel', decommissioned: true, flagged: null },
      { id: 's-2', name: 'Heron', decommissioned: false, flagged: false },
    ];
    const cellsOf = (): HTMLElement[][] =>
      Array.from((fixture.nativeElement as HTMLElement).querySelectorAll<HTMLElement>('tr.impulse-row')).map((row) =>
        Array.from(row.querySelectorAll<HTMLElement>('td.data-col')),
      );

    it("so a yes is a check and a no is a dash, never the words, and a null is the column's empty value", async () => {
      await create(
        {
          primaryResource: ships,
          listColumns: [
            { id: 'name' as FieldName },
            { id: 'decommissioned' as FieldName },
            { id: 'flagged' as FieldName, emptyDataValue: 'Not set' },
          ],
        },
        fleet,
      );
      fixture.detectChanges();
      await settle();
      const rows = fixture.componentInstance.processedRowData();
      expect(rows.map((row) => row['decommissioned'])).toEqual([true, false]);
      expect(rows.map((row) => row['flagged'])).toEqual(['Not set', false]);

      const cells = cellsOf();
      expect(cells[0][1].querySelector('mat-icon.cell-yes')?.getAttribute('aria-label')).toBe('Yes');
      expect(cells[1][1].querySelector('.cell-no')?.getAttribute('aria-label')).toBe('No');
      expect(cells[0][2].textContent?.trim()).toBe('Not set');
      expect(cells[1][2].querySelector('.cell-no')?.getAttribute('aria-label')).toBe('No');
      const words = cells.flat().map((cell) => cell.textContent?.trim());
      expect(words).not.toContain('true');
      expect(words).not.toContain('false');
    });

    it('but writes it by the format of a column that configures one', async () => {
      await create(
        {
          primaryResource: ships,
          listColumns: [{ id: 'name' as FieldName }, { id: 'decommissioned' as FieldName, formatType: 'yyyy' }],
        },
        fleet,
      );
      fixture.detectChanges();
      await settle();
      // The configured format answers as it always has for a value that is no date: its
      // text for a yes, nothing for a no.
      expect(fixture.componentInstance.processedRowData().map((row) => row['decommissioned'])).toEqual([
        'true',
        undefined,
      ]);
      expect(
        cellsOf()
          .flat()
          .some((cell) => cell.querySelector('.cell-yes, .cell-no')),
      ).toBe(false);
    });
  });

  describe('hands a list drawn a line each to the table as a list', () => {
    it("writing each item as its text, and a role's name in words where the field holds one", async () => {
      await create(
        {
          primaryResource: ships,
          listColumns: [
            { id: 'name' as FieldName },
            { id: 'crewRoles' as FieldName, lines: true },
            { id: 'cargoBays' as FieldName, lines: true },
          ],
        },
        [{ id: 's-1', name: 'Kestrel', crewRoles: ['NightShiftLead', 'DockMaster'], cargoBays: [1, 2] }],
      );
      fixture.detectChanges();
      await settle();
      const [row] = fixture.componentInstance.processedRowData();
      // A role the metadata does not list is in words all the same.
      expect(row['crewRoles']).toEqual(['Night shift lead', 'Dock master']);
      expect(row['cargoBays']).toEqual(['1', '2']);
    });
  });

  it('hands the table a column marked not to wrap as one, and a column that keeps its words whole as one, and nothing for a column that says what a column does anyway', async () => {
    await create(
      {
        primaryResource: ships,
        listColumns: [
          { id: 'name' as FieldName },
          { id: 'limitStatus' as FieldName, wraps: false },
          { id: 'berthNote' as FieldName, wraps: true },
          { id: 'homePort' as FieldName, wholeWords: true },
        ],
      },
      [{ id: 's-1', name: 'Kestrel', limitStatus: 'ok', berthNote: 'Bay 4', homePort: 'Anvil' }],
    );
    fixture.detectChanges();
    await settle();

    expect(
      fixture.componentInstance
        .columns()
        .filter((col) => col.id !== 'view')
        .map((col) => [col.id, col.wraps, col.wholeWords]),
    ).toEqual([
      ['name', undefined, undefined],
      ['limitStatus', false, undefined],
      ['berthNote', undefined, undefined],
      ['homePort', undefined, true],
    ]);
  });

  describe("asks the list's own resource for the roles a role column's rows hold, when its filter menu opens", () => {
    const fleet = [{ id: 's-1', name: 'Kestrel', dutyRole: 'NightShiftLead' }];
    /** The roles the rows hold, the server's whole answer to a question: those the question does not name, sorted. */
    let held: string[];
    /** What the server answers a question with in place of a row, by the question's position. */
    let refuse: Record<number, TransportResponse>;
    let consoleError: ReturnType<typeof vi.spyOn>;

    const questions = (): URLSearchParams[] =>
      transport.requests
        .map((request) => new URL(request.url, 'http://test'))
        .filter((url) => url.pathname === '/api/ships' && url.searchParams.get('limit') === '1')
        .map((url) => url.searchParams);
    const notin = (question: URLSearchParams | undefined): string[] =>
      /dutyRole:notin:\(([^)]*)\)/.exec(question?.get('filter') ?? '')?.[1].split(',') ?? [];
    const server = (request: TransportRequest): TransportResponse => {
      const url = new URL(request.url, 'http://test');
      if (url.searchParams.get('limit') !== '1') {
        return { status: 200, body: fleet, headers: { 'total-count': String(fleet.length) } };
      }
      const asked = questions().length - 1;
      if (refuse[asked]) {
        return refuse[asked];
      }
      // The column asked for is the field the question is about.
      const field = url.searchParams.get('columns') ?? '';
      const filter = url.searchParams.get('filter') ?? '';
      const notIn = `${field}:notin:(`;
      const from = filter.indexOf(notIn);
      const known = from < 0 ? [] : filter.slice(from + notIn.length, filter.indexOf(')', from)).split(',');
      const next = held.filter((role) => !known.includes(role)).sort()[0];
      return { status: 200, body: next === undefined ? [] : [{ [field]: next }] };
    };
    /** Waits until the questions stop: each answer may ask the next. */
    const quiet = async (): Promise<void> => {
      let before = -1;
      while (before !== transport.requests.length) {
        before = transport.requests.length;
        for (let i = 0; i < 10; i++) {
          await new Promise((resolve) => setTimeout(resolve, 0));
        }
      }
      fixture.detectChanges();
    };
    const grid = (): AppGridComponent =>
      fixture.debugElement.query(By.directive(AppGridComponent)).componentInstance as AppGridComponent;
    const picks = (column = 'dutyRole'): string[] =>
      (grid().filterChoices()[column] ?? []).map((choice) => choice.label);
    /** Opens a column's filter menu by its button, waits for the questions, and closes it. */
    const openMenuOf = async (header: string): Promise<void> => {
      const heading = Array.from((fixture.nativeElement as HTMLElement).querySelectorAll('th.data-col')).find(
        (th) => th.querySelector('.col-header')?.textContent?.trim() === header,
      );
      const trigger = heading?.querySelector<HTMLButtonElement>('button.filter-trigger');
      if (!trigger) {
        throw new Error(`no filter button on the column ${header}`);
      }
      trigger.click();
      await quiet();
      document.body.querySelector<HTMLElement>('.cdk-overlay-backdrop')?.click();
      await quiet();
    };
    /** Opens the duty role column's filter menu. */
    const openDutyRoleMenu = async (): Promise<void> => {
      await openMenuOf('Duty Role');
    };
    const open = async (options: Partial<ListViewConfigOptions> = {}): Promise<void> => {
      await create(
        {
          primaryResource: ships,
          listColumns: [{ id: 'name' as FieldName }, { id: 'dutyRole' as FieldName }],
          ...options,
        },
        fleet,
        server,
      );
      fixture.detectChanges();
      await settle();
    };

    beforeEach(() => {
      held = ['ArchiveKeeper', 'DockMaster', 'NightShiftLead', 'Reader'];
      refuse = {};
      consoleError = vi.spyOn(console, 'error').mockImplementation(() => undefined);
    });

    afterEach(() => {
      consoleError.mockRestore();
    });

    it("asks with the metadata's roles left out, sorted by the field, one row and the one column, under the page's own filter alone", async () => {
      await create(
        {
          primaryResource: ships,
          listColumns: [{ id: 'name' as FieldName }, { id: 'dutyRole' as FieldName }, { id: 'clientId' as FieldName }],
          filter: () => 'registry:eq:Civil',
        },
        fleet,
        server,
      );
      // A child list's parent key comes in as the list's filter.
      fixture.componentRef.setInput('filter', 'homePort:eq:Anvil');
      fixture.detectChanges();
      await settle();
      // The person's own filter and search text narrow the page, not the question.
      fixture.componentInstance.onFilterChange([{ field: 'clientId', operator: 'eq', value: 'c-1' }]);
      fixture.componentInstance.onSearchChange('kestrel');
      await settle();
      const rows = fixture.componentInstance.store.page().rows;

      await openDutyRoleMenu();

      const first = questions()[0];
      expect(first.get('filter')).toBe(
        '((homePort:eq:Anvil),(registry:eq:Civil)),(dutyRole:notin:(NightShiftLead,Reader))',
      );
      expect(first.get('sort')).toBe('dutyRole:asc');
      expect(first.get('columns')).toBe('dutyRole');
      expect(first.has('count')).toBe(false);
      // Each answered role joins the picks, in words, and the next question names it among the known.
      expect(questions().map(notin)).toEqual([
        ['NightShiftLead', 'Reader'],
        ['NightShiftLead', 'Reader', 'ArchiveKeeper'],
        ['NightShiftLead', 'Reader', 'ArchiveKeeper', 'DockMaster'],
      ]);
      expect(picks()).toEqual(['Night shift lead', 'Reader', 'Archive keeper', 'Dock master']);
      // The table's rows are the page's still.
      expect(fixture.componentInstance.store.page().rows).toBe(rows);
    });

    it('asks first for a cell that holds a role where the metadata lists none, then names the role answered', async () => {
      await open({ listColumns: [{ id: 'name' as FieldName }, { id: 'watchRole' as FieldName }] });

      await openMenuOf('Watch Role');

      // An empty cell sorts first, and is never the answer: the first question asks for a value.
      expect(questions().map((question) => question.get('filter'))).toEqual([
        'watchRole:isnotnull',
        'watchRole:notin:(ArchiveKeeper)',
        'watchRole:notin:(ArchiveKeeper,DockMaster)',
        'watchRole:notin:(ArchiveKeeper,DockMaster,NightShiftLead)',
        'watchRole:notin:(ArchiveKeeper,DockMaster,NightShiftLead,Reader)',
      ]);
      expect(picks('watchRole')).toEqual(['Archive keeper', 'Dock master', 'Night shift lead', 'Reader']);
    });

    it('stops at a refusal, writing it to the console, and keeps the picks it had', async () => {
      refuse = { 1: { status: 403, body: { message: 'forbidden' } } };
      await open();

      await openDutyRoleMenu();

      expect(questions().length).toBe(2);
      expect(picks()).toEqual(['Night shift lead', 'Reader', 'Archive keeper']);
      expect(consoleError).toHaveBeenCalledTimes(1);
    });

    it('stops at a row that carries no role in the field', async () => {
      refuse = { 0: { status: 200, body: [{}] } };
      await open();

      await openDutyRoleMenu();

      expect(questions().length).toBe(1);
      expect(picks()).toEqual(['Night shift lead', 'Reader']);
    });

    it('finds fifty roles at most: the fifty-first is not asked for', async () => {
      held = Array.from({ length: 60 }, (_, i) => `Role${String(i).padStart(2, '0')}`);
      await open();

      await openDutyRoleMenu();

      expect(questions().length).toBe(50);
      expect(picks().length).toBe(52);

      // A second opening has nothing left to look for.
      await openDutyRoleMenu();
      expect(questions().length).toBe(50);
    });

    it('asks once more at a second opening, from what was found', async () => {
      await open();
      await openDutyRoleMenu();
      expect(questions().length).toBe(3);

      // A role made since.
      held = [...held, 'Quartermaster'];
      await openDutyRoleMenu();

      expect(questions().slice(3).map(notin)).toEqual([
        ['NightShiftLead', 'Reader', 'ArchiveKeeper', 'DockMaster'],
        ['NightShiftLead', 'Reader', 'ArchiveKeeper', 'DockMaster', 'Quartermaster'],
      ]);
      expect(picks()).toEqual(['Night shift lead', 'Reader', 'Archive keeper', 'Dock master', 'Quartermaster']);
    });

    it('asks nothing for a column whose field holds no role, a list of roles, or a role the server does not filter by', async () => {
      await open({
        listColumns: [
          { id: 'name' as FieldName },
          { id: 'crewRoles' as FieldName },
          { id: 'reliefRole' as FieldName },
          { id: 'clientId' as FieldName },
        ],
      });

      for (const column of ['name', 'crewRoles', 'reliefRole', 'clientId']) {
        fixture.componentInstance.onFilterMenuOpened(column);
      }
      await quiet();

      expect(questions()).toEqual([]);
    });

    it('asks nothing for a role column that opts out of its filter control', async () => {
      await open({ listColumns: [{ id: 'name' as FieldName }, { id: 'dutyRole' as FieldName, filterable: false }] });

      fixture.componentInstance.onFilterMenuOpened('dutyRole');
      await quiet();

      expect(questions()).toEqual([]);
    });
  });

  describe('reads a page of its rows in one request', () => {
    // A page's rows carry the ids of rows elsewhere: a squadron's, whose name the page
    // carries beside it, and a client's, with no name beside it. The list asks for the
    // page and for nothing more, when it opens and when it asks again: each cell is drawn
    // from the page's own row.
    const cases: {
      name: string;
      resource: Resource;
      columns: ColumnConfig[];
      rows: Record<string, unknown>[];
      request: string;
      want: (string | undefined)[][];
    }[] = [
      {
        name: 'a column on an id whose row has a name draws the name the page carries',
        resource: patrols,
        columns: [{ id: 'name' as FieldName }, { id: 'squadronId' as FieldName }],
        rows: [
          { id: 'p-1', name: 'Dawn', squadronId: 'q-1', squadronName: 'Hammer' },
          { id: 'p-2', name: 'Dusk', squadronId: 'q-2', squadronName: 'Anvil' },
        ],
        request: 'GET /api/patrols?columns=name%2CsquadronId%2CsquadronName%2Cid&count=true',
        want: [
          ['Dawn', 'Hammer'],
          ['Dusk', 'Anvil'],
        ],
      },
      {
        name: 'a column on an id with no name beside it draws the id the page carries',
        resource: ships,
        columns: [{ id: 'name' as FieldName }, { id: 'clientId' as FieldName, header: 'Client' }],
        rows: [
          { id: 's-1', name: 'Kestrel', clientId: 'c-1' },
          { id: 's-2', name: 'Vega', clientId: 'c-2' },
        ],
        request: 'GET /api/ships?columns=name%2CclientId%2Cid&count=true',
        want: [
          ['Kestrel', 'c-1'],
          ['Vega', 'c-2'],
        ],
      },
    ];

    // A few more rounds after the page lands, so a request that follows it has every chance to show.
    const rounds = async (): Promise<void> => {
      await settle();
      for (let i = 0; i < 20; i++) {
        await new Promise((resolve) => setTimeout(resolve, 0));
        fixture.detectChanges();
      }
    };

    for (const tt of cases) {
      it(tt.name, async () => {
        await create({ primaryResource: tt.resource, listColumns: tt.columns }, tt.rows);
        fixture.detectChanges();
        await rounds();
        expect(transport.requests.map((request) => `${request.method} ${request.url}`)).toEqual([tt.request]);
        const cells = Array.from((fixture.nativeElement as HTMLElement).querySelectorAll('tr.impulse-row')).map((row) =>
          Array.from(row.querySelectorAll('td.data-col')).map((td) => td.textContent?.trim()),
        );
        expect(cells).toEqual(tt.want);

        fixture.componentInstance.reloadListData();
        await rounds();
        expect(transport.requests.map((request) => `${request.method} ${request.url}`)).toEqual([
          tt.request,
          tt.request,
        ]);
      });
    }
  });

  describe('says in its own words that the list itself could not be read', () => {
    /**
     * What was written to the console, as a console prints it: each line's words with every
     * name where the words keep its place (%s), and the server's own message of the error
     * written after them.
     */
    const written = (log: { mock: { calls: unknown[][] } }): string[] =>
      log.mock.calls.map(([words, ...values]) => {
        const error = values.pop();
        const line = values.reduce<string>((text, value) => text.replace('%s', () => String(value)), String(words));
        return `${line} ${error instanceof Error ? error.message : ''}`;
      });

    let consoleError: ReturnType<typeof vi.spyOn>;

    beforeEach(() => {
      consoleError = vi.spyOn(console, 'error').mockImplementation(() => undefined);
    });

    afterEach(() => {
      consoleError.mockRestore();
    });

    const cases: { name: string; answer: TransportResponse; want: string }[] = [
      {
        name: 'a list the person may not see',
        answer: {
          status: 403,
          body: {
            message: 'scope (global), user (3f2a9c1e-7b64-4d1a-9e0c-5a8d2b7f6c13) does not have (List) on [Ships]',
          },
        },
        want: 'You do not have permission to see this list.',
      },
      {
        name: 'a list asked for in a way the server would not serve',
        answer: { status: 400, body: { message: 'filter: unknown field "ownerId" in clause "ownerId:eq:9"' } },
        want: 'This list could not be loaded the way it was asked for. Try changing its filters or how it is sorted.',
      },
      {
        name: 'a list the server could not serve',
        answer: {
          status: 500,
          body: { message: 'spanner: code = "Unavailable", desc = "the session pool is closed"' },
        },
        want: 'This list could not be loaded.',
      },
    ];

    for (const tt of cases) {
      it(tt.name, async () => {
        await create({ primaryResource: ships, listColumns: [{ id: 'name' as FieldName }] }, [], () => tt.answer);
        fixture.detectChanges();
        await settle();
        const element = fixture.nativeElement as HTMLElement;
        expect(element.querySelector('tr.no-records-row .impulse-grid-across')?.textContent?.trim()).toBe(tt.want);
        expect(element.textContent).not.toMatch(
          /scope \(|user \(|3f2a9c1e|does not have|\[Ships\]|ownerId|spanner|session pool/,
        );
        expect(written(consoleError)).toEqual([
          `Ships: the list could not be loaded: ${(tt.answer.body as { message: string }).message}`,
        ]);
      });
    }
  });

  describe('names a tenant in a column over its key', () => {
    // The page lists rows that carry a tenant's key (a role and the tenant it is held in) on
    // a list that carries no name beside the key. The person holds a role in one of the
    // tenants, which their own list of tenants names: that row says the name, in the words
    // the page gives it. The page's own words stand for the rest, and no cell ever shows the
    // key, which is an id nobody reads.
    const rows = [
      { id: 's-1', name: 'Kestrel', clientId: 'a1111111-1111-4111-8111-111111111111' },
      { id: 's-2', name: 'Vega', clientId: 'b2222222-2222-4222-8222-222222222222' },
      { id: 's-3', name: 'Dishner', clientId: '' },
    ];

    it("on a list that carries no name beside the key, a plain column over it says the person's own name for a tenant or the page's words, asks for the key alone, and offers neither sort nor filter", async () => {
      const worded: ColumnConfig = {
        id: 'clientId' as FieldName,
        header: 'Held in',
        tenantKey: true,
        said: (name: string) => `Sector ${name}`,
        fallback: (row: Record<string, unknown>) =>
          row['clientId'] ? 'A sector you cannot see' : 'The whole application',
      };
      await create({ primaryResource: ships, listColumns: [{ id: 'name' as FieldName }, worded] }, rows, (request) => {
        const path = request.url.split('?')[0];
        if (path === '/api/clients') {
          throw new Error('the column reads no record: nothing asks for the tenants');
        }
        if (path === '/api/user-domains') {
          return { status: 200, body: [{ domain: 'a1111111-1111-4111-8111-111111111111', name: 'Anvil' }] };
        }
        return { status: 200, body: rows, headers: { 'total-count': String(rows.length) } };
      });
      await TestBed.inject<ClientBase>(RESOURCE_CLIENT).permissions.loadDomains();
      fixture.detectChanges();
      await settle();
      const element = fixture.nativeElement as HTMLElement;

      // The ships' metadata carries no name beside the client's key: the list asks for the
      // key and nothing else.
      expect(
        transport.requests
          .filter((request) => request.url.split('?')[0] === '/api/ships')
          .map((request) => new URL(request.url, 'http://list.test').searchParams.get('columns')),
      ).toEqual(['name,clientId,id']);
      const cells = Array.from(element.querySelectorAll('tr.impulse-row')).map((row) =>
        Array.from(row.querySelectorAll('td.data-col')).map((td) => td.textContent?.trim()),
      );
      expect(cells).toEqual([
        ['Kestrel', 'Sector Anvil'],
        ['Vega', 'A sector you cannot see'],
        ['Dishner', 'The whole application'],
      ]);
      expect(element.textContent).not.toMatch(/[0-9a-f]{8}-[0-9a-f]{4}/);
      // The cells do not say the stored key, so the server's sort and filter by it are not
      // offered, though the field is indexed and filtered.
      const headings = Array.from(element.querySelectorAll('th.data-col'))
        .filter((th) => th.querySelector('.col-header'))
        .map(
          (th) =>
            `${th.querySelector('.col-header')?.textContent?.trim()}: ${th.querySelector('button.header-label') ? 'a button' : 'words'}, ${th.querySelector('button.filter-trigger') ? 'filter' : 'none'}`,
        );
      expect(headings).toEqual(['Name: a button, none', 'Held in: words, none']);
    });
  });

  describe('renders an icon column from the declared map', () => {
    it('requests the fields its sentences name, resolves the icon and the words with the display row, and draws the icon as an image', async () => {
      const rows = [
        { id: 's-1', name: 'Kestrel', limitStatus: 'grandfathered', activeLearners: 4, partnerLimit: 2 },
        { id: 's-2', name: 'Vega', limitStatus: 'ok', activeLearners: 1, partnerLimit: 2 },
        { id: 's-3', name: 'Dishner', limitStatus: null, activeLearners: 0, partnerLimit: 2 },
      ];
      await create(
        {
          primaryResource: ships,
          listColumns: [
            { id: 'name' as FieldName },
            {
              id: 'limitStatus' as FieldName,
              header: 'Limit',
              iconConfig: {
                icons: { grandfathered: 'warning' },
                tooltips: {
                  grandfathered:
                    'Grandfathered: {name} has {activeLearners} active learners. The partner limit is {partnerLimit}.',
                },
                empty: { icon: 'help_outline', tooltip: 'No limit recorded for {name}' },
              },
            },
          ],
        },
        rows,
      );
      fixture.detectChanges();
      await settle();
      const url = new URL(transport.requests[0].url, 'http://ships.test');
      expect(url.searchParams.get('columns')?.split(',').sort()).toEqual([
        'activeLearners',
        'id',
        'limitStatus',
        'name',
        'partnerLimit',
      ]);
      const processed = fixture.componentInstance.processedRowData();
      expect(processed.map((row) => [row['limitStatus'], row[iconCellKey('limitStatus')]])).toEqual([
        ['Grandfathered: Kestrel has 4 active learners. The partner limit is 2.', 'warning'],
        ['ok', null],
        ['No limit recorded for Dishner', 'help_outline'],
      ]);
      const element = fixture.nativeElement as HTMLElement;
      const cells = Array.from(element.querySelectorAll<HTMLElement>('tr.impulse-row td.icon-col'));
      expect(
        cells.map((cell) => cell.querySelector('mat-icon')?.textContent?.trim() ?? cell.textContent?.trim()),
      ).toEqual(['warning', 'ok', 'help_outline']);
      expect(cells[0].querySelector('mat-icon')?.getAttribute('aria-label')).toBe(
        'Grandfathered: Kestrel has 4 active learners. The partner limit is 2.',
      );
      // the sentences' fields ride the request and the row, not the table
      expect(Array.from(element.querySelectorAll('th .col-header')).map((h) => h.textContent?.trim())).toEqual([
        'Name',
        'Limit',
      ]);
    });
  });

  describe('draws the search box over a resource with search fields', () => {
    const box = (): HTMLInputElement | null =>
      (fixture.nativeElement as HTMLElement).querySelector('impulse-search-box input');
    const listRequests = (): string[] => transport.requests.map((request) => `${request.method} ${request.url}`);

    it('names the fields it searches, posts a box that reaches a PII field, and clears back to the plain page', async () => {
      await create({
        primaryResource: clients,
        listColumns: [{ id: 'name' as FieldName }, { id: 'contactEmail' as FieldName, header: 'Email' }],
      });
      fixture.detectChanges();
      await settle();
      const component = fixture.componentInstance;
      expect(box()?.placeholder).toBe('Search Name, Email, Client Contact Display Name');
      expect(component.searches()).toEqual({
        name: ['contains', 'startswith', 'endswith'],
        contactEmail: ['contains'],
      });
      expect(listRequests()).toEqual(['GET /api/clients?columns=name%2CcontactEmail%2Cid&count=true']);

      component.onSearchChange('nguyen 1987');
      await settle();
      expect(listRequests().at(-1)).toBe('POST /api/clients?columns=name%2CcontactEmail%2Cid&count=true');
      expect(transport.requests.at(-1)?.body).toEqual({ filter: '*:search:"nguyen 1987"' });
      expect(component.boxActive()).toBe(true);

      // A companion filter rides beside the box, and goes when the box is cleared.
      component.onFilterChange([{ field: 'contactEmail', operator: 'eq', value: 'x@example.test' }]);
      await settle();
      expect(transport.requests.at(-1)?.body).toEqual({
        filter: '(contactEmail:eq:x@example.test),*:search:"nguyen 1987"',
      });
      component.onSearchChange('');
      await settle();
      expect(component.store.columnFilters()).toEqual([]);
      expect(listRequests().at(-1)).toBe('GET /api/clients?columns=name%2CcontactEmail%2Cid&count=true');
    });

    it('a listed match on a companion column stands alone, quoted where it needs to be; one on a PII column is posted', async () => {
      await create({
        primaryResource: clients,
        listColumns: [{ id: 'name' as FieldName }, { id: 'notes' as FieldName }, { id: 'contactEmail' as FieldName }],
      });
      fixture.detectChanges();
      await settle();
      const component = fixture.componentInstance;
      component.onFilterChange([{ field: 'notes', operator: 'contains', value: 'survey, office' }]);
      await settle();
      expect(component.store.columnFilters().map((f) => f.field)).toEqual(['notes']);
      expect(listRequests().at(-1)).toBe(
        'GET /api/clients?filter=notes%3Acontains%3A%22survey%2C+office%22&columns=name%2Cnotes%2CcontactEmail%2Cid&count=true',
      );
      component.onFilterChange([{ field: 'contactEmail', operator: 'contains', value: 'example' }]);
      await settle();
      expect(listRequests().at(-1)).toBe('POST /api/clients?columns=name%2Cnotes%2CcontactEmail%2Cid&count=true');
      expect(transport.requests.at(-1)?.body).toEqual({ filter: 'contactEmail:contains:example' });
    });

    it('under a digest denying the PII field and the branch, searches the rest in the URL and says what it leaves out', async () => {
      // List granted on the clients' name alone, and on the contacts' id alone: the box
      // searches the name, says the email and the contact's name are not searched, and
      // travels in the URL, since nothing it reaches is PII.
      const digest: PermissionDigest = {
        [clients]: { List: 'granted' },
        [`${clients}.id`]: { List: 'granted' },
        [`${clients}.name`]: { List: 'granted' },
        [contacts]: { List: 'granted' },
        [`${contacts}.id`]: { List: 'granted' },
      };
      const config = listViewConfig({
        elements: [],
        primaryResource: clients,
        listColumns: [{ id: 'name' as FieldName }],
      });
      transport = scriptedTransport((request: TransportRequest): TransportResponse =>
        request.url.startsWith('/api/permission-digest')
          ? { status: 200, body: digest }
          : { status: 200, body: [], headers: { 'total-count': '0' } },
      );
      await TestBed.configureTestingModule({
        imports: [ResourceListComponent],
        providers: [
          provideResourceTesting({
            transport,
            client: (t) => createClient(descriptor, { baseUrl: '/api', transport: t }),
          }),
          { provide: RESOURCE_META, useValue: (resource: Resource): ResourceMeta => metas[resource] },
          {
            provide: ActivatedRoute,
            useValue: {
              snapshot: { data: { config: rootConfig({ parentConfig: config }) }, params: {}, queryParams: {} },
            },
          },
        ],
      }).compileComponents();
      await TestBed.inject<ClientBase>(RESOURCE_CLIENT).permissions.loadDigest();
      fixture = TestBed.createComponent(ResourceListComponent);
      fixture.componentRef.setInput('compoundResourceComponent', CompoundResourceComponent);
      fixture.componentRef.setInput('resourceConfig', config);
      fixture.detectChanges();
      await settle();
      const component = fixture.componentInstance;
      expect(component.searchFields()).toEqual(['name']);
      expect(box()?.placeholder).toBe('Search Name');
      expect(component.searchHint()).toBe('Not searched for your role: Contact Email, Client Contact Display Name');
      component.onSearchChange('merid');
      await settle();
      expect(listRequests().at(-1)).toBe(
        'GET /api/clients?filter=*%3Asearch%3A%22merid%22&columns=name%2Cid&count=true',
      );
    });

    it('drops a branch whose child resource the caller holds no List on at all', async () => {
      // List on the clients' name alone, and nothing on ClientContacts: the branch drops
      // with the PII fields, and the hint names all three.
      const digest: PermissionDigest = {
        [clients]: { List: 'granted' },
        [`${clients}.id`]: { List: 'granted' },
        [`${clients}.name`]: { List: 'granted' },
      };
      const config = listViewConfig({
        elements: [],
        primaryResource: clients,
        listColumns: [{ id: 'name' as FieldName }],
      });
      transport = scriptedTransport((request: TransportRequest): TransportResponse =>
        request.url.startsWith('/api/permission-digest')
          ? { status: 200, body: digest }
          : { status: 200, body: [], headers: { 'total-count': '0' } },
      );
      await TestBed.configureTestingModule({
        imports: [ResourceListComponent],
        providers: [
          provideResourceTesting({
            transport,
            client: (t) => createClient(descriptor, { baseUrl: '/api', transport: t }),
          }),
          { provide: RESOURCE_META, useValue: (resource: Resource): ResourceMeta => metas[resource] },
          {
            provide: ActivatedRoute,
            useValue: {
              snapshot: { data: { config: rootConfig({ parentConfig: config }) }, params: {}, queryParams: {} },
            },
          },
        ],
      }).compileComponents();
      await TestBed.inject<ClientBase>(RESOURCE_CLIENT).permissions.loadDigest();
      fixture = TestBed.createComponent(ResourceListComponent);
      fixture.componentRef.setInput('compoundResourceComponent', CompoundResourceComponent);
      fixture.componentRef.setInput('resourceConfig', config);
      fixture.detectChanges();
      await settle();
      expect(fixture.componentInstance.searchFields()).toEqual(['name']);
      expect(fixture.componentInstance.searchHint()).toBe(
        'Not searched for your role: Contact Email, Client Contact Display Name',
      );
    });

    describe('over a computed resource, offers no box the server would refuse', () => {
      // The server searches a computed resource over its real values, so it refuses the
      // whole search unless the caller holds every searched field with no condition left
      // once the request is checked, or under the list's own condition: a field the digest
      // does not list, or lists as conditional (not always seen), withholds the box. A field
      // listed as conditionalOnTime keeps it: the server settles that grant from the time of
      // the request. So does one listed as conditionalWithResource: the server reads it only
      // on the rows it shows.
      const refused = (): string | undefined =>
        (fixture.nativeElement as HTMLElement)
          .querySelector('.impulse-resource-list-search-refused')
          ?.textContent?.trim();
      const listing = (
        name: 'granted' | 'conditional' | 'conditionalOnTime' | 'conditionalWithResource' | 'absent',
      ): PermissionDigest => ({
        [clients]: { List: 'granted' },
        [`${clients}.id`]: { List: 'granted' },
        ...(name === 'absent' ? {} : { [`${clients}.name`]: { List: name } }),
        [`${clients}.contactEmail`]: { List: 'granted' },
        [`${clients}.notes`]: { List: 'granted' },
        [contacts]: { List: 'granted' },
        [`${contacts}.id`]: { List: 'granted' },
        [`${contacts}.displayName`]: { List: 'granted' },
      });
      const createUnder = async (digest: PermissionDigest, computedClients: boolean): Promise<void> => {
        const config = listViewConfig({
          elements: [],
          primaryResource: clients,
          listColumns: [{ id: 'name' as FieldName }],
        });
        transport = scriptedTransport((request: TransportRequest): TransportResponse =>
          request.url.startsWith('/api/permission-digest')
            ? { status: 200, body: digest }
            : { status: 200, body: [], headers: { 'total-count': '0' } },
        );
        await TestBed.configureTestingModule({
          imports: [ResourceListComponent],
          providers: [
            provideResourceTesting({
              transport,
              client: (t) => createClient(descriptor, { baseUrl: '/api', transport: t }),
            }),
            {
              provide: RESOURCE_META,
              useValue: (resource: Resource): ResourceMeta =>
                computedClients && resource === clients ? { ...metas[clients], computed: true } : metas[resource],
            },
            {
              provide: ActivatedRoute,
              useValue: {
                snapshot: { data: { config: rootConfig({ parentConfig: config }) }, params: {}, queryParams: {} },
              },
            },
          ],
        }).compileComponents();
        await TestBed.inject<ClientBase>(RESOURCE_CLIENT).permissions.loadDigest();
        fixture = TestBed.createComponent(ResourceListComponent);
        fixture.componentRef.setInput('compoundResourceComponent', CompoundResourceComponent);
        fixture.componentRef.setInput('resourceConfig', config);
        fixture.detectChanges();
        await settle();
      };

      it('a searched field the digest does not list: no box, and the page says which field', async () => {
        await createUnder(listing('absent'), true);
        expect(box()).toBeNull();
        expect(fixture.componentInstance.searchFields()).toEqual([]);
        expect(refused()).toBe('You cannot search this list: your role does not see Name.');
      });

      it('a searched field listed as conditional: no box, and the page says the role does not always see it', async () => {
        await createUnder(listing('conditional'), true);
        expect(box()).toBeNull();
        expect(fixture.componentInstance.searchFields()).toEqual([]);
        expect(refused()).toBe('You cannot search this list: your role does not always see Name.');
      });

      it('a searched field listed as conditionalOnTime: the box, and no sentence', async () => {
        await createUnder(listing('conditionalOnTime'), true);
        expect(box()).not.toBeNull();
        expect(refused()).toBeUndefined();
      });

      it('a searched field listed as conditionalWithResource: the box, and no sentence', async () => {
        await createUnder(listing('conditionalWithResource'), true);
        expect(box()).not.toBeNull();
        expect(refused()).toBeUndefined();
      });

      it('every searched field listed with no condition: the box, and no sentence', async () => {
        await createUnder(listing('granted'), true);
        expect(box()).not.toBeNull();
        expect(refused()).toBeUndefined();
      });

      it('a table with a searched field the digest does not list draws the box as before', async () => {
        await createUnder(listing('absent'), false);
        expect(box()).not.toBeNull();
        expect(refused()).toBeUndefined();
      });

      it('a table with a searched field listed as conditional draws the box as before', async () => {
        await createUnder(listing('conditional'), false);
        expect(box()).not.toBeNull();
        expect(refused()).toBeUndefined();
      });
    });

    it('draws no box over a resource without search fields', async () => {
      await create({ primaryResource: ships, listColumns: [{ id: 'name' as FieldName }] });
      fixture.detectChanges();
      await settle();
      expect(box()).toBeNull();
    });

    it('draws no box when the page hides it', async () => {
      await create({ primaryResource: clients, listColumns: [{ id: 'name' as FieldName }], showSearchBox: false });
      fixture.detectChanges();
      await settle();
      expect(box()).toBeNull();
    });
  });

  describe('refuses a column over a write-only field', () => {
    it('naming the resource and the field, before anything is requested', async () => {
      await create({
        primaryResource: calls,
        listColumns: [{ id: 'summary' as FieldName }, { id: 'transcript' as FieldName }],
      });
      expect(() => fixture.detectChanges()).toThrow(
        /^DistressCalls: listColumns names transcript, which is write-only: a list never returns it$/,
      );
      expect(transport.requests).toEqual([]);
    });
  });

  describe('over a keyed resource', () => {
    it('lets a page size and a row expansion through, and identifies rows by their key', async () => {
      await create({
        primaryResource: ships,
        listColumns: [{ id: 'name' as FieldName }],
        pageSize: 10,
        enableRowExpansion: true,
      });
      expect(() => fixture.detectChanges()).not.toThrow();
      const component = fixture.componentInstance;
      expect(component.keyless()).toBe(false);
      expect(component.expansionKey()).toBe('id');
      const key = component.rowKey();
      expect(key).toBeDefined();
      expect(key?.({ id: 's-1', name: 'Kestrel' }, 0)).toBe(JSON.stringify(['s-1']));
      expect(key?.({ id: 's-2', name: 'Kestrel' }, 1)).not.toBe(key?.({ id: 's-1', name: 'Kestrel' }, 0));
    });
  });

  describe('asks before a row leaves the list', () => {
    /**
     * Opens the confirmation for a row with the dialog answering as told, and says what
     * was asked and what was deleted. The dialog is handed the delete and runs it from
     * its Delete button alone, so the stand-in runs it when the answer is true.
     */
    const ask = (row: RecordData, answer: boolean | undefined): { question: string; deleted: unknown[] } => {
      const component = fixture.componentInstance;
      const opened: { component: unknown; data: DeleteConfirmation }[] = [];
      component.dialog.open = ((opening: unknown, config: { data: DeleteConfirmation }) => {
        opened.push({ component: opening, data: config.data });
        if (answer === true) {
          void config.data.delete?.();
        }

        return {};
      }) as unknown as typeof component.dialog.open;
      const deleted: unknown[] = [];
      component.deleteRow = (gone): Promise<undefined> => {
        deleted.push(gone);

        return Promise.resolve(undefined);
      };

      component.confirmDeleteRow(row);

      expect(opened.map((o) => o.component)).toEqual([DeleteResourceConfirmationModalComponent]);
      expect(opened[0].data.delete, 'the dialog is not handed the delete').toBeTypeOf('function');

      return { question: deleteQuestion(opened[0].data), deleted };
    };
    const kestrel = { id: 's-1', name: 'Kestrel' };

    it('by the list it is in, and deletes it once the person says so', async () => {
      await create({ primaryResource: ships, title: 'Ships', listColumns: [{ id: 'name' as FieldName }] });
      fixture.detectChanges();

      const asked = ask(kestrel, true);

      expect(asked.question).toBe('Delete this row from Ships?');
      expect(asked.deleted).toEqual([kestrel]);
    });

    it("by the row's own name where the page reads one off the row", async () => {
      await create({
        primaryResource: ships,
        title: 'Ships',
        listColumns: [{ id: 'name' as FieldName }],
        rowTitle: (row) => String(row['name']),
      });
      fixture.detectChanges();

      expect(ask(kestrel, true).question).toBe('Delete Kestrel from Ships?');
    });

    it("by the word the resource's rows go by where its metadata carries one", async () => {
      await create({ primaryResource: calls, title: 'Distress calls', listColumns: [{ id: 'summary' as FieldName }] });
      fixture.detectChanges();

      expect(ask({ id: 'c-1', summary: 'Mayday' }, true).question).toBe('Delete this distress call?');
    });

    it('and deletes nothing when the person cancels or closes the dialog', async () => {
      await create({ primaryResource: ships, title: 'Ships', listColumns: [{ id: 'name' as FieldName }] });
      fixture.detectChanges();

      expect(ask(kestrel, false).deleted).toEqual([]);
      expect(ask(kestrel, undefined).deleted).toEqual([]);
    });

    it('and says the delete takes everything under the row once the dialog says so', async () => {
      await create({ primaryResource: ships, title: 'Ships', listColumns: [{ id: 'name' as FieldName }] });
      fixture.detectChanges();
      const component = fixture.componentInstance;
      let handed: DeleteConfirmation | undefined;
      component.dialog.open = ((_: unknown, config: { data: DeleteConfirmation }) => {
        handed = config.data;

        return {};
      }) as unknown as typeof component.dialog.open;
      const sent: unknown[] = [];
      component.store.apply = ((operations: unknown[]) => {
        sent.push(...(JSON.parse(JSON.stringify(operations)) as unknown[]));

        return Promise.resolve({});
      }) as unknown as typeof component.store.apply;
      component.store.reloadPage = (): void => undefined;

      component.confirmDeleteRow(kestrel);
      await handed?.delete?.();
      await handed?.delete?.({ everythingUnder: true });

      expect(sent).toEqual([
        { op: 'remove', path: '/s-1' },
        { op: 'remove', path: '/s-1', value: { everythingUnder: true } },
      ]);
    });

    /** Opens the confirmation for a row and says what the dialog was handed. */
    const handedFor = (row: RecordData): DeleteConfirmation | undefined => {
      const component = fixture.componentInstance;
      let handed: DeleteConfirmation | undefined;
      component.dialog.open = ((_: unknown, config: { data: DeleteConfirmation }) => {
        handed = config.data;

        return {};
      }) as unknown as typeof component.dialog.open;

      component.confirmDeleteRow(row);

      return handed;
    };

    it('and hands the dialog the text to type that the config answers for the row', async () => {
      await create({
        primaryResource: ships,
        title: 'Ships',
        listColumns: [{ id: 'name' as FieldName }],
        deleteTyped: (row) => String(row['name']),
      });
      fixture.detectChanges();

      expect(handedFor(kestrel)?.typed).toBe('Kestrel');
    });

    it('and hands the dialog no text to type where the config sets none', async () => {
      await create({ primaryResource: ships, title: 'Ships', listColumns: [{ id: 'name' as FieldName }] });
      fixture.detectChanges();

      const handed = handedFor(kestrel);

      expect(handed).toBeDefined();
      expect(handed?.typed).toBeUndefined();
    });
  });

  describe("names its row by the word the resource's rows go by", () => {
    const summary = [{ id: 'summary' as FieldName }];
    /** Deletes a row with the store's write answered here, and says what the person was told. */
    const deleted = (row: RecordData): string[] => {
      const component = fixture.componentInstance;
      const said: string[] = [];
      component.store.apply = ((_: unknown, message: string) => {
        said.push(message);

        return Promise.resolve({});
      }) as unknown as typeof component.store.apply;

      component.deleteRow(row);

      return said;
    };

    it('on the button that adds one, where the config sets no label', async () => {
      await create({ primaryResource: calls, title: 'Distress calls', listColumns: summary });
      fixture.detectChanges();

      expect(fixture.componentInstance.createButtonLabel()).toBe('Add a distress call');
    });

    it('and keeps the label the config sets', async () => {
      await create({
        primaryResource: calls,
        title: 'Distress calls',
        createButtonLabel: 'File a distress call',
        listColumns: summary,
      });
      fixture.detectChanges();

      expect(fixture.componentInstance.createButtonLabel()).toBe('File a distress call');
    });

    it('in the message after one is deleted', async () => {
      await create({ primaryResource: calls, title: 'Distress calls', listColumns: summary });
      fixture.detectChanges();

      expect(deleted({ id: 'c-1', summary: 'Mayday' })).toEqual(['Distress call deleted.']);
    });

    it('and passes on the records a delete too large for one request deleted, reading the page again only once a delete finishes', async () => {
      await create({ primaryResource: calls, title: 'Distress calls', listColumns: summary });
      fixture.detectChanges();
      const component = fixture.componentInstance;
      const answers: unknown[] = [{ deleted: 6800 }, {}];
      component.store.apply = (() => Promise.resolve(answers.shift())) as unknown as typeof component.store.apply;
      let reads = 0;
      component.store.reloadPage = (): void => {
        reads++;
      };

      expect(await component.deleteRow({ id: 'c-1', summary: 'Mayday' }, { everythingUnder: true })).toEqual({
        deleted: 6800,
      });
      expect(reads).toBe(0);
      expect(await component.deleteRow({ id: 'c-1', summary: 'Mayday' }, { everythingUnder: true })).toBeUndefined();
      expect(reads).toBe(1);
    });

    it('and says "Create" and "Deleted." where its metadata carries no word', async () => {
      await create({ primaryResource: ships, title: 'Ships', listColumns: [{ id: 'name' as FieldName }] });
      fixture.detectChanges();

      expect(fixture.componentInstance.createButtonLabel()).toBe('Create');
      expect(deleted({ id: 's-1', name: 'Kestrel' })).toEqual(['Deleted.']);
    });
  });

  describe("keeps its column filters in the page's address", () => {
    // The list a page is built on reads its column filters from the page's address when it
    // opens and after each navigation, and writes each commit back in place. A filter the
    // list cannot show the person is left out, and the list says so above its rows.
    const options = {
      primaryResource: ships,
      listColumns: [{ id: 'name' as FieldName }, { id: 'homePort' as FieldName }, { id: 'statusId' as FieldName }],
    };
    const rows = [{ id: 's-1', name: 'Kestrel', homePort: 'Anvil', statusId: 'docked' }];
    const leftOutWords =
      'This list was opened with a filter it does not offer you, so it is shown without that filter. You can filter it from its column headings.';

    /** The request filter of each list request, in order; null for a request with none. */
    const shipsFilters = (): (string | null)[] =>
      transport.requests
        .filter((request) => request.url.startsWith('/api/ships'))
        .map((request) => new URL(request.url, 'http://ships.test').searchParams.get('filter'));
    const address = (): ReturnType<Router['parseUrl']> => {
      const router = TestBed.inject(Router);
      return router.parseUrl(router.url);
    };
    /** What the page's history entry holds under the list's key, as the last navigation that ended wrote it. */
    const entryHeld = (): unknown =>
      TestBed.inject(Router).lastSuccessfulNavigation()?.extras.state?.['impulseListFilters'];
    const leftOutNotice = (): string | undefined =>
      (fixture.nativeElement as HTMLElement)
        .querySelector('.impulse-resource-list-filters-left-out[role="status"] .impulse-resource-list-notice-words')
        ?.textContent?.trim();
    const grid = (): AppGridComponent =>
      fixture.debugElement.query(By.directive(AppGridComponent)).componentInstance as AppGridComponent;

    /** Opens the page's list at an address, as the router opens a page it has navigated to. */
    const open = async (url: string): Promise<void> => {
      await create(options, rows);
      await TestBed.inject(Router).navigateByUrl(url);
      fixture.detectChanges();
      await settle();
    };

    it('opened at an address naming a filter it offers, asks once with it, holds it in its column, and says nothing', async () => {
      await open('/#filter=homePort:eq:Anvil');
      expect(shipsFilters()).toEqual(['homePort:eq:Anvil']);
      expect(grid().filters()).toEqual([{ field: 'homePort', operator: 'eq', value: 'Anvil' }]);
      expect(leftOutNotice()).toBeUndefined();
    });

    it('opened at an address naming a filter on a field no column shows, leaves it out, says so, and writes the address it shows', async () => {
      await open('/#filter=homePort:eq:Anvil&filter=registry:eq:Civil');
      expect(shipsFilters()).toEqual(['homePort:eq:Anvil']);
      expect(fragmentFilters(address().fragment)).toEqual(['homePort:eq:Anvil']);
      expect(TestBed.inject(Router).lastSuccessfulNavigation()?.extras.replaceUrl).toBe(true);
      // The list's own rewrite of the address leaves the notice standing.
      expect(leftOutNotice()).toBe(leftOutWords);
    });

    it("writes a commit into the address's fragment in place, and a cleared filter takes it away, the address's others kept", async () => {
      await open('/?tab=2');
      const router = TestBed.inject(Router);
      fixture.componentInstance.onFilterChange([{ field: 'homePort', operator: 'eq', value: 'Anvil' }]);
      await settle();
      expect(fragmentFilters(address().fragment)).toEqual(['homePort:eq:Anvil']);
      expect(address().queryParamMap.get('tab')).toBe('2');
      expect(router.lastSuccessfulNavigation()?.extras.replaceUrl).toBe(true);

      fixture.componentInstance.onFilterChange([]);
      await settle();
      expect(fragmentFilters(address().fragment)).toEqual([]);
      expect(address().queryParamMap.get('tab')).toBe('2');
      expect(router.lastSuccessfulNavigation()?.extras.replaceUrl).toBe(true);
    });

    it('asks once for a commit', async () => {
      await open('/');
      expect(shipsFilters()).toEqual([null]);
      fixture.componentInstance.onFilterChange([{ field: 'homePort', operator: 'eq', value: 'Anvil' }]);
      await settle();
      await settle();
      expect(shipsFilters()).toEqual([null, 'homePort:eq:Anvil']);
    });

    it('takes a navigation to its page with another filter, and asks nothing for the address it already shows', async () => {
      await open('/');
      const router = TestBed.inject(Router);
      await router.navigateByUrl('/#filter=statusId:in:docked,in_refit');
      await settle();
      expect(fixture.componentInstance.store.columnFilters()).toEqual([
        { field: 'statusId', operator: 'in', value: 'docked,in_refit' },
      ]);
      expect(shipsFilters()).toEqual([null, 'statusId:in:(docked,in_refit)']);

      await router.navigateByUrl('/#filter=statusId:in:docked,in_refit');
      await settle();
      await router.navigateByUrl('/?tab=1#filter=statusId:in:docked,in_refit');
      await settle();
      expect(shipsFilters()).toEqual([null, 'statusId:in:(docked,in_refit)']);
    });

    it('takes a navigation to its page naming a filter it leaves out: says so, writes the address it shows at once, and takes the navigation after it', async () => {
      await open('/');
      const router = TestBed.inject(Router);
      await router.navigateByUrl('/#filter=registry:eq:Civil');
      await settle();
      expect(leftOutNotice()).toBe(leftOutWords);
      expect(fragmentFilters(address().fragment)).toEqual([]);

      await router.navigateByUrl('/#filter=homePort:eq:Anvil');
      await settle();
      expect(fixture.componentInstance.store.columnFilters()).toEqual([
        { field: 'homePort', operator: 'eq', value: 'Anvil' },
      ]);
      expect(fragmentFilters(address().fragment)).toEqual(['homePort:eq:Anvil']);
      expect(leftOutNotice()).toBeUndefined();
    });

    it('opened at an address filtering a role column by a role its metadata does not list, asks once with it, keeps it, and says nothing', async () => {
      // The metadata lists two roles; a role made while the application runs is in none.
      await create(
        { primaryResource: ships, listColumns: [{ id: 'name' as FieldName }, { id: 'dutyRole' as FieldName }] },
        [{ id: 's-1', name: 'Kestrel', dutyRole: 'Quartermaster' }],
      );
      await TestBed.inject(Router).navigateByUrl('/#filter=dutyRole:eq:Quartermaster');
      fixture.detectChanges();
      await settle();
      expect(shipsFilters()).toEqual(['dutyRole:eq:Quartermaster']);
      expect(fragmentFilters(address().fragment)).toEqual(['dutyRole:eq:Quartermaster']);
      expect(leftOutNotice()).toBeUndefined();
    });

    const registries = {
      primaryResource: ships,
      listColumns: [
        { id: 'name' as FieldName },
        {
          id: 'registry' as FieldName,
          filterChoices: [
            { value: 'naval', label: 'Navy' },
            { value: 'civil', label: 'Civilian' },
          ],
        },
      ],
    };
    it('opened at an address filtering a column of named values by one it names, asks once with it, keeps it, and says nothing', async () => {
      await create(registries, rows);
      await TestBed.inject(Router).navigateByUrl('/#filter=registry:eq:civil');
      fixture.detectChanges();
      await settle();
      expect(shipsFilters()).toEqual(['registry:eq:civil']);
      expect(fragmentFilters(address().fragment)).toEqual(['registry:eq:civil']);
      expect(leftOutNotice()).toBeUndefined();
    });

    it('opened at an address filtering a column of named values by one it does not name, leaves it out and says so', async () => {
      await create(registries, rows);
      await TestBed.inject(Router).navigateByUrl('/#filter=registry:eq:pirate');
      fixture.detectChanges();
      await settle();
      expect(shipsFilters()).toEqual([null]);
      expect(fragmentFilters(address().fragment)).toEqual([]);
      expect(leftOutNotice()).toBe(leftOutWords);
    });

    describe('opens with filters of its own where its address names none', () => {
      const opening = { ...options, opensWith: [{ field: 'homePort', operator: 'eq', value: 'Anvil' }] };
      const openWith = async (config: typeof opening, url: string): Promise<void> => {
        await create(config, rows);
        await TestBed.inject(Router).navigateByUrl(url);
        fixture.detectChanges();
        await settle();
      };

      it('opened at an address with no filter, asks once with them, holds them in their columns, and writes them into the address in place', async () => {
        await openWith(opening, '/?tab=2');
        expect(shipsFilters()).toEqual(['homePort:eq:Anvil']);
        expect(grid().filters()).toEqual([{ field: 'homePort', operator: 'eq', value: 'Anvil' }]);
        expect(fragmentFilters(address().fragment)).toEqual(['homePort:eq:Anvil']);
        expect(address().queryParamMap.get('tab')).toBe('2');
        expect(TestBed.inject(Router).lastSuccessfulNavigation()?.extras.replaceUrl).toBe(true);
        expect(leftOutNotice()).toBeUndefined();
      });

      it('opened at an address naming filters, holds those and not its own', async () => {
        await openWith(opening, '/#filter=statusId:eq:docked');
        expect(shipsFilters()).toEqual(['statusId:eq:docked']);
        expect(fixture.componentInstance.store.columnFilters()).toEqual([
          { field: 'statusId', operator: 'eq', value: 'docked' },
        ]);
        expect(fragmentFilters(address().fragment)).toEqual(['statusId:eq:docked']);
      });

      it('holds what the person sets, and, every filter cleared, lists every row with no filter in the address', async () => {
        await openWith(opening, '/');
        fixture.componentInstance.onFilterChange([{ field: 'statusId', operator: 'eq', value: 'docked' }]);
        await settle();
        expect(fragmentFilters(address().fragment)).toEqual(['statusId:eq:docked']);

        fixture.componentInstance.onFilterChange([]);
        await settle();
        await settle();
        expect(fixture.componentInstance.store.columnFilters()).toEqual([]);
        expect(fragmentFilters(address().fragment)).toEqual([]);
        expect(shipsFilters()).toEqual(['homePort:eq:Anvil', 'statusId:eq:docked', null]);
      });

      it('takes them again from a link to the page, and from the page’s own entry, that names no filter', async () => {
        await openWith(opening, '/');
        fixture.componentInstance.onFilterChange([]);
        await settle();
        const router = TestBed.inject(Router);

        // A link to the page with another parameter and no filter.
        await router.navigateByUrl('/?tab=1');
        await settle();
        expect(fixture.componentInstance.store.columnFilters()).toEqual([
          { field: 'homePort', operator: 'eq', value: 'Anvil' },
        ]);
        expect(fragmentFilters(address().fragment)).toEqual(['homePort:eq:Anvil']);

        // Cleared again, the page's own menu entry brings the very address the list wrote.
        fixture.componentInstance.onFilterChange([]);
        await settle();
        await router.navigateByUrl(router.url);
        await settle();
        expect(fixture.componentInstance.store.columnFilters()).toEqual([
          { field: 'homePort', operator: 'eq', value: 'Anvil' },
        ]);
        expect(fragmentFilters(address().fragment)).toEqual(['homePort:eq:Anvil']);
      });

      it('leaves out a filter of its own it cannot show the person, and says nothing', async () => {
        await openWith(
          {
            ...opening,
            opensWith: [
              { field: 'registry', operator: 'eq', value: 'Civil' },
              { field: 'homePort', operator: 'eq', value: 'Anvil' },
            ],
          },
          '/',
        );
        expect(shipsFilters()).toEqual(['homePort:eq:Anvil']);
        expect(fragmentFilters(address().fragment)).toEqual(['homePort:eq:Anvil']);
        expect(leftOutNotice()).toBeUndefined();
      });
    });

    it("takes the notice away at the person's next commit", async () => {
      await open('/#filter=registry:eq:Civil');
      expect(leftOutNotice()).toBe(leftOutWords);
      fixture.componentInstance.onFilterChange([{ field: 'homePort', operator: 'eq', value: 'Anvil' }]);
      await settle();
      expect(leftOutNotice()).toBeUndefined();
    });

    it('writes a commit made while another navigation is on its way once that one ends, never canceling it', async () => {
      await open('/');
      const router = TestBed.inject(Router);
      const elsewhere = router.navigateByUrl('/?tab=9');
      fixture.componentInstance.onFilterChange([{ field: 'homePort', operator: 'eq', value: 'Anvil' }]);
      expect(await elsewhere).toBe(true);
      await settle();
      expect(address().queryParamMap.get('tab')).toBe('9');
      expect(fragmentFilters(address().fragment)).toEqual(['homePort:eq:Anvil']);
    });

    it('writes a commit made while a navigation is on its way that another supersedes once that other ends, never canceling it', async () => {
      await open('/');
      const router = TestBed.inject(Router);
      const superseded = router.navigateByUrl('/?tab=8');
      fixture.componentInstance.onFilterChange([{ field: 'homePort', operator: 'eq', value: 'Anvil' }]);
      const elsewhere = router.navigateByUrl('/?tab=9');
      expect(await elsewhere).toBe(true);
      expect(await superseded).toBe(false);
      await settle();
      expect(address().queryParamMap.get('tab')).toBe('9');
      expect(fragmentFilters(address().fragment)).toEqual(['homePort:eq:Anvil']);
    });

    describe('keeps a filter on a field the metadata marks PII in the history entry alone', () => {
      // A client's name is filtered alone; its contact email is PII, and filtered by
      // "contains" alone, a match the metadata lists.
      const clientOptions = {
        primaryResource: clients,
        listColumns: [{ id: 'name' as FieldName }, { id: 'contactEmail' as FieldName }],
      };
      const clientRows = [{ id: 'c-1', name: 'Meridian', contactEmail: 'ops@example.test' }];
      const byName: ColumnFilter = { field: 'name', operator: 'eq', value: 'Meridian' };
      const byEmail: ColumnFilter = { field: 'contactEmail', operator: 'contains', value: 'example' };
      const opening = { ...clientOptions, opensWith: [{ field: 'name', operator: 'eq', value: 'Meridian' }] };

      /** Each list request, in order: its method and the filter it carries, in its URL or in its body. */
      const clientsAsked = (): string[] =>
        transport.requests
          .filter((request) => request.url.startsWith('/api/clients'))
          .map((request) => {
            const inUrl = new URL(request.url, 'http://clients.test').searchParams.get('filter');
            const inBody = (request.body as { filter?: string } | undefined)?.filter;
            return `${request.method} ${inUrl ?? inBody ?? ''}`.trimEnd();
          });

      /** Opens the page's list by a navigation, with the state a link's click, a reload or Back hands it. */
      const openClients = async (
        url: string,
        state?: Record<string, unknown>,
        config: Omit<ListViewConfigOptions, 'elements'> = clientOptions,
      ): Promise<void> => {
        await create(config, clientRows);
        await TestBed.inject(Router).navigateByUrl(url, state === undefined ? {} : { state });
        fixture.detectChanges();
        await settle();
      };

      it('opened at an address whose query names a filter, asks with none, says nothing, and leaves the parameter as it is', async () => {
        await openClients('/?filter=name:eq:Meridian');
        expect(clientsAsked()).toEqual(['GET']);
        expect(leftOutNotice()).toBeUndefined();
        expect(address().queryParamMap.getAll('filter')).toEqual(['name:eq:Meridian']);
      });

      it("writes a commit into the fragment in place, the query's parameters and the fragment's other parts kept", async () => {
        await openClients('/?tab=2#top');
        const router = TestBed.inject(Router);
        fixture.componentInstance.onFilterChange([byName]);
        await settle();
        expect(address().fragment).toBe('top&filter=name:eq:Meridian');
        expect(address().queryParamMap.get('tab')).toBe('2');
        expect(router.lastSuccessfulNavigation()?.extras.replaceUrl).toBe(true);

        fixture.componentInstance.onFilterChange([]);
        await settle();
        expect(address().fragment).toBe('top');
        expect(address().queryParamMap.get('tab')).toBe('2');
      });

      it('keeps a committed PII filter in the history entry in place, out of the address, and posts it once', async () => {
        await openClients('/?tab=2');
        const router = TestBed.inject(Router);
        const opened = router.lastSuccessfulNavigation()?.id ?? 0;
        fixture.componentInstance.onFilterChange([byEmail]);
        await settle();
        expect(router.url).toBe('/?tab=2');
        expect(TestBed.inject(PlatformLocation).search + TestBed.inject(PlatformLocation).hash).toBe('?tab=2');
        expect(router.lastSuccessfulNavigation()?.id).toBeGreaterThan(opened);
        expect(router.lastSuccessfulNavigation()?.extras.replaceUrl).toBe(true);
        expect(entryHeld()).toEqual(['contactEmail:contains:example']);
        expect((TestBed.inject(Location).getState() as Record<string, unknown>)['impulseListFilters']).toEqual([
          'contactEmail:contains:example',
        ]);
        expect(clientsAsked()).toEqual(['GET', 'POST contactEmail:contains:example']);
        expect(transport.requests.at(-1)?.url).not.toContain('example');
      });

      it('keeps an ordinary filter in the fragment and a PII filter in the entry, committed together', async () => {
        await openClients('/');
        fixture.componentInstance.onFilterChange([byName, byEmail]);
        await settle();
        expect(fragmentFilters(address().fragment)).toEqual(['name:eq:Meridian']);
        expect(entryHeld()).toEqual(['contactEmail:contains:example']);
      });

      it('takes a cleared PII filter out of the entry, by a navigation that leaves the address as it is', async () => {
        await openClients('/?tab=2');
        const router = TestBed.inject(Router);
        fixture.componentInstance.onFilterChange([byEmail]);
        await settle();
        const committed = router.lastSuccessfulNavigation()?.id ?? 0;
        fixture.componentInstance.onFilterChange([]);
        await settle();
        expect(router.lastSuccessfulNavigation()?.id).toBeGreaterThan(committed);
        expect(router.url).toBe('/?tab=2');
        expect(entryHeld()).toBeUndefined();
      });

      it('opened by a navigation whose state names a PII filter and whose fragment names another, asks once by POST with both, says nothing, and writes nothing', async () => {
        const state = { impulseListFilters: ['contactEmail:eq:x@example.test'] };
        await openClients('/#filter=name:eq:Meridian', state);
        expect(clientsAsked()).toEqual(['POST name:eq:Meridian,contactEmail:eq:x@example.test']);
        expect(fixture.componentInstance.store.columnFilters()).toEqual([
          byName,
          { field: 'contactEmail', operator: 'eq', value: 'x@example.test' },
        ]);
        expect(leftOutNotice()).toBeUndefined();
        expect(TestBed.inject(Router).lastSuccessfulNavigation()?.extras.state).toEqual(state);
      });

      it('lets go of a PII filter at a navigation to its page that carries none, and holds it again at Back', async () => {
        await openClients('/');
        const router = TestBed.inject(Router);
        router.setUpLocationChangeListener();
        fixture.componentInstance.onFilterChange([byEmail]);
        await settle();

        await router.navigateByUrl('/?tab=1');
        await settle();
        expect(fixture.componentInstance.store.columnFilters()).toEqual([]);

        const ended = firstValueFrom(router.events.pipe(filter((event) => event instanceof NavigationEnd)));
        TestBed.inject(Location).back();
        await ended;
        await settle();
        expect(router.url).toBe('/');
        expect(fixture.componentInstance.store.columnFilters()).toEqual([byEmail]);
      });

      it('opened at an address whose fragment names a PII filter, leaves it out, says so, and writes the fragment without it', async () => {
        await openClients('/#filter=contactEmail:contains:example');
        expect(clientsAsked()).toEqual(['GET']);
        expect(leftOutNotice()).toBe(leftOutWords);
        expect(address().fragment).toBeNull();
        expect(entryHeld()).toBeUndefined();
      });

      it('opened by a state naming a filter it cannot show, leaves it out, says so, and writes the entry without it', async () => {
        await openClients('/', { impulseListFilters: ['notes:contains:survey'] });
        expect(clientsAsked()).toEqual(['GET']);
        expect(leftOutNotice()).toBe(leftOutWords);
        expect(entryHeld()).toBeUndefined();
      });

      it('opened by a state naming a filter on a field that is not PII, takes it and moves it into the fragment', async () => {
        await openClients('/', { impulseListFilters: ['name:eq:Meridian'] });
        expect(clientsAsked()).toEqual(['GET name:eq:Meridian']);
        expect(fixture.componentInstance.store.columnFilters()).toEqual([byName]);
        expect(leftOutNotice()).toBeUndefined();
        expect(fragmentFilters(address().fragment)).toEqual(['name:eq:Meridian']);
        expect(entryHeld()).toBeUndefined();
      });

      it("lets go of a PII filter at a navigation the router skips, as the page's own menu entry is", async () => {
        await openClients('/');
        const router = TestBed.inject(Router);
        fixture.componentInstance.onFilterChange([byEmail]);
        await settle();
        expect(await router.navigateByUrl(router.url)).toBe(false);
        await settle();
        expect(fixture.componentInstance.store.columnFilters()).toEqual([]);
        expect(entryHeld()).toBeUndefined();
      });

      it('on a page that opens with filters of its own, opens on them again at a navigation the router skips, where a PII filter alone was held', async () => {
        await openClients('/', undefined, opening);
        const router = TestBed.inject(Router);
        fixture.componentInstance.onFilterChange([byEmail]);
        await settle();
        expect(router.url).toBe('/');
        await router.navigateByUrl(router.url);
        await settle();
        expect(fixture.componentInstance.store.columnFilters()).toEqual([byName]);
        expect(fragmentFilters(address().fragment)).toEqual(['name:eq:Meridian']);
        expect(entryHeld()).toBeUndefined();
      });

      it('on a page that opens with filters of its own, opened by an entry whose state names a PII filter and whose fragment names none, holds the PII filter and not its own', async () => {
        await openClients('/', { impulseListFilters: ['contactEmail:contains:example'] }, opening);
        expect(clientsAsked()).toEqual(['POST contactEmail:contains:example']);
        expect(fixture.componentInstance.store.columnFilters()).toEqual([byEmail]);
        expect(address().fragment).toBeNull();
      });

      it('reads back whole from the address a committed value holding a "&" and a "%"', async () => {
        await openClients('/');
        const smith: ColumnFilter = { field: 'name', operator: 'contains', value: 'Smith & Sons 5%' };
        fixture.componentInstance.onFilterChange([smith]);
        await settle();
        expect(fragmentFilters(address().fragment)).toEqual(['name:contains:Smith & Sons 5%']);
        expect(fixture.componentInstance.store.columnFilters()).toEqual([smith]);
      });
    });

    const notOwning: { name: string; hand: () => void }[] = [
      { name: 'a list handed isRootList false', hand: () => fixture.componentRef.setInput('isRootList', false) },
      {
        name: "a list handed a config that is not the route's own",
        hand: () => fixture.componentRef.setInput('resourceConfig', listViewConfig({ elements: [], ...options })),
      },
    ];
    for (const tt of notOwning) {
      it(`${tt.name} ignores the address's fragment and the entry's state, and writes neither on a commit`, async () => {
        await create(options, rows);
        tt.hand();
        const router = TestBed.inject(Router);
        await router.navigateByUrl('/#filter=homePort:eq:Anvil', {
          state: { impulseListFilters: ['statusId:in:docked,in_refit'] },
        });
        const opened = router.lastSuccessfulNavigation()?.id;
        fixture.detectChanges();
        await settle();
        expect(shipsFilters()).toEqual([null]);
        fixture.componentInstance.onFilterChange([{ field: 'statusId', operator: 'eq', value: 'docked' }]);
        await settle();
        expect(shipsFilters()).toEqual([null, 'statusId:eq:docked']);
        expect(fragmentFilters(address().fragment)).toEqual(['homePort:eq:Anvil']);
        expect(router.lastSuccessfulNavigation()?.id).toBe(opened);
        expect(entryHeld()).toEqual(['statusId:in:docked,in_refit']);
      });
    }
  });

  describe('asks for its first page once per request', () => {
    // The page's request is its route, filter, columns, sorts, page size, and, for a
    // domain-scoped resource alone, the tenant. Signals that re-evaluate to the same
    // request (a digest landing that grants the same fields, the tenant changing under a
    // global resource) ask for nothing again; one that changes the columns asks again.
    const shipsUrl = '/api/ships?columns=name%2CcargoBays%2Cid&count=true';
    const narrowedUrl = '/api/ships?columns=name%2Cid&count=true';
    let digest: PermissionDigest;
    let domain: ReturnType<typeof signal<Domain | undefined>>;

    /** The digest granting List on the ships and the named fields, the id a key. */
    const granting = (...fields: string[]): PermissionDigest => ({
      [ships]: { List: 'granted' },
      ...Object.fromEntries(fields.map((f) => [`${ships}.${f}`, { List: 'granted' }])),
    });

    const server = (request: TransportRequest): TransportResponse => {
      const url = new URL(request.url, 'http://ships.test');
      if (url.pathname === '/api/permission-digest') {
        return { status: 200, body: digest };
      }
      if (url.pathname === '/api/ships') {
        return {
          status: 200,
          body: [{ id: 's-1', name: 'Kestrel', cargoBays: [60] }],
          headers: { 'total-count': '1' },
        };
      }
      return { status: 404, body: { message: `unscripted ${request.url}` } };
    };

    const shipsRequests = (): string[] =>
      transport.requests.map((r) => r.url).filter((url) => url.startsWith('/api/ships'));

    /** A few rounds of change detection and settled promises, so a request nothing should cause has every chance to show. */
    const rounds = async (n = 5): Promise<void> => {
      for (let i = 0; i < n; i++) {
        TestBed.tick();
        await new Promise((resolve) => setTimeout(resolve, 0));
      }
    };

    beforeEach(async () => {
      digest = granting('name', 'cargoBays');
      domain = signal<Domain | undefined>('anvil' as Domain);
      const config = listViewConfig({
        elements: [],
        primaryResource: ships,
        listColumns: [{ id: 'name' as FieldName }, { id: 'cargoBays' as FieldName }],
      });
      transport = scriptedTransport(server);
      await TestBed.configureTestingModule({
        imports: [ResourceListComponent],
        providers: [
          provideResourceTesting({
            transport,
            client: (t) => createClient(descriptor, { baseUrl: '/api', transport: t }),
          }),
          { provide: RESOURCE_META, useValue: (resource: Resource): ResourceMeta => metas[resource] },
          { provide: RESOURCE_DOMAIN, useValue: domain },
          {
            provide: ActivatedRoute,
            useValue: {
              snapshot: { data: { config: rootConfig({ parentConfig: config }) }, params: {}, queryParams: {} },
            },
          },
        ],
      }).compileComponents();
      // The global digest is on hand before the page renders, as after sign-in.
      await TestBed.inject<ClientBase>(RESOURCE_CLIENT).permissions.loadDigest();
      fixture = TestBed.createComponent(ResourceListComponent);
      fixture.componentRef.setInput('compoundResourceComponent', CompoundResourceComponent);
      fixture.componentRef.setInput('resourceConfig', config);
      fixture.detectChanges();
      await settle();
    });

    it('once across a digest granting the same fields again and a change of the tenant', async () => {
      expect(shipsRequests()).toEqual([shipsUrl]);

      await TestBed.inject<ClientBase>(RESOURCE_CLIENT).permissions.loadDigest();
      await rounds();
      expect(shipsRequests()).toEqual([shipsUrl]);

      domain.set('bastion' as Domain);
      await rounds();
      expect(shipsRequests()).toEqual([shipsUrl]);
      expect(fixture.componentInstance.columns().map((col) => col.id)).toEqual(['name', 'cargoBays']);
    });

    it('again, with the narrowed columns, when a digest grants fewer', async () => {
      digest = granting('name');
      await TestBed.inject<ClientBase>(RESOURCE_CLIENT).permissions.loadDigest();
      await rounds();
      expect(shipsRequests()).toEqual([shipsUrl, narrowedUrl]);
      expect(fixture.componentInstance.columns().map((col) => col.id)).toEqual(['name']);
    });
  });

  describe('draws the View column of a page every place has in the place the person is in', () => {
    // The page of a table whose rows each belong to one account is one every place has:
    // resourceRoutes registered it under `here`, so the list opens its rows in the tenant
    // the page is open in, or outside every tenant where none is. The page's own list is
    // handed `isRootList` as undefined by a router that binds inputs
    // (withComponentInputBinding), and opens its rows on the page's own route; any other
    // list holding the table opens them on the registered page. Both stay in the place.
    const logbook = 'LogbookEntries' as Resource;
    const logbookMetas: Record<string, ResourceMeta> = {
      ...metas,
      [logbook]: {
        route: 'logbook-entries',
        fields: [field('id', { primaryKey: { ordinalPosition: 0 } }), field('title')],
        belongsToAccount: true,
      } as ResourceMeta,
    };
    const logbookDescriptor: ApiDescriptor = {
      ...descriptor,
      domainRoute: { segment: 'sectors', param: 'sectorID' },
      resources: {
        ...descriptor.resources,
        [logbook]: {
          resource: logbook,
          property: 'logbookEntries',
          route: 'logbook-entries',
          scope: 'global',
          consolidated: false,
          keys: ['id'],
          operations: ['list', 'read'],
          page: { default: 25, max: 200 },
        },
      },
    };
    const server = (request: TransportRequest): TransportResponse => {
      const url = new URL(request.url, 'http://logbook.test');
      if (url.pathname === '/api/permission-digest') {
        return {
          status: 200,
          body: { [logbook]: { List: 'granted', Read: 'granted' }, [`${logbook}.title`]: { List: 'granted' } },
        };
      }
      if (url.pathname === '/api/logbook-entries') {
        return { status: 200, body: [{ id: 'e-1', title: 'Day one' }], headers: { 'total-count': '1' } };
      }
      return { status: 404, body: { message: `unscripted ${request.url}` } };
    };

    const cases: { name: string; params: Record<string, string>; domain: Domain | undefined; want: string }[] = [
      {
        name: "inside the route's tenant",
        params: { sectorID: 'anvil' },
        domain: undefined,
        want: 'sectors/anvil/logbook-entries',
      },
      {
        name: 'inside the selected tenant',
        params: {},
        domain: 'forge' as Domain,
        want: 'sectors/forge/logbook-entries',
      },
      { name: 'outside every tenant', params: {}, domain: undefined, want: 'logbook-entries' },
    ];

    const lists: { name: string; isRootList: boolean | undefined }[] = [
      { name: 'the list a page holds', isRootList: true },
      { name: "the page's own list, as a router that binds inputs opens it", isRootList: undefined },
    ];

    for (const list of lists) {
      for (const tt of cases) {
        it(`links each row of ${list.name} ${tt.name}`, async () => {
          registerResourcePage(logbook, `${here}/logbook-entries`);
          registerRowPage(logbook, `${here}/logbook-entries`);
          const config = listViewConfig({
            elements: [],
            primaryResource: logbook,
            listColumns: [{ id: 'title' as FieldName }],
          });
          transport = scriptedTransport(server);
          await TestBed.configureTestingModule({
            imports: [ResourceListComponent],
            providers: [
              provideResourceTesting({
                transport,
                client: (t) => createClient(logbookDescriptor, { baseUrl: '/api', transport: t }),
              }),
              { provide: RESOURCE_META, useValue: (resource: Resource): ResourceMeta => logbookMetas[resource] },
              { provide: RESOURCE_DOMAIN, useValue: signal<Domain | undefined>(tt.domain) },
              {
                provide: ActivatedRoute,
                useValue: {
                  snapshot: {
                    data: { config: rootConfig({ parentConfig: config }) },
                    params: tt.params,
                    queryParams: {},
                  },
                },
              },
            ],
          }).compileComponents();
          await TestBed.inject<ClientBase>(RESOURCE_CLIENT).permissions.loadDigest();
          fixture = TestBed.createComponent(ResourceListComponent);
          fixture.componentRef.setInput('compoundResourceComponent', CompoundResourceComponent);
          fixture.componentRef.setInput('resourceConfig', config);
          fixture.componentRef.setInput('isRootList', list.isRootList);
          fixture.detectChanges();
          await settle();
          const view = fixture.componentInstance.columns().find((col) => col.id === 'view');
          expect(view?.buttonConfig?.viewRoute).toBe(tt.want);
          const link = (fixture.nativeElement as HTMLElement).querySelector('td.action-col a');
          expect(link?.getAttribute('href')).toBe(`/${tt.want}/e-1`);
        });
      }
    }
  });

  describe("draws the View column under the page's tenant", () => {
    // The page lives under the tenant segment, so resourceRoutes registered its route as
    // the config wrote it, parameter and all. The View column's link puts the page's
    // tenant in the parameter's place: the route's own when the page is under it, else
    // the selected tenant; with neither known the column is refused, naming the route.
    const missions = 'Missions' as Resource;
    const pageRoute = 'sectors/:sectorID/missions';
    const tenantMetas: Record<string, ResourceMeta> = {
      ...metas,
      [missions]: {
        route: 'missions',
        fields: [field('id', { primaryKey: { ordinalPosition: 0 } }), field('name')],
      } as ResourceMeta,
    };
    const tenantDescriptor: ApiDescriptor = {
      ...descriptor,
      domainRoute: { segment: 'sectors', param: 'sectorID' },
      resources: {
        ...descriptor.resources,
        [missions]: {
          resource: missions,
          property: 'missions',
          route: 'missions',
          scope: 'global',
          consolidated: false,
          keys: ['id'],
          operations: ['list', 'read'],
          page: { default: 25, max: 200 },
        },
      },
    };
    /** Whether the person may read a mission, so that a row opens. */
    let readsMissions: boolean;
    /** The digest granting List on the missions, and Read where the person may read one, so the page draws its rows and their View column. */
    const digest = (): PermissionDigest => ({
      [missions]: { List: 'granted', ...(readsMissions ? { Read: 'granted' } : {}) },
      [`${missions}.name`]: { List: 'granted' },
    });

    const server = (request: TransportRequest): TransportResponse => {
      const url = new URL(request.url, 'http://missions.test');
      if (url.pathname === '/api/permission-digest') {
        return { status: 200, body: digest() };
      }
      if (url.pathname === '/api/missions') {
        return { status: 200, body: [{ id: 'm-1', name: 'Anvil run' }], headers: { 'total-count': '1' } };
      }
      return { status: 404, body: { message: `unscripted ${request.url}` } };
    };

    /** The missions page as mounted with the given route parameters, under the selected tenant, with the given columns. */
    const page = async (
      params: Record<string, string>,
      domain: Domain | undefined,
      listColumns: ColumnConfig[] = [{ id: 'name' as FieldName }],
      reads = true,
    ): Promise<void> => {
      registerResourcePage(missions, pageRoute);
      readsMissions = reads;
      const config = listViewConfig({
        elements: [],
        primaryResource: missions,
        listColumns,
      });
      transport = scriptedTransport(server);
      await TestBed.configureTestingModule({
        imports: [ResourceListComponent],
        providers: [
          provideResourceTesting({
            transport,
            client: (t) => createClient(tenantDescriptor, { baseUrl: '/api', transport: t }),
          }),
          { provide: RESOURCE_META, useValue: (resource: Resource): ResourceMeta => tenantMetas[resource] },
          { provide: RESOURCE_DOMAIN, useValue: signal<Domain | undefined>(domain) },
          {
            provide: ActivatedRoute,
            useValue: {
              snapshot: {
                data: { config: rootConfig({ parentConfig: config, routeData: { route: pageRoute } }) },
                params,
                queryParams: {},
              },
            },
          },
        ],
      }).compileComponents();
      await TestBed.inject<ClientBase>(RESOURCE_CLIENT).permissions.loadDigest();
      fixture = TestBed.createComponent(ResourceListComponent);
      fixture.componentRef.setInput('compoundResourceComponent', CompoundResourceComponent);
      fixture.componentRef.setInput('resourceConfig', config);
      fixture.componentRef.setInput('viewRoute', pageRoute);
    };

    const cases: { name: string; params: Record<string, string>; domain: Domain | undefined; want: string }[] = [
      {
        name: "the route's tenant, when the page is under the parameter",
        params: { sectorID: 'anvil' },
        domain: 'forge' as Domain,
        want: 'sectors/anvil/missions',
      },
      {
        name: 'the selected tenant, when it is not',
        params: {},
        domain: 'forge' as Domain,
        want: 'sectors/forge/missions',
      },
    ];

    for (const tt of cases) {
      it(`links each row under ${tt.name}`, async () => {
        await page(tt.params, tt.domain);
        fixture.detectChanges();
        await settle();
        const view = fixture.componentInstance.columns().find((col) => col.id === 'view');
        expect(view?.buttonConfig?.viewRoute).toBe(tt.want);
        const link = (fixture.nativeElement as HTMLElement).querySelector('td.action-col a');
        expect(link?.getAttribute('href')).toBe(`/${tt.want}/m-1`);
      });
    }

    describe("where the row's name is the link that opens it", () => {
      const named: ColumnConfig[] = [{ id: 'name' as FieldName, opensRow: true }];
      /** The name's cell of the one row. */
      const nameCell = (): HTMLElement => {
        return (fixture.nativeElement as HTMLElement).querySelector('tbody tr td.data-col') as HTMLElement;
      };
      const drawn = async (): Promise<void> => {
        fixture.detectChanges();
        await settle();
      };

      for (const tt of cases) {
        it(`draws the name as the link under ${tt.name}, and no View column`, async () => {
          await page(tt.params, tt.domain, named);
          await drawn();

          const cols = fixture.componentInstance.columns();
          expect(cols.map((col) => col.id)).toEqual(['name']);
          expect(cols[0].opensRow).toBe(true);
          expect(nameCell().querySelector('a.cell-link')?.getAttribute('href')).toBe(`/${tt.want}/m-1`);
          expect((fixture.nativeElement as HTMLElement).querySelector('td.action-col')).toBeNull();
        });
      }

      it('draws the name as words alone, and no View column, for a reader who may not read a mission', async () => {
        await page({ sectorID: 'anvil' }, 'forge' as Domain, named, false);
        await drawn();

        const cols = fixture.componentInstance.columns();
        expect(cols.map((col) => col.id)).toEqual(['name']);
        expect(cols[0].opensRow).toBeUndefined();
        expect(nameCell().querySelector('a')).toBeNull();
        expect(nameCell().textContent?.trim()).toBe('Anvil run');
      });

      it('draws the View column as before where the column that would open the row is hidden', async () => {
        await page({ sectorID: 'anvil' }, 'forge' as Domain, [
          { id: 'id' as FieldName, opensRow: true, hidden: true },
          { id: 'name' as FieldName },
        ]);
        await drawn();

        expect(fixture.componentInstance.columns().map((col) => col.id)).toEqual(['name', 'view']);
        expect(nameCell().querySelector('a')).toBeNull();
        const view = (fixture.nativeElement as HTMLElement).querySelector('td.action-col a');
        expect(view?.getAttribute('href')).toBe('/sectors/anvil/missions/m-1');
      });
    });

    it('refuses the column when no tenant is known, naming the route and the parameter', async () => {
      await page({}, undefined);
      expect(() => fixture.detectChanges()).toThrow(
        /^sectors\/:sectorID\/missions: the route names the tenant parameter :sectorID, and no tenant is known/,
      );
    });
  });

  describe('lists a resource across tenants', () => {
    // The page is outside every tenant and lists a resource declared for it
    // (@listAcrossTenants) in every tenant the person reaches: one request without the
    // tenant's segment, each row naming its tenant. The table names the tenant in its
    // second column, after the column that names the row, and a row's View link opens the
    // row itself inside its own tenant: the record's row route there, drawn where that
    // tenant's digest lets the person read it.
    const missions = 'Missions' as Resource;
    const refits = 'Refits' as Resource;
    // Patrols are listed across tenants too, and the application mounts them no row route.
    const patrols = 'Patrols' as Resource;
    const anvil = 'a1111111-1111-4111-8111-111111111111';
    const bastion = 'b2222222-2222-4222-8222-222222222222';
    const acrossMetas: Record<string, ResourceMeta> = {
      ...metas,
      // A mission's client is a row of the whole application, known by its name, which
      // the list carries beside the id.
      [missions]: {
        route: 'sectors/{sectorID}/missions',
        live: true,
        fields: [
          field('id', { primaryKey: { ordinalPosition: 0 } }),
          field('title', { isIndex: true, filterable: 'always' }),
          field('fee'),
          field('clientId', { displayType: 'enumerated', enumeratedResource: clients }),
        ],
        nameFields: [{ fieldName: 'clientName', of: 'clientId' }],
      } as ResourceMeta,
      [clients]: { ...metas[clients], nameField: 'name' } as ResourceMeta,
      [refits]: {
        route: 'sectors/{sectorID}/refits',
        fields: [field('id', { primaryKey: { ordinalPosition: 0 } }), field('name')],
      } as ResourceMeta,
      [patrols]: {
        route: 'sectors/{sectorID}/patrols',
        fields: [field('id', { primaryKey: { ordinalPosition: 0 } }), field('title')],
      } as ResourceMeta,
    };
    const acrossDescriptor: ApiDescriptor = {
      ...descriptor,
      domainRoute: { segment: 'sectors', param: 'sectorID', word: { one: 'Sector', many: 'Sectors' } },
      live: { renewRoute: 'live/renew', unsubscribeRoute: 'live/unsubscribe', tokenRoute: 'live/token' },
      resources: {
        ...descriptor.resources,
        [missions]: {
          resource: missions,
          property: 'missions',
          route: 'missions',
          scope: 'domain',
          consolidated: false,
          keys: ['id'],
          operations: ['list', 'read'],
          page: { default: 25, max: 200 },
          order: [{ field: 'deadline', direction: 'asc' }],
          acrossTenants: true,
        },
        [refits]: {
          resource: refits,
          property: 'refits',
          route: 'refits',
          scope: 'domain',
          consolidated: false,
          keys: ['id'],
          operations: ['list', 'read'],
          page: { default: 25 },
        },
        [patrols]: {
          resource: patrols,
          property: 'patrols',
          route: 'patrols',
          scope: 'domain',
          consolidated: false,
          keys: ['id'],
          operations: ['list', 'read'],
          page: { default: 25 },
          acrossTenants: true,
        },
      },
    };
    // Anvil shows the fee; Bastion's roles do not, so the server leaves it off the row.
    const rows = [
      { id: 'm-1', title: 'Hauler', fee: '8000', zzTenant: anvil },
      { id: 'm-9', title: 'Beacon', zzTenant: bastion },
    ];
    let warnings: string[];
    let domain: ReturnType<typeof signal<Domain | undefined>>;
    /** The tenant whose digest the server fails to answer, when a spec names one. */
    let digestFails: string | undefined;
    /** The tenant whose digest the server refuses to read, when a spec names one. */
    let digestRefused: string | undefined;
    /** The tenant whose digest the server answers only once the spec lets it, when a spec names one. */
    let digestHeld: { domain: string; until: Promise<void> } | undefined;
    /** What the server waits for before it answers a tenant's digest, when a spec holds the digests. */
    let digestsHeld: Promise<void> | undefined;
    /** The whole application's digest, which the server answers where no tenant is named, when a spec gives one. */
    let wholeDigest: PermissionDigest | undefined;

    const server = (request: TransportRequest): TransportResponse | Promise<TransportResponse> => {
      const url = new URL(request.url, 'http://missions.test');
      const held = digestHeld;
      if (url.pathname === '/api/permission-digest' && held && url.searchParams.get('domain') === held.domain) {
        digestHeld = undefined;
        return held.until.then(() => server(request));
      }
      if (
        url.pathname === '/api/permission-digest' &&
        digestFails !== undefined &&
        url.searchParams.get('domain') === digestFails
      ) {
        return { status: 500, body: { message: 'the digest could not be read' } };
      }
      if (
        url.pathname === '/api/permission-digest' &&
        digestRefused !== undefined &&
        url.searchParams.get('domain') === digestRefused
      ) {
        return { status: 404, body: { message: 'no such sector' } };
      }
      if (url.pathname === '/api/user-domains') {
        return {
          status: 200,
          body: [
            { domain: anvil, name: 'Anvil' },
            { domain: bastion, name: 'Bastion' },
          ],
        };
      }
      if (url.pathname === '/api/permission-digest' && !url.searchParams.has('domain') && wholeDigest) {
        return { status: 200, body: wholeDigest };
      }
      if (url.pathname === '/api/permission-digest') {
        // One tenant's digest, when something asks it: the title alone, no fee. In Anvil
        // the person may read a mission; in Bastion they may list missions and read none.
        const reads = url.searchParams.get('domain') === anvil ? { Read: 'conditional' } : {};
        return {
          status: 200,
          body: {
            [missions]: { List: 'granted', ...reads },
            [`${missions}.title`]: { List: 'granted' },
            [patrols]: { List: 'granted', Read: 'granted' },
          },
        };
      }
      if (url.pathname === '/api/missions' || url.pathname === '/api/patrols') {
        return { status: 200, body: rows, headers: { 'total-count': '2' } };
      }
      return { status: 404, body: { message: `unscripted ${request.url}` } };
    };

    /** The page as mounted outside every tenant, over the given resource and options. */
    const page = async (resource: Resource, options: Partial<ListViewConfigOptions> = {}): Promise<void> => {
      // The sector's Missions page carries a row route; Patrols have a page and no row route.
      registerResourcePage(missions, 'sectors/:sectorID/missions');
      registerRowPage(missions, 'sectors/:sectorID/missions');
      registerResourcePage(patrols, 'sectors/:sectorID/patrols');
      const config = listViewConfig({
        elements: [],
        primaryResource: resource,
        acrossTenants: true,
        listColumns: [{ id: 'title' as FieldName }, { id: 'fee' as FieldName }],
        ...options,
      });
      warnings = [];
      digestFails = undefined;
      digestRefused = undefined;
      digestHeld = undefined;
      digestsHeld = undefined;
      wholeDigest = undefined;
      domain = signal<Domain | undefined>(undefined);
      transport = scriptedTransport(async (request: TransportRequest): Promise<TransportResponse> => {
        if (digestsHeld && request.url.includes('permission-digest')) {
          await digestsHeld;
        }
        return server(request);
      });
      await TestBed.configureTestingModule({
        imports: [ResourceListComponent],
        providers: [
          provideResourceTesting({
            transport,
            client: (t) =>
              createClient(acrossDescriptor, {
                baseUrl: '/api',
                transport: t,
                warn: (message) => warnings.push(message),
              }),
          }),
          { provide: RESOURCE_META, useValue: (name: Resource): ResourceMeta => acrossMetas[name] },
          { provide: RESOURCE_DOMAIN, useValue: domain },
          {
            provide: ActivatedRoute,
            useValue: {
              snapshot: {
                data: { config: rootConfig({ parentConfig: config, routeData: { route: 'missions' } }) },
                params: {},
                queryParams: {},
              },
            },
          },
        ],
      }).compileComponents();
      await TestBed.inject<ClientBase>(RESOURCE_CLIENT).permissions.loadDomains();
      fixture = TestBed.createComponent(ResourceListComponent);
      fixture.componentRef.setInput('compoundResourceComponent', CompoundResourceComponent);
      fixture.componentRef.setInput('resourceConfig', config);
    };

    const listRequests = (): TransportRequest[] =>
      transport.requests.filter((request) => request.url.split('?')[0] === '/api/missions');
    const digestRequests = (): string[] =>
      transport.requests.filter((request) => request.url.includes('permission-digest')).map((request) => request.url);
    const rowLinks = (): (string | null)[] =>
      Array.from((fixture.nativeElement as HTMLElement).querySelectorAll('tbody tr')).map(
        (row) => row.querySelector('td.action-col a')?.getAttribute('href') ?? null,
      );

    it("asks one list without the tenant's segment, names each row's tenant, and opens a row inside its tenant", async () => {
      await page(missions);
      fixture.detectChanges();
      await settle();
      await settle();

      // No tenant in the path, no column list, no capability answer, no subscription.
      expect(listRequests().map((request) => request.url)).toEqual(['/api/missions?count=true']);
      expect(Object.keys(listRequests()[0].headers ?? {}).map((name) => name.toLowerCase())).not.toContain(
        'x-subscribe',
      );
      // The digest of each tenant on the page is asked once, for the rows' links alone:
      // the server decides what each row shows.
      expect(digestRequests()).toEqual([
        `/api/permission-digest?domain=${anvil}`,
        `/api/permission-digest?domain=${bastion}`,
      ]);

      const cols = fixture.componentInstance.columns();
      // The column that names the row is first, the one the grid holds while the rest
      // scroll; the tenant is second, in the application's own word for a tenant.
      expect(cols.map((col) => col.id)).toEqual(['title', 'zzTenant', 'fee', 'view']);
      expect(cols[1].header).toBe('Sector');

      const cells = Array.from((fixture.nativeElement as HTMLElement).querySelectorAll('tbody tr')).map((row) =>
        Array.from(row.querySelectorAll('td.data-col:not(.action-col)')).map((cell) => cell.textContent?.trim()),
      );
      expect(cells).toEqual([
        ['Hauler', 'Anvil', '8000'],
        ['Beacon', 'Bastion', ''],
      ]);

      // Anvil's row links to the mission itself inside Anvil, where the person may read
      // a mission. Bastion's draws no link: they list missions there and may read none,
      // so the mission's page would turn them away.
      expect(rowLinks()).toEqual([`/sectors/${anvil}/missions/m-1`, null]);
    });

    it("draws the row's title as its link into its own tenant where that tenant's digest lets the person read it, words alone where it does not, and no View column", async () => {
      await page(missions, {
        listColumns: [{ id: 'title' as FieldName, opensRow: true }, { id: 'fee' as FieldName }],
      });
      fixture.detectChanges();
      await settle();
      await settle();

      const cols = fixture.componentInstance.columns();
      expect(cols.map((col) => col.id)).toEqual(['title', 'zzTenant', 'fee']);
      expect(cols[0].opensRow).toBe(true);
      const titles = Array.from((fixture.nativeElement as HTMLElement).querySelectorAll('tbody tr')).map(
        (row) => row.querySelector('td.data-col') as HTMLElement,
      );
      expect(titles.map((cell) => cell.querySelector('a.cell-link')?.getAttribute('href') ?? null)).toEqual([
        `/sectors/${anvil}/missions/m-1`,
        null,
      ]);
      expect(titles.map((cell) => cell.textContent?.trim())).toEqual(['Hauler', 'Beacon']);
      expect(rowLinks()).toEqual([null, null]);
    });

    it('draws no link on a guess: a tenant whose digest does not answer is asked once, and its rows stay without one', async () => {
      await page(missions);
      // Anvil's digest fails to load: nothing says the person may read a mission there.
      digestFails = anvil;
      fixture.detectChanges();
      await settle();
      await settle();

      expect(rowLinks()).toEqual([null, null]);
      // A page asked for again asks no tenant's digest twice, answered or not.
      fixture.componentInstance.onSortChange([{ field: 'title', direction: 'asc' }]);
      fixture.detectChanges();
      await settle();
      await settle();
      expect(digestRequests()).toEqual([
        `/api/permission-digest?domain=${anvil}`,
        `/api/permission-digest?domain=${bastion}`,
      ]);
      expect(rowLinks()).toEqual([null, null]);
    });

    it('says the links could not be loaded where a digest does not answer, and draws them once Try again reads it', async () => {
      await page(missions);
      digestFails = anvil;
      fixture.detectChanges();
      await settle();
      await settle();

      // Both rows are drawn, Anvil's without a link. Nothing says the person may read no
      // mission there, so the list says what happened, above its rows.
      const element = fixture.nativeElement as HTMLElement;
      expect(rowLinks()).toEqual([null, null]);
      expect(
        element
          .querySelector('.impulse-resource-list-links-unread .impulse-resource-list-notice-words')
          ?.textContent?.trim(),
      ).toBe('The links to open some rows could not be loaded.');

      digestFails = undefined;
      element
        .querySelector<HTMLButtonElement>('.impulse-resource-list-links-unread button.impulse-resource-list-try-again')!
        .click();
      fixture.detectChanges();
      await settle();
      await settle();

      expect(element.querySelector('.impulse-resource-list-links-unread')).toBeNull();
      expect(rowLinks()).toEqual([`/sectors/${anvil}/missions/m-1`, null]);
      // The tenant that answered is not asked again.
      expect(digestRequests()).toEqual([
        `/api/permission-digest?domain=${anvil}`,
        `/api/permission-digest?domain=${bastion}`,
        `/api/permission-digest?domain=${anvil}`,
      ]);
    });

    it("names the state for the list: a page's rule for its own .links-unread or .try-again lands on nothing of it", async () => {
      await page(missions);
      digestFails = anvil;
      fixture.detectChanges();
      await settle();
      await settle();

      const element = fixture.nativeElement as HTMLElement;
      // The state is drawn under the list's own names, the button inside the notice.
      expect(
        element.querySelector('.impulse-resource-list-links-unread button.impulse-resource-list-try-again'),
      ).not.toBeNull();
      // And nothing of the list answers to either bare name.
      expect([...element.querySelectorAll('.links-unread, .try-again')].map((named) => named.className)).toEqual([]);
      // Nor is any other class of the list, drawn here or named by its stylesheet, a plain one.
      expect(notNamedFor('impulse-resource-list-', element)).toEqual([]);
    });

    it('says nothing where every digest answers, and nothing for a tenant the server refuses', async () => {
      await page(missions);
      digestRefused = bastion;
      fixture.detectChanges();
      await settle();
      await settle();

      // Bastion is not there for this session: its row has no link, and that is an answer.
      expect(rowLinks()).toEqual([`/sectors/${anvil}/missions/m-1`, null]);
      expect((fixture.nativeElement as HTMLElement).querySelector('.impulse-resource-list-links-unread')).toBeNull();
    });

    it('draws no row before the digest of every tenant on the page has answered: no link arrives on a row already drawn', async () => {
      await page(missions);
      let answerAnvil: () => void = () => undefined;
      digestHeld = { domain: anvil, until: new Promise<void>((resolve) => (answerAnvil = resolve)) };
      fixture.detectChanges();
      await settle();
      await settle();

      // The page of rows has arrived and Bastion has answered; Anvil has not. Neither
      // mission is drawn yet.
      const drawn = (): string => (fixture.nativeElement as HTMLElement).querySelector('tbody')?.textContent ?? '';
      expect(listRequests()).toHaveLength(1);
      expect(digestRequests()).toHaveLength(2);
      expect(drawn()).not.toContain('Hauler');
      expect(drawn()).not.toContain('Beacon');

      answerAnvil();
      await settle();
      await settle();
      expect(rowLinks()).toEqual([`/sectors/${anvil}/missions/m-1`, null]);
    });

    it('draws a row and its link together: the page waits for the digests its links are drawn from', async () => {
      await page(missions);
      let release = (): void => undefined;
      digestsHeld = new Promise((resolve) => {
        release = resolve;
      });
      fixture.detectChanges();
      // The list is answered, and the digests of its rows' tenants are asked and held.
      for (let i = 0; i < 50 && digestRequests().length < 2; i++) {
        await new Promise((resolve) => setTimeout(resolve, 0));
        fixture.detectChanges();
      }
      expect(listRequests().length).toBe(1);
      expect(digestRequests().length).toBe(2);

      // No row is drawn before what its link is drawn from is known: the list is loading.
      const element = fixture.nativeElement as HTMLElement;
      expect(element.querySelectorAll('tbody tr.impulse-row').length).toBe(0);
      expect(fixture.componentInstance.loadingRowData()).toBe(true);

      release();
      await settle();
      await settle();

      // Each row is drawn once, the first with its link.
      expect(element.querySelectorAll('tbody tr.impulse-row').length).toBe(2);
      expect(rowLinks()).toEqual([`/sectors/${anvil}/missions/m-1`, null]);
      expect(fixture.componentInstance.loadingRowData()).toBe(false);
    });

    it('draws no link, and asks no digest, for a record the application mounts no row route', async () => {
      await page(patrols, { listColumns: [{ id: 'title' as FieldName }] });
      fixture.detectChanges();
      await settle();
      await settle();

      // The person may read a patrol in both tenants: with no row route to open one on,
      // the list still draws no View column and no link.
      expect(fixture.componentInstance.columns().map((col) => col.id)).toEqual(['title', 'zzTenant']);
      expect(rowLinks()).toEqual([null, null]);
      expect(digestRequests()).toEqual([]);
    });

    it('is bound to no tenant: selecting one asks for nothing again', async () => {
      await page(missions);
      fixture.detectChanges();
      await settle();
      domain.set(anvil as Domain);
      fixture.detectChanges();
      await settle();

      expect(listRequests().map((request) => request.url)).toEqual(['/api/missions?count=true']);
    });

    it("keeps a column the selected tenant's digest does not grant: no one tenant speaks for the rows", async () => {
      await page(missions);
      // A tenant is selected and its digest, which grants the title alone, is loaded.
      await TestBed.inject<ClientBase>(RESOURCE_CLIENT).permissions.loadDigest(anvil as Domain);
      domain.set(anvil as Domain);
      fixture.detectChanges();
      await settle();

      expect(fixture.componentInstance.columns().map((col) => col.id)).toEqual(['title', 'zzTenant', 'fee', 'view']);
      expect(listRequests().map((request) => request.url)).toEqual(['/api/missions?count=true']);
    });

    it('sorts as the page asks, and draws the heading of the tenant column as words: nothing to press, so no sort to lose', async () => {
      await page(missions, { sorts: [{ field: 'title' as FieldName, direction: 'desc' }], pageSize: 10 });
      fixture.detectChanges();
      await settle();
      const element = fixture.nativeElement as HTMLElement;
      const headings = (): string[] =>
        Array.from(element.querySelectorAll('th.data-col'))
          .filter((th) => th.querySelector('.col-header'))
          .map(
            (th) =>
              `${th.querySelector('.col-header')?.textContent?.trim()}: ${th.querySelector('button.header-label') ? 'a button' : 'words'}`,
          );

      // The tenant is not a field of the resource, so the server sorts by none: its
      // heading is words, as a column that opts out of sorting is drawn, and the grid
      // keeps no room for a sort arrow beside words. A field of the resource is pressed.
      expect(fixture.componentInstance.columns()[1]).toMatchObject({ id: 'zzTenant', sortable: false });
      expect(headings()).toEqual(['Title: a button', 'Sector: words', 'Fee: a button']);

      // A click on those words asks for nothing, and the order the page asked for stands.
      (element.querySelector('th.data-col .header-words') as HTMLElement).click();
      fixture.detectChanges();
      await settle();
      expect(fixture.componentInstance.store.sorts()).toEqual([{ field: 'title', direction: 'desc' }]);
      expect(listRequests().map((request) => decodeURIComponent(request.url))).toEqual([
        '/api/missions?sort=title:desc&limit=10&count=true',
      ]);

      // A press on a field's heading sorts by it, as on any list.
      const title = Array.from(element.querySelectorAll<HTMLElement>('th.data-col button.header-label')).find(
        (button) => button.textContent?.includes('Title'),
      );
      title?.click();
      fixture.detectChanges();
      await settle();
      expect(listRequests().map((request) => decodeURIComponent(request.url))).toEqual([
        '/api/missions?sort=title:desc&limit=10&count=true',
        '/api/missions?limit=10&count=true',
      ]);
    });

    describe("names a row of the whole application by the whole application's digest", () => {
      // A mission's client is outside every tenant: the whole application's digest says
      // whether the person may list the client's name, and the column is drawn by it where
      // they may and stays on the id where they may not.
      const clientColumn = async (digest: PermissionDigest): Promise<string[]> => {
        await page(missions, { listColumns: [{ id: 'title' as FieldName }, { id: 'clientId' as FieldName }] });
        wholeDigest = digest;
        await TestBed.inject<ClientBase>(RESOURCE_CLIENT).permissions.loadDigest();
        fixture.detectChanges();
        await settle();
        await settle();
        return fixture.componentInstance.columns().map((col) => col.id);
      };

      it("stays on the id where the digest does not list the client's name", async () => {
        const cols = await clientColumn({ [clients]: { List: 'granted' }, [`${clients}.notes`]: { List: 'granted' } });

        expect(cols).toEqual(['title', 'zzTenant', 'clientId', 'view']);
      });

      it("is drawn by the name where the digest lists the client's name", async () => {
        const cols = await clientColumn({ [clients]: { List: 'granted' }, [`${clients}.name`]: { List: 'granted' } });

        expect(cols).toEqual(['title', 'zzTenant', 'clientName', 'view']);
      });
    });

    it('reads alone: no create, no delete, no method, whatever the page configures', async () => {
      await page(missions, {
        createTitle: 'Book a mission',
        listMethods: [{ method: 'BookMission' as never }],
        rowMethods: [{ method: 'ClaimMission' as never }],
      });
      // The page's host would show the create button: the list still draws none.
      fixture.componentRef.setInput('hideCreateButton', false);
      fixture.detectChanges();
      await settle();

      expect(fixture.componentInstance.showCreateButton()).toBe(false);
      expect(fixture.componentInstance.deletesFromList()).toBe(false);
      expect(fixture.componentInstance.listMethods()).toEqual([]);
      expect(fixture.componentInstance.rowMethodNames()).toEqual([]);
      expect(listRequests().map((request) => request.url)).toEqual(['/api/missions?count=true']);
    });

    it('is live when the page asks: one subscription over the tenants, held on the live session', async () => {
      await page(missions, { live: true });
      fixture.detectChanges();
      await settle();

      expect(warnings).toEqual([]);
      expect(fixture.componentInstance.store.live()).toBe(true);
      expect(TestBed.inject<ClientBase>(RESOURCE_CLIENT).live.subscriptions()).toEqual([
        { resource: 'Missions', acrossTenants: true },
      ]);
      // No live session runs in this spec, so the request is plain, as a tenant's list is until one does.
      expect(Object.keys(listRequests()[0].headers ?? {}).map((name) => name.toLowerCase())).not.toContain(
        'x-subscribe',
      );
    });

    it('is plain without a word from the page, though the resource publishes its changes, and says nothing', async () => {
      await page(missions);
      fixture.detectChanges();
      await settle();

      expect(fixture.componentInstance.store.live()).toBe(false);
      expect(TestBed.inject<ClientBase>(RESOURCE_CLIENT).live.subscriptions()).toEqual([]);
      expect(warnings).toEqual([]);
    });

    it('refuses a resource that is not declared for it, naming the resource, before anything is requested', async () => {
      await page(refits, { listColumns: [{ id: 'name' as FieldName }] });
      expect(() => fixture.detectChanges()).toThrow(
        'Refits: acrossTenants is set, but the resource is not listed across tenants: declare @listAcrossTenants on its struct and regenerate, or remove acrossTenants and list it inside one tenant',
      );
      expect(transport.requests.filter((request) => request.url.includes('refits'))).toEqual([]);
    });

    it('refuses row expansion, naming the resource', async () => {
      await page(missions, { enableRowExpansion: true });
      expect(() => fixture.detectChanges()).toThrow(/^Missions: enableRowExpansion is set on a list across tenants/);
    });
  });
});
