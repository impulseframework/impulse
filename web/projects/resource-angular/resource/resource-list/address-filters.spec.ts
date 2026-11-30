import { TestBed } from '@angular/core/testing';
import { provideRouter, Router, UrlTree } from '@angular/router';
import { ResourceMeta } from '@impulseframework/resource';
import { ColumnFilter } from '@impulseframework/resource-angular/grid';

import {
  entryFilters,
  FilterLink,
  filterLink,
  fragmentFilters,
  readAddressFilter,
  sameFilters,
  standingFilters,
  withFragmentFilters,
  writeAddressFilter,
} from './address-filters';

// A list page's column filters as its address carries them: one `filter=` part of the
// fragment a filter, and a filter on a PII field in the page's history entry alone, read
// back into the grid's filters, and of those the filters the list can show the person, so
// a link never applies a filter nobody could see or clear.

describe('fragmentFilters', () => {
  const cases: { fragment: string | null; want: string[] }[] = [
    { fragment: null, want: [] },
    { fragment: '', want: [] },
    { fragment: 'filter=status:eq:open', want: ['status:eq:open'] },
    {
      fragment: 'filter=status:eq:open&filter=dueOn:lt:2026-12-15T09:30',
      want: ['status:eq:open', 'dueOn:lt:2026-12-15T09:30'],
    },
    { fragment: 'top&filter=status:eq:open', want: ['status:eq:open'] },
    { fragment: 'filter=name:contains:Smith %26 Sons', want: ['name:contains:Smith & Sons'] },
    { fragment: 'filter=rate:eq:5%25', want: ['rate:eq:5%'] },
    { fragment: 'filter=code:eq:a%2526b', want: ['code:eq:a%26b'] },
    { fragment: 'filter=note:eq:a=b', want: ['note:eq:a=b'] },
    { fragment: 'filter=', want: [''] },
    { fragment: 'filters=x&status:eq:open', want: [] },
  ];
  for (const tt of cases) {
    it(`reads ${JSON.stringify(tt.fragment)}`, () => {
      expect(fragmentFilters(tt.fragment)).toEqual(tt.want);
    });
  }

  it('reads nothing from undefined', () => {
    expect(fragmentFilters(undefined)).toEqual([]);
  });
});

describe('withFragmentFilters', () => {
  const cases: { fragment: string | null; texts: string[]; want: string | null }[] = [
    { fragment: null, texts: [], want: null },
    { fragment: '', texts: [], want: null },
    { fragment: null, texts: ['status:eq:open'], want: 'filter=status:eq:open' },
    { fragment: 'filter=a:eq:1', texts: ['b:eq:2', 'c:isnull'], want: 'filter=b:eq:2&filter=c:isnull' },
    { fragment: 'top&filter=a:eq:1', texts: [], want: 'top' },
    { fragment: 'top', texts: ['a:eq:1'], want: 'top&filter=a:eq:1' },
    { fragment: null, texts: ['name:contains:Smith & Sons'], want: 'filter=name:contains:Smith %26 Sons' },
    { fragment: null, texts: ['code:eq:a%26b'], want: 'filter=code:eq:a%2526b' },
  ];
  for (const tt of cases) {
    it(`writes ${JSON.stringify(tt.texts)} into ${JSON.stringify(tt.fragment)}`, () => {
      expect(withFragmentFilters(tt.fragment, tt.texts)).toBe(tt.want);
    });
  }

  it('reads back through the router each text it writes', () => {
    TestBed.configureTestingModule({ providers: [provideRouter([])] });
    const router = TestBed.inject(Router);
    const texts = [
      'name:contains:Smith & Sons',
      'rate:eq:5%',
      'code:eq:a%26b',
      'note:eq:a=b',
      'tag:eq:#7',
      'sum:eq:1+1',
      'title:contains:two words',
      'quote:eq:"x"',
    ];
    const url = router.serializeUrl(new UrlTree(undefined, {}, withFragmentFilters(null, texts)));
    expect(fragmentFilters(router.parseUrl(url).fragment)).toEqual(texts);
  });
});

describe('entryFilters', () => {
  const cases: { name: string; state: unknown; want: string[] }[] = [
    { name: 'no state', state: undefined, want: [] },
    { name: 'a null state', state: null, want: [] },
    { name: 'a state without the key', state: {}, want: [] },
    { name: 'a state whose key holds a string', state: { impulseListFilters: 'a:eq:1' }, want: [] },
    {
      name: 'a state whose key holds an array, its strings alone',
      state: { impulseListFilters: ['a:eq:1', 7, 'b:isnull'] },
      want: ['a:eq:1', 'b:isnull'],
    },
  ];
  for (const tt of cases) {
    it(`reads ${tt.name}`, () => {
      expect(entryFilters(tt.state)).toEqual(tt.want);
    });
  }
});

