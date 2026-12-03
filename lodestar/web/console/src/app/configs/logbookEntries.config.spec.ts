import { ApplicationRef } from '@angular/core';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ActivatedRoute } from '@angular/router';
import { createApi } from '@app/service/zz_gen_api';
import { Resources } from '@app/service/zz_gen_constants';
import { resourceMeta } from '@app/service/zz_gen_resources';
import { ClientBase, pageIsLive, TransportRequest, TransportResponse } from '@impulseframework/resource';
import { ScriptedTransport, scriptedTransport } from '@impulseframework/resource/testing';
import { CompoundResourceComponent, ResourceListComponent } from '@impulseframework/resource-angular/resource';
import { RESOURCE_CLIENT } from '@impulseframework/resource-angular/resource-client';
import { provideResourceTesting } from '@impulseframework/resource-angular/testing';
import { RESOURCE_META } from '@impulseframework/resource-angular/types';
import { environment } from '@env';
import { logbookEntriesConfig } from './logbookEntries.config';

// A crew member's logbook, as a person who holds no role reads it: the digest grants the
// logbook and its fields under the condition that the row is the person's own, and the
// list draws the entry each one continues by that entry's title, which the server reads
// beside the id with the page of entries, and never shows the id.

const dayOne = '40000000-0000-4000-8000-000000000001';
const dayTwo = '40000000-0000-4000-8000-000000000002';

const entries = [
  {
    id: dayTwo,
    userId: '30000000-0000-4000-8000-000000000009',
    writtenOn: '2226-12-02',
    title: 'Day two',
    continuesId: dayOne,
    continuesName: 'Day one',
    entry: 'The second watch.',
  },
  {
    id: dayOne,
    userId: '30000000-0000-4000-8000-000000000009',
    writtenOn: '2226-12-01',
    title: 'Day one',
    continuesId: null,
    entry: 'The first watch.',
  },
];

function server(request: TransportRequest): TransportResponse {
  const url = new URL(request.url, 'http://lodestar.test');
  switch (url.pathname) {
    case `${environment.apiUrl}/permission-digest`:
      // The digest of a person with no role: their own rows, under a condition.
      return {
        status: 200,
        body: {
          LogbookEntries: { List: 'conditional', Read: 'conditional', Create: 'conditional' },
          'LogbookEntries.writtenOn': { List: 'conditional', Read: 'conditional' },
          'LogbookEntries.title': { List: 'conditional', Read: 'conditional' },
          'LogbookEntries.continuesId': { List: 'conditional', Read: 'conditional' },
          'LogbookEntries.entry': { List: 'conditional', Read: 'conditional' },
        },
      };
    case `${environment.apiUrl}/user-domains`:
      return { status: 200, body: [] };
    case `${environment.apiUrl}/features`:
      return { status: 200, body: {} };
    case `${environment.apiUrl}/logbook-entries`:
      return { status: 200, body: entries, headers: { 'total-count': '2' } };
    default:
      return { status: 404, body: { message: `unscripted ${request.method} ${request.url}` } };
  }
}

describe("a crew member's logbook", () => {
  let fixture: ComponentFixture<ResourceListComponent>;
  let transport: ScriptedTransport;

  const element = (): HTMLElement => fixture.nativeElement as HTMLElement;
  const text = (e: Element | null | undefined): string => e?.textContent?.replace(/\s+/g, ' ').trim() ?? '';

  /** The cells under a header, a row after another; none while the list has no such column drawn. */
  const column = (header: string): string[] => {
    const headers = Array.from(element().querySelectorAll('thead th'));
    const index = headers.findIndex((th) => text(th.querySelector('.col-header') ?? th) === header);
    if (index < 0) {
      return [];
    }

    return Array.from(element().querySelectorAll('tr.impulse-row')).map((row) =>
      text(row.querySelectorAll('td')[index]),
    );
  };

  beforeEach(async () => {
    transport = scriptedTransport(server);
    await TestBed.configureTestingModule({
      imports: [ResourceListComponent],
      providers: [
        provideResourceTesting({ transport, client: (t) => createApi({ baseUrl: environment.apiUrl, transport: t }) }),
        { provide: RESOURCE_META, useValue: resourceMeta },
        {
          provide: ActivatedRoute,
          useValue: { snapshot: { data: { config: logbookEntriesConfig }, params: {}, queryParams: {} } },
        },
      ],
    }).compileComponents();
    await TestBed.inject<ClientBase>(RESOURCE_CLIENT).permissions.loadDigest();
    fixture = TestBed.createComponent(ResourceListComponent);
    fixture.componentRef.setInput('compoundResourceComponent', CompoundResourceComponent);
    fixture.componentRef.setInput('resourceConfig', logbookEntriesConfig.parentConfig);
    fixture.detectChanges();
    await TestBed.inject(ApplicationRef).whenStable();
    // The page's rows land with the titles its Title column shows.
    const drawn = (): boolean => column('Title').includes('Day two');
    for (let i = 0; i < 200 && !drawn(); i++) {
      await new Promise((resolve) => setTimeout(resolve, 0));
      fixture.detectChanges();
    }
  });

  it('draws the entry each one continues by its title, never by an id', () => {
    expect(column('Title')).toEqual(['Day two', 'Day one']);
    expect(column('Continues')).toEqual(['Day one', '']);
    expect(text(element())).not.toContain('40000000-');
  });

  it("asks for the continued entry's title beside its id with the page of entries, at the address with no sector in it", () => {
    const lists = transport.requests.filter((request) =>
      request.url.startsWith(`${environment.apiUrl}/logbook-entries?`),
    );
    expect(lists.length).toBe(1);
    const asked = new URL(lists[0]?.url ?? '', 'http://lodestar.test').searchParams;
    expect(asked.get('columns')?.split(',')).toEqual(expect.arrayContaining(['continuesId', 'continuesName']));
  });

  it('offers each entry its History', () => {
    const rows = Array.from(element().querySelectorAll('tr.impulse-row'));
    expect(rows.length).toBe(2);
    for (const row of rows) {
      expect(row.querySelector('button[aria-label="History"]')).not.toBeNull();
    }
  });

  it('is a plain page: logbook entries are published, and the page does not ask to be live on a table whose rows each belong to one account', () => {
    const meta = resourceMeta(Resources.LogbookEntries);
    expect(meta.live).toBe(true);
    expect(meta.belongsToAccount).toBe(true);
    const config = logbookEntriesConfig.parentConfig;
    const choice = 'live' in config ? config.live : undefined;
    expect(choice).toBeUndefined();
    const warnings: string[] = [];
    expect(pageIsLive(Resources.LogbookEntries, choice, meta, (message) => warnings.push(message))).toBe(false);
    expect(warnings).toEqual([]);
  });
});