describe('readAddressFilter', () => {
  const read: { text: string; want: ColumnFilter }[] = [
    { text: 'status:eq:open', want: { field: 'status', operator: 'eq', value: 'open' } },
    { text: 'dueOn:lt:2026-12-15T09:30', want: { field: 'dueOn', operator: 'lt', value: '2026-12-15T09:30' } },
    { text: 'statusId:in:docked,in_refit', want: { field: 'statusId', operator: 'in', value: 'docked,in_refit' } },
    { text: 'endedAt:isnull', want: { field: 'endedAt', operator: 'isnull', value: '' } },
    { text: 'endedAt:isnull:', want: { field: 'endedAt', operator: 'isnull', value: '' } },
  ];
  for (const tt of read) {
    it(`reads ${tt.text}`, () => {
      expect(readAddressFilter(tt.text)).toEqual(tt.want);
    });
  }

  const unread = [
    'endedAt:isnull:x',
    'status:eq',
    'status:eq:',
    'status:eq:   ',
    'statusId:in:,',
    'statusId:notin: , ',
    'status:like:open',
    ':eq:open',
    '1st:eq:a',
    'a.b:eq:c',
    'status',
    '',
    '*:search:"x"',
  ];
  for (const text of unread) {
    it(`does not read ${JSON.stringify(text)}`, () => {
      expect(readAddressFilter(text)).toBeUndefined();
    });
  }

  it('writes back each text it reads, the null test without its trailing colon', () => {
    for (const tt of read) {
      const want = tt.text === 'endedAt:isnull:' ? 'endedAt:isnull' : tt.text;
      expect(writeAddressFilter(readAddressFilter(tt.text) as ColumnFilter)).toBe(want);
    }
  });
});

describe('filterLink', () => {
  /** A list's metadata that marks these fields, and these name fields, PII, and nothing else. */
  const marking = (fields: string[], names: string[] = []): ResourceMeta =>
    ({
      route: 'missions',
      fields: fields.map((fieldName) => ({
        fieldName,
        displayType: 'string',
        required: false,
        isIndex: false,
        pii: true,
      })),
      nameFields: names.map((fieldName) => ({ fieldName, of: `${fieldName}Id`, pii: true })),
    }) as ResourceMeta;
  const status: ColumnFilter = { field: 'status', operator: 'eq', value: 'open' };
  const ssn: ColumnFilter = { field: 'ssn', operator: 'eq', value: '123' };

  const cases: { name: string; filters: ColumnFilter[]; meta: ResourceMeta | undefined; want: FilterLink }[] = [
    { name: 'no filter, nothing', filters: [], meta: marking(['ssn']), want: {} },
    {
      name: 'filters on fields the metadata does not mark, in the fragment, in order',
      filters: [status, { field: 'endedAt', operator: 'isnull', value: '' }],
      meta: marking([]),
      want: { fragment: 'filter=status:eq:open&filter=endedAt:isnull' },
    },
    {
      name: 'a filter on a field the metadata marks PII, in the state alone',
      filters: [ssn],
      meta: marking(['ssn']),
      want: { state: { impulseListFilters: ['ssn:eq:123'] } },
    },
    {
      name: 'a filter on a field the metadata does not mark beside one it marks, each where it goes',
      filters: [status, ssn],
      meta: marking(['ssn']),
      want: { fragment: 'filter=status:eq:open', state: { impulseListFilters: ['ssn:eq:123'] } },
    },
    {
      name: 'a filter on a name field the metadata marks PII, in the state alone',
      filters: [{ field: 'builderName', operator: 'eq', value: 'Ada' }],
      meta: marking([], ['builderName']),
      want: { state: { impulseListFilters: ['builderName:eq:Ada'] } },
    },
    {
      name: 'a value holding a "&", escaped in the fragment',
      filters: [{ field: 'name', operator: 'contains', value: 'Smith & Sons' }],
      meta: marking([]),
      want: { fragment: 'filter=name:contains:Smith %26 Sons' },
    },
    {
      name: 'filters with no metadata, all in the fragment',
      filters: [status, ssn],
      meta: undefined,
      want: { fragment: 'filter=status:eq:open&filter=ssn:eq:123' },
    },
  ];

  for (const tt of cases) {
    it(tt.name, () => {
      expect(filterLink(tt.filters, tt.meta)).toStrictEqual(tt.want);
    });
  }
});

describe('sameFilters', () => {
  const a: ColumnFilter = { field: 'status', operator: 'eq', value: 'open' };
  it('holds for the same filters in the same order', () => {
    expect(sameFilters([a], [{ ...a }])).toBe(true);
  });
  it('fails for another value, another order, or another length', () => {
    const b: ColumnFilter = { field: 'dueOn', operator: 'lt', value: '2026-12-15' };
    expect(sameFilters([a], [{ ...a, value: 'closed' }])).toBe(false);
    expect(sameFilters([a, b], [b, a])).toBe(false);
    expect(sameFilters([a], [a, b])).toBe(false);
  });
});

describe('standingFilters', () => {
  // A list of missions: a title and a status the server filters alone, a due day, a note
  // it filters only beside one of those that also answers a text match, a contact address
  // it filters only beside one of those, a hidden key, and a column that opts out.
  const list = {
    columns: [
      { id: 'title' },
      { id: 'statusId' },
      { id: 'dueOn' },
      { id: 'notes' },
      { id: 'contactEmail' },
      { id: 'id', hidden: true },
      { id: 'pilot', filterable: false },
    ],
    filterability: {
      title: 'always',
      statusId: 'always',
      dueOn: 'always',
      notes: 'withIndexed',
      contactEmail: 'withIndexed',
      id: 'always',
      pilot: 'always',
    } as const,
    externalFields: [] as string[],
    searches: { notes: ['contains'] } as const,
    inputs: { dueOn: 'date' } as const,
    choices: {
      statusId: [
        { value: 'open', label: 'Open' },
        { value: 'claimed', label: 'Claimed' },
      ],
    },
    boxActive: false,
  };
  const f = (field: string, operator: ColumnFilter['operator'], value = ''): ColumnFilter => ({
    field,
    operator,
    value,
  });

  const cases: { name: string; asked: ColumnFilter[]; want: ColumnFilter[] }[] = [
    {
      name: 'a filter on a shown column the list filters stands',
      asked: [f('title', 'eq', 'Survey')],
      want: [f('title', 'eq', 'Survey')],
    },
    { name: "a hidden column's field does not stand", asked: [f('id', 'eq', 'm-1')], want: [] },
    { name: 'a column that opts out of its filter does not stand', asked: [f('pilot', 'eq', 'p-1')], want: [] },
    { name: 'a field no column has does not stand', asked: [f('cargo', 'eq', 'ore')], want: [] },
    {
      name: 'the first filter on a field stands and a second on it does not',
      asked: [f('title', 'eq', 'Survey'), f('title', 'ne', 'Patrol')],
      want: [f('title', 'eq', 'Survey')],
    },
    {
      name: 'a comparison on a column whose menu offers only Contains does not stand',
      asked: [f('notes', 'eq', 'dock')],
      want: [],
    },
    {
      name: 'a text match the column lists stands alone',
      asked: [f('notes', 'contains', 'dock')],
      want: [f('notes', 'contains', 'dock')],
    },
    { name: 'a value a date column cannot hold does not stand', asked: [f('dueOn', 'eq', 'tomorrow')], want: [] },
    {
      name: 'a day a date column holds stands',
      asked: [f('dueOn', 'lt', '2026-12-15')],
      want: [f('dueOn', 'lt', '2026-12-15')],
    },
    { name: 'a value a pick does not offer does not stand', asked: [f('statusId', 'eq', 'lost')], want: [] },
    {
      name: 'a list of values a pick offers stands',
      asked: [f('statusId', 'in', 'open,claimed')],
      want: [f('statusId', 'in', 'open,claimed')],
    },
    {
      name: 'a list holding a value the pick does not offer does not stand',
      asked: [f('statusId', 'in', 'open,lost')],
      want: [],
    },
    {
      name: 'a companion-only filter alone does not stand',
      asked: [f('contactEmail', 'eq', 'x@example.test')],
      want: [],
    },
    {
      name: 'a companion-only filter beside an indexed one stands',
      asked: [f('contactEmail', 'eq', 'x@example.test'), f('title', 'eq', 'Survey')],
      want: [f('contactEmail', 'eq', 'x@example.test'), f('title', 'eq', 'Survey')],
    },
    {
      name: 'a companion-only filter goes with an indexed one that does not stand',
      asked: [f('contactEmail', 'eq', 'x@example.test'), f('statusId', 'eq', 'lost')],
      want: [],
    },
    {
      name: 'the filters that stand keep the order asked',
      asked: [f('statusId', 'eq', 'open'), f('cargo', 'eq', 'ore'), f('title', 'eq', 'Survey')],
      want: [f('statusId', 'eq', 'open'), f('title', 'eq', 'Survey')],
    },
  ];

  for (const tt of cases) {
    it(tt.name, () => {
      expect(standingFilters(tt.asked, list)).toEqual(tt.want);
    });
  }
});
