import { Component, effect } from '@angular/core';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import { provideResourceTesting } from '@impulseframework/resource-angular/testing';
import {
  ColumnConfig,
  iconCellKey,
  linkCellKey,
  RecordData,
  RowAction,
} from '@impulseframework/resource-angular/types';

import { AppGridComponent, MIN_TEXT_COLUMN_WIDTH } from './grid.component';
import { ColumnFilter, ColumnFilterChoices, ColumnFilterInputs, RowKey } from './grid-types';

// The grid identifies a row by `rowKey`, the caller's function from a row to its identity,
// or by the row's position in the page when the caller passes none. The track expression,
// the selection, and the expansion are keyed by it, so two rows alike in every field, or
// alike in a field called `id`, are still two rows.

describe('AppGridComponent', () => {
  let fixture: ComponentFixture<AppGridComponent>;
  let component: AppGridComponent;

  const create = async (rows: RecordData[], rowKey: RowKey | undefined): Promise<void> => {
    await TestBed.configureTestingModule({
      imports: [AppGridComponent],
      providers: [provideResourceTesting()],
    }).compileComponents();
    fixture = TestBed.createComponent(AppGridComponent);
    component = fixture.componentInstance;
    fixture.componentRef.setInput('rowData', rows);
    fixture.componentRef.setInput(
      'columnDefs',
      Object.keys(rows[0]).map((id) => ({ id })),
    );
    fixture.componentRef.setInput('selectionType', 'multiple');
    fixture.componentRef.setInput('enableRowExpansion', true);
    fixture.componentRef.setInput('rowKey', rowKey);
    fixture.detectChanges();
  };

  const selectedInDom = (): number =>
    (fixture.nativeElement as HTMLElement).querySelectorAll('tr.impulse-row.selected').length;

  const cases: { name: string; rows: RecordData[]; rowKey: RowKey | undefined; pick: number; wantKey: unknown }[] = [
    {
      name: 'a compound key the caller joins',
      rows: [
        { squadronId: 'sq-1', pilotId: 'p-1' },
        { squadronId: 'sq-1', pilotId: 'p-2' },
      ],
      rowKey: (row): string => {
        return `${row['squadronId']}/${row['pilotId']}`;
      },
      pick: 0,
      wantKey: 'sq-1/p-1',
    },
    {
      name: 'a key not named id, with id alike on every row',
      rows: [
        { code: 'A', id: 'same' },
        { code: 'B', id: 'same' },
      ],
      rowKey: (row): unknown => {
        return row['code'];
      },
      pick: 1,
      wantKey: 'B',
    },
    {
      name: 'no key: the position, with every field alike',
      rows: [{ section: 'General' }, { section: 'General' }],
      rowKey: undefined,
      pick: 1,
      wantKey: 1,
    },
  ];

  for (const tt of cases) {
    describe(tt.name, () => {
      const other = 1 - tt.pick;

      beforeEach(async () => {
        await create(tt.rows, tt.rowKey);
      });

      it('identifies the row by it', () => {
        expect(component.keyOf(tt.rows[tt.pick])).toEqual(tt.wantKey);
        expect(component.keyOf(tt.rows[other])).not.toEqual(tt.wantKey);
      });

      it('selects the one row, and selecting all selects both', () => {
        const emitted: RecordData[][] = [];
        component.selectedRows.subscribe((rows) => emitted.push(rows));

        component.toggleRow(tt.rows[tt.pick]);
        fixture.detectChanges();
        expect(component.isSelected(tt.rows[tt.pick])).toBe(true);
        expect(component.isSelected(tt.rows[other])).toBe(false);
        expect(component.allSelected()).toBe(false);
        expect(component.someSelected()).toBe(true);
        expect(selectedInDom()).toBe(1);
        expect(emitted.at(-1)).toEqual([tt.rows[tt.pick]]);

        component.toggleSelectAll();
        fixture.detectChanges();
        expect(component.allSelected()).toBe(true);
        expect(selectedInDom()).toBe(2);
        expect(emitted.at(-1)?.length).toBe(2);
      });

      it('expands the one row', () => {
        component.toggleExpand(tt.rows[tt.pick]);
        expect(component.isExpanded(tt.rows[tt.pick])).toBe(true);
        expect(component.isExpanded(tt.rows[other])).toBe(false);

        component.toggleExpand(tt.rows[tt.pick]);
        expect(component.isExpanded(tt.rows[tt.pick])).toBe(false);
      });

      it('draws both rows', () => {
        expect((fixture.nativeElement as HTMLElement).querySelectorAll('tr.impulse-row').length).toBe(2);
      });
    });
  }

  // jsdom, where an application's specs run, has no ResizeObserver: the grid keeps the
  // one measurement of its container and draws the page instead of failing in its render hook.
  it('draws an icon column from the display row: the icon as an image named by the words, the words alone where the row has no icon', async () => {
    const rows: RecordData[] = [
      {
        id: 'p-1',
        limitStatus: 'Grandfathered: Jane Doe has 4 active learners. The partner limit is 2.',
        [iconCellKey('limitStatus')]: 'warning',
      },
      { id: 'p-2', limitStatus: 'ok', [iconCellKey('limitStatus')]: null },
    ];
    await TestBed.configureTestingModule({
      imports: [AppGridComponent],
      providers: [provideResourceTesting()],
    }).compileComponents();
    fixture = TestBed.createComponent(AppGridComponent);
    fixture.componentRef.setInput('rowData', rows);
    fixture.componentRef.setInput('columnDefs', [
      { id: 'id' },
      {
        id: 'limitStatus',
        header: 'Limit',
        iconConfig: { icons: { grandfathered: 'warning' } },
        tooltipPosition: 'right',
      },
    ]);
    fixture.detectChanges();
    const element = fixture.nativeElement as HTMLElement;
    const cells = Array.from(element.querySelectorAll<HTMLElement>('td.icon-col'));
    expect(cells).toHaveLength(2);
    const icon = cells[0].querySelector('mat-icon');
    expect(icon?.textContent?.trim()).toBe('warning');
    expect(icon?.getAttribute('aria-label')).toBe(
      'Grandfathered: Jane Doe has 4 active learners. The partner limit is 2.',
    );
    expect(icon?.getAttribute('role')).toBe('img');
    expect(icon?.getAttribute('tabindex')).toBe('0');
    expect(cells[1].querySelector('mat-icon')).toBeNull();
    expect(cells[1].textContent?.trim()).toBe('ok');
    expect(Array.from(element.querySelectorAll('th .col-header')).map((h) => h.textContent?.trim())).toEqual([
      'Id',
      'Limit',
    ]);
  });

  it('draws the cells of an icon column marked not to wrap on one line, and those of one that declares nothing over as many lines as their words take', async () => {
    const rows: RecordData[] = [
      { id: 'p-1', limitStatus: 'Grandfathered', [iconCellKey('limitStatus')]: 'warning' },
      { id: 'p-2', limitStatus: 'Within the partner limit', [iconCellKey('limitStatus')]: null },
    ];
    await TestBed.configureTestingModule({
      imports: [AppGridComponent],
      providers: [provideResourceTesting()],
    }).compileComponents();
    const iconCells = (limit: { wraps?: boolean }): HTMLElement[] => {
      const drawn = TestBed.createComponent(AppGridComponent);
      drawn.componentRef.setInput('rowData', rows);
      drawn.componentRef.setInput('columnDefs', [
        { id: 'id' },
        { id: 'limitStatus', header: 'Limit', iconConfig: { icons: { grandfathered: 'warning' } }, ...limit },
      ]);
      drawn.detectChanges();
      return Array.from((drawn.nativeElement as HTMLElement).querySelectorAll<HTMLElement>('td.icon-col'));
    };

    const oneLine = iconCells({ wraps: false });
    expect(oneLine.map((cell) => cell.classList.contains('one-line'))).toEqual([true, true]);
    // The words a row with no icon draws, where a cell is cut short.
    expect(oneLine[1].textContent?.trim()).toBe('Within the partner limit');

    expect(iconCells({}).map((cell) => cell.classList.contains('one-line'))).toEqual([false, false]);
  });

  it('draws a header as a button that asks for a sort, and as words alone on a table whose rows have one order', async () => {
    await TestBed.configureTestingModule({
      imports: [AppGridComponent],
      providers: [provideResourceTesting()],
    }).compileComponents();
    fixture = TestBed.createComponent(AppGridComponent);
    fixture.componentRef.setInput('rowData', [{ changedAt: 'Nov 17, 2026, 3:42 PM', changedBy: 'morgan' }]);
    fixture.componentRef.setInput('columnDefs', [
      { id: 'changedAt', header: 'When' },
      { id: 'changedBy', header: 'By' },
    ]);
    const asked: unknown[] = [];
    fixture.componentInstance.sortChange.subscribe((sorts) => asked.push(sorts));
    fixture.detectChanges();
    const element = fixture.nativeElement as HTMLElement;
    const headers = (): string[] =>
      Array.from(element.querySelectorAll('th .col-header')).map((h) => h.textContent?.trim() ?? '');

    // Sortable unless told otherwise: each header is a button, and a click asks for the sort.
    expect(headers()).toEqual(['When', 'By']);
    expect(element.querySelectorAll('th button.header-label')).toHaveLength(2);
    element.querySelector<HTMLButtonElement>('th button.header-label')?.click();
    expect(asked).toEqual([[{ field: 'changedAt', direction: 'asc' }]]);

    fixture.componentRef.setInput('sortable', false);
    fixture.detectChanges();

    // The same words, and nothing to press.
    expect(headers()).toEqual(['When', 'By']);
    expect(element.querySelectorAll('th button')).toHaveLength(0);
    expect(element.querySelectorAll('th span.header-words')).toHaveLength(2);
    element.querySelector<HTMLElement>('th span.header-words')?.click();
    expect(asked).toHaveLength(1);
  });

  it('draws the header of a column that opts out of sorting as words, and leaves the other headers buttons', async () => {
    await TestBed.configureTestingModule({
      imports: [AppGridComponent],
      providers: [provideResourceTesting()],
    }).compileComponents();
    fixture = TestBed.createComponent(AppGridComponent);
    fixture.componentRef.setInput('rowData', [{ name: 'debriefs', updatedAt: 'Nov 17, 2026, 3:42 PM' }]);
    fixture.componentRef.setInput('columnDefs', [
      { id: 'name', header: 'Flag' },
      { id: 'updatedAt', header: 'Last changed', sortable: false },
    ]);
    const asked: unknown[] = [];
    fixture.componentInstance.sortChange.subscribe((sorts) => asked.push(sorts));
    fixture.detectChanges();
    const element = fixture.nativeElement as HTMLElement;
    const words = (selector: string): string[] =>
      Array.from(element.querySelectorAll(selector)).map((h) => h.textContent?.trim() ?? '');

    expect(words('th button.header-label .col-header')).toEqual(['Flag']);
    expect(words('th span.header-words .col-header')).toEqual(['Last changed']);
    element.querySelector<HTMLElement>('th span.header-words')?.click();
    expect(asked).toHaveLength(0);
    element.querySelector<HTMLButtonElement>('th button.header-label')?.click();
    expect(asked).toEqual([[{ field: 'name', direction: 'asc' }]]);
  });

  it("writes a page's heading as the page wrote it, on a header that sorts and on one that does not", async () => {
    await TestBed.configureTestingModule({
      imports: [AppGridComponent],
      providers: [provideResourceTesting()],
    }).compileComponents();
    fixture = TestBed.createComponent(AppGridComponent);
    fixture.componentRef.setInput('rowData', [{ apiKey: 'k-7', clientId: 'c-12' }]);
    fixture.componentRef.setInput('columnDefs', [
      { id: 'apiKey', header: 'API key' },
      { id: 'clientId', header: 'Client ID', sortable: false },
    ]);
    fixture.detectChanges();
    const element = fixture.nativeElement as HTMLElement;
    const words = (selector: string): string[] =>
      Array.from(element.querySelectorAll(selector)).map((h) => h.textContent?.trim() ?? '');

    expect(words('th button.header-label .col-header')).toEqual(['API key']);
    expect(words('th span.header-words .col-header')).toEqual(['Client ID']);
  });

  it('titles the id of a column that sets no heading, on a header that sorts and on one that does not', async () => {
    await TestBed.configureTestingModule({
      imports: [AppGridComponent],
      providers: [provideResourceTesting()],
    }).compileComponents();
    fixture = TestBed.createComponent(AppGridComponent);
    fixture.componentRef.setInput('rowData', [{ shipName: 'Anvil', lastRefit: '2026-11-17' }]);
    fixture.componentRef.setInput('columnDefs', [{ id: 'shipName' }, { id: 'lastRefit', sortable: false }]);
    fixture.detectChanges();
    const element = fixture.nativeElement as HTMLElement;
    const words = (selector: string): string[] =>
      Array.from(element.querySelectorAll(selector)).map((h) => h.textContent?.trim() ?? '');

    expect(words('th button.header-label .col-header')).toEqual(['Ship Name']);
    expect(words('th span.header-words .col-header')).toEqual(['Last Refit']);
  });

  it('draws a yes-or-no value as a check or a dash, each named for a screen reader, and every other value as its text', async () => {
    const rows: RecordData[] = [
      { username: 'ada', disabled: true, count: 0, note: 'false' },
      { username: 'mo', disabled: false, count: 2, note: '' },
    ];
    await TestBed.configureTestingModule({
      imports: [AppGridComponent],
      providers: [provideResourceTesting()],
    }).compileComponents();
    fixture = TestBed.createComponent(AppGridComponent);
    fixture.componentRef.setInput('rowData', rows);
    fixture.componentRef.setInput('columnDefs', [
      { id: 'username' },
      { id: 'disabled' },
      { id: 'count' },
      { id: 'note' },
    ]);
    fixture.detectChanges();
    const element = fixture.nativeElement as HTMLElement;
    const cells = Array.from(element.querySelectorAll<HTMLElement>('tr.impulse-row')).map((row) =>
      Array.from(row.querySelectorAll<HTMLElement>('td.data-col')),
    );
    expect(cells).toHaveLength(2);

    const yes = cells[0][1].querySelector('mat-icon.cell-yes');
    expect(yes?.textContent?.trim()).toBe('check');
    expect(yes?.getAttribute('aria-label')).toBe('Yes');
    expect(cells[0][1].textContent?.trim()).toBe('check');

    const no = cells[1][1].querySelector('.cell-no');
    expect(no?.getAttribute('aria-label')).toBe('No');
    expect(cells[1][1].querySelector('mat-icon')).toBeNull();
    expect(cells[1][1].textContent).not.toContain('false');

    // A zero, and the word false as text, are not yes-or-no values.
    expect(cells[0][2].textContent?.trim()).toBe('0');
    expect(cells[0][3].textContent?.trim()).toBe('false');
    expect(cells[0][2].querySelector('.cell-no, .cell-yes')).toBeNull();
    expect(cells[0][3].querySelector('.cell-no, .cell-yes')).toBeNull();
  });

  it('draws the page under virtual scroll where the environment has no ResizeObserver', async () => {
    expect(typeof ResizeObserver).toBe('undefined');
    await create([{ section: 'General' }, { section: 'Flight' }], undefined);
    fixture.componentRef.setInput('enableVirtualScroll', true);
    fixture.detectChanges();
    expect((fixture.nativeElement as HTMLElement).querySelectorAll('tr.impulse-row').length).toBe(2);
  });

  it('draws the first fifty rows of a long list under virtual scroll, and no spacer, where nothing is laid out', async () => {
    await create(
      Array.from({ length: 60 }, (_, place) => ({ section: `Section ${place}` })),
      undefined,
    );
    fixture.componentRef.setInput('enableVirtualScroll', true);
    fixture.detectChanges();
    await fixture.whenStable();
    fixture.detectChanges();
    const element = fixture.nativeElement as HTMLElement;

    expect(element.querySelectorAll('tr.impulse-row').length).toBe(50);
    expect(element.querySelectorAll('tr.virtual-scroll-spacer').length).toBe(0);
  });
});

// The filter menu's value control follows the column's field: a date control on a date
// column, a date and a time of day on a timestamp column, typed text elsewhere and for a
// list, and the value travels as the server reads it, the whole day or minute.
describe("the filter menu's value control", () => {
  let fixture: ComponentFixture<AppGridComponent>;
  let emitted: ColumnFilter[] | undefined;

  /** The statuses a mission takes, as the generated metadata lists them: the stored key and the name a person reads. */
  const statuses: ColumnFilterChoices = {
    statusId: [
      { value: 'claimed', label: 'Claimed' },
      { value: 'on_hold', label: 'On hold' },
      { value: 'open', label: 'Open' },
    ],
  };

  const create = async (filterInputs: ColumnFilterInputs, filterChoices: ColumnFilterChoices = {}): Promise<void> => {
    await TestBed.configureTestingModule({
      imports: [AppGridComponent],
      providers: [provideResourceTesting()],
    }).compileComponents();
    fixture = TestBed.createComponent(AppGridComponent);
    fixture.componentRef.setInput('rowData', [
      { deadline: '2026-12-15T09:30:00Z', expiresOn: '2026-12-20', title: 'Survey', statusId: 'On hold' },
    ]);
    fixture.componentRef.setInput('columnDefs', [
      { id: 'deadline' },
      { id: 'expiresOn' },
      { id: 'title' },
      { id: 'statusId' },
    ]);
    fixture.componentRef.setInput('filterability', {
      deadline: 'always',
      expiresOn: 'always',
      title: 'always',
      statusId: 'always',
    });
    fixture.componentRef.setInput('filterInputs', filterInputs);
    fixture.componentRef.setInput('filterChoices', filterChoices);
    emitted = undefined;
    fixture.componentInstance.filterChange.subscribe((filters) => {
      emitted = filters;
    });
    fixture.detectChanges();
  };
  const settle = async (): Promise<void> => {
    fixture.detectChanges();
    await fixture.whenStable();
    await new Promise((resolve) => setTimeout(resolve, 0));
    fixture.detectChanges();
  };
  /** Opens the column's filter menu by its header button and hands back the menu's panel in the overlay. */
  const openMenu = async (column: number): Promise<HTMLElement> => {
    const triggers = (fixture.nativeElement as HTMLElement).querySelectorAll<HTMLButtonElement>(
      'button.filter-trigger',
    );
    triggers[column].click();
    await settle();
    const menu = document.body.querySelector<HTMLElement>('.cdk-overlay-container .impulse-grid-filter-menu');
    if (!menu) {
      throw new Error('no menu open');
    }
    return menu;
  };
  const controls = (menu: HTMLElement): string[] =>
    Array.from(menu.querySelectorAll('input')).map((input) => input.type);
  const give = (input: HTMLInputElement | null, value: string): void => {
    if (!input) {
      throw new Error('no input');
    }
    input.value = value;
    input.dispatchEvent(new Event('input'));
    fixture.detectChanges();
  };
  const choose = (menu: HTMLElement, operator: string): void => {
    const select = menu.querySelector<HTMLSelectElement>('select.filter-operator');
    if (!select) {
      throw new Error('no operator select');
    }
    select.value = operator;
    select.dispatchEvent(new Event('change'));
    fixture.detectChanges();
  };
  const apply = async (menu: HTMLElement): Promise<void> => {
    const button = Array.from(menu.querySelectorAll('button')).find((b) => b.textContent?.trim() === 'Apply');
    if (!button) {
      throw new Error('no Apply button');
    }
    button.click();
    await settle();
  };
  /** Closes the open menu as a click beside it does. */
  const closeMenu = async (): Promise<void> => {
    const backdrop = document.body.querySelector<HTMLElement>('.cdk-overlay-backdrop');
    if (!backdrop) {
      throw new Error('no menu backdrop');
    }
    backdrop.click();
    await settle();
  };

  it('a timestamp column takes a day and a time of day, sent as the minute', async () => {
    await create({ deadline: 'datetime', expiresOn: 'date' });
    const menu = await openMenu(0);
    expect(controls(menu)).toEqual(['date', 'time']);
    give(menu.querySelector('input[type=date]'), '2026-12-15');
    give(menu.querySelector('input[type=time]'), '09:30');
    await apply(menu);
    expect(emitted).toEqual([{ field: 'deadline', operator: 'eq', value: '2026-12-15T09:30' }]);
  });

  it('groups Apply with Clear, and a day with its time of day, so a narrow menu moves each pair to the next line whole', async () => {
    await create({ deadline: 'datetime', expiresOn: 'date' });
    const menu = await openMenu(0);
    const within = (group: string, selector: string): string[] =>
      Array.from(menu.querySelectorAll<HTMLElement>(`.filter-menu-content > ${group} > ${selector}`)).map(
        (element) => element.querySelector('input')?.type ?? element.textContent?.trim() ?? '',
      );
    expect(within('.filter-date-time', 'mat-form-field')).toEqual(['date', 'time']);
    expect(within('.filter-actions', 'button')).toEqual(['Apply', 'Clear']);
  });

  it('a timestamp column with the day alone sends the day', async () => {
    await create({ deadline: 'datetime', expiresOn: 'date' });
    const menu = await openMenu(0);
    give(menu.querySelector('input[type=date]'), '2026-12-15');
    await apply(menu);
    expect(emitted).toEqual([{ field: 'deadline', operator: 'eq', value: '2026-12-15' }]);
  });

  it('a new operator waits for Apply, as a value does, and keeps the day the control shows', async () => {
    await create({ deadline: 'datetime', expiresOn: 'date' });
    const menu = await openMenu(0);
    give(menu.querySelector('input[type=date]'), '2026-12-15');
    await apply(menu);
    fixture.componentRef.setInput('filters', emitted);
    emitted = undefined;
    choose(menu, 'gte');
    expect(menu.querySelector<HTMLInputElement>('input[type=date]')?.value).toBe('2026-12-15');
    expect(emitted).toBeUndefined();
    give(menu.querySelector('input[type=time]'), '12:00');
    await apply(menu);
    expect(emitted).toEqual([{ field: 'deadline', operator: 'gte', value: '2026-12-15T12:00' }]);
  });

  it('a null test chosen alone commits as the menu closes', async () => {
    await create({ deadline: 'datetime', expiresOn: 'date' });
    const menu = await openMenu(2);
    choose(menu, 'isnull');
    expect(emitted).toBeUndefined();
    await closeMenu();
    expect(emitted).toEqual([{ field: 'title', operator: 'isnull', value: '' }]);
  });

  it('closing the menu on an unfinished draft keeps the committed filter', async () => {
    await create({ deadline: 'datetime', expiresOn: 'date' });
    const menu = await openMenu(1);
    choose(menu, 'in');
    give(menu.querySelector('input'), '2026-12-01, 2027');
    await apply(menu);
    expect(emitted).toEqual([{ field: 'expiresOn', operator: 'in', value: '2026-12-01, 2027' }]);
    fixture.componentRef.setInput('filters', emitted);
    emitted = undefined;
    choose(menu, 'eq');
    expect(menu.querySelector<HTMLInputElement>('input[type=date]')?.value).toBe('');
    await closeMenu();
    expect(emitted).toBeUndefined();
  });

  it('a time of day without a day is nothing yet', async () => {
    await create({ deadline: 'datetime', expiresOn: 'date' });
    const menu = await openMenu(0);
    give(menu.querySelector('input[type=time]'), '09:30');
    await apply(menu);
    expect(emitted).toBeUndefined();
  });

  it('a date column takes a day alone', async () => {
    await create({ deadline: 'datetime', expiresOn: 'date' });
    const menu = await openMenu(1);
    expect(controls(menu)).toEqual(['date']);
    give(menu.querySelector('input[type=date]'), '2026-12-20');
    await apply(menu);
    expect(emitted).toEqual([{ field: 'expiresOn', operator: 'eq', value: '2026-12-20' }]);
  });

  it('a list on a date column is typed in the forms the server reads, and a return to one value starts over', async () => {
    await create({ deadline: 'datetime', expiresOn: 'date' });
    const menu = await openMenu(1);
    choose(menu, 'in');
    expect(controls(menu)).toEqual(['text']);
    const text = menu.querySelector<HTMLInputElement>('input');
    expect(text?.placeholder).toBe('2026-12-15, 12/2026');
    give(text, '2026-12-01, 2027');
    choose(menu, 'eq');
    expect(controls(menu)).toEqual(['date']);
    expect(menu.querySelector<HTMLInputElement>('input[type=date]')?.value).toBe('');
    expect(emitted).toBeUndefined();
  });

  it('a column with no control keeps its text box', async () => {
    await create({ deadline: 'datetime', expiresOn: 'date' });
    const menu = await openMenu(2);
    expect(controls(menu)).toEqual(['text']);
    expect(menu.querySelector<HTMLInputElement>('input')?.placeholder).toBe('Value');
  });

  /** The names the menu's pick offers, the first being what it says with nothing chosen. */
  const picked = (menu: HTMLElement): { offered: string[]; chosen: string } => {
    const select = menu.querySelector<HTMLSelectElement>('select.filter-choice');
    if (!select) {
      throw new Error('no pick of names');
    }
    return {
      offered: Array.from(select.options).map((option) => option.textContent?.trim() ?? ''),
      chosen: select.selectedOptions[0]?.textContent?.trim() ?? '',
    };
  };
  const pick = (menu: HTMLElement, name: string): void => {
    const select = menu.querySelector<HTMLSelectElement>('select.filter-choice');
    const option = Array.from(select?.options ?? []).find((candidate) => candidate.textContent?.trim() === name);
    if (!select || !option) {
      throw new Error(`no ${name} to pick`);
    }
    select.value = option.value;
    select.dispatchEvent(new Event('change'));
    fixture.detectChanges();
  };
  /** The names the menu offers to tick, each with whether it is ticked. */
  const ticks = (menu: HTMLElement): string[] =>
    Array.from(menu.querySelectorAll<HTMLLabelElement>('.filter-choices label')).map(
      (label) => `${label.textContent?.trim()}: ${label.querySelector('input')?.checked ? 'ticked' : 'clear'}`,
    );
  const tick = (menu: HTMLElement, name: string): void => {
    const label = Array.from(menu.querySelectorAll<HTMLLabelElement>('.filter-choices label')).find(
      (candidate) => candidate.textContent?.trim() === name,
    );
    const box = label?.querySelector('input');
    if (!box) {
      throw new Error(`no ${name} to tick`);
    }
    box.checked = !box.checked;
    box.dispatchEvent(new Event('change'));
    fixture.detectChanges();
  };

  it("a column whose field takes fixed values offers their names to pick, and sends the picked name's value", async () => {
    await create({}, statuses);
    const menu = await openMenu(3);
    expect(controls(menu)).toEqual([]);
    expect(picked(menu)).toEqual({
      offered: ['Choose a value', 'Claimed', 'On hold', 'Open'],
      chosen: 'Choose a value',
    });
    pick(menu, 'On hold');
    expect(emitted).toBeUndefined();
    await apply(menu);
    expect(emitted).toEqual([{ field: 'statusId', operator: 'eq', value: 'on_hold' }]);
  });

  it('a list on such a column is ticked by name, and sends the values in the order the menu offers them', async () => {
    await create({}, statuses);
    const menu = await openMenu(3);
    choose(menu, 'in');
    expect(controls(menu)).toEqual(['checkbox', 'checkbox', 'checkbox']);
    expect(ticks(menu)).toEqual(['Claimed: clear', 'On hold: clear', 'Open: clear']);
    tick(menu, 'Open');
    tick(menu, 'Claimed');
    expect(ticks(menu)).toEqual(['Claimed: ticked', 'On hold: clear', 'Open: ticked']);
    await apply(menu);
    expect(emitted).toEqual([{ field: 'statusId', operator: 'in', value: 'claimed,open' }]);
  });

  it('a new operator keeps a picked name where the next control can show it, and starts over where it cannot', async () => {
    await create({}, statuses);
    const menu = await openMenu(3);
    pick(menu, 'Open');
    choose(menu, 'ne');
    expect(picked(menu).chosen).toBe('Open');
    choose(menu, 'notin');
    expect(ticks(menu)).toEqual(['Claimed: clear', 'On hold: clear', 'Open: ticked']);
    tick(menu, 'Claimed');
    choose(menu, 'eq');
    expect(picked(menu).chosen).toBe('Choose a value');
    await apply(menu);
    expect(emitted).toBeUndefined();
  });

  it("tells the page which column's filter menu opened, each time one opens", async () => {
    await create({}, statuses);
    const opened: string[] = [];
    fixture.componentInstance.filterMenuOpened.subscribe((id) => opened.push(id));
    await openMenu(3);
    await closeMenu();
    await openMenu(2);
    await closeMenu();
    await openMenu(3);
    expect(opened).toEqual(['statusId', 'title', 'statusId']);
  });

  it('a pick shows the name of the filter the list was asked with, and Choose a value takes it away', async () => {
    await create({}, statuses);
    fixture.componentRef.setInput('filters', [{ field: 'statusId', operator: 'eq', value: 'open' }]);
    fixture.detectChanges();
    const menu = await openMenu(3);
    expect(picked(menu).chosen).toBe('Open');
    pick(menu, 'Choose a value');
    await apply(menu);
    expect(emitted).toEqual([]);
  });
});

// Every cell of the grid is one line, and a text wider than its column ends in an
// ellipsis. The grid offers the whole text in the tooltip while the pointer or the
// keyboard's focus is on a text that is cut short, and nothing where the text fits. It
// measures when the pointer or the focus arrives; jsdom lays nothing out, so each case
// says how wide a text is and how wide the box that holds it.
describe('a text cut short', () => {
  let fixture: ComponentFixture<AppGridComponent>;
  let element: HTMLElement;

  const notes = 'Hold at the outer marker until the convoy clears, then follow the tender in on the night side.';
  const notesHeader = 'Notes the dispatcher left for the next shift';

  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [AppGridComponent],
      providers: [provideResourceTesting()],
    }).compileComponents();
    fixture = TestBed.createComponent(AppGridComponent);
    fixture.componentRef.setInput('rowData', [
      { callSign: 'Anvil 1', notes, cleared: true },
      { callSign: 'Anvil 2', notes: 'None', cleared: false },
    ]);
    fixture.componentRef.setInput('columnDefs', [
      { id: 'callSign', wraps: false },
      { id: 'notes', header: notesHeader, wraps: false },
      { id: 'cleared', wraps: false },
    ]);
    fixture.detectChanges();
    element = fixture.nativeElement as HTMLElement;
  });

  const settle = async (): Promise<void> => {
    fixture.detectChanges();
    await fixture.whenStable();
    await new Promise((resolve) => setTimeout(resolve, 0));
    fixture.detectChanges();
  };
  const cell = (row: number, column: number): HTMLElement => {
    return element.querySelectorAll<HTMLElement>('tr.impulse-row')[row].querySelectorAll<HTMLElement>('td.data-col')[
      column
    ];
  };
  const header = (column: number): HTMLElement => {
    return element.querySelectorAll<HTMLElement>('th .col-header')[column];
  };
  /** Says how wide the text is and how wide the box that holds it, as a browser's layout would. */
  const measured = (text: HTMLElement, textWidth: number, boxWidth: number): HTMLElement => {
    Object.defineProperty(text, 'scrollWidth', { configurable: true, value: textWidth });
    Object.defineProperty(text, 'clientWidth', { configurable: true, value: boxWidth });
    return text;
  };
  const pointerOnto = async (target: HTMLElement): Promise<void> => {
    target.dispatchEvent(new MouseEvent('mouseover', { bubbles: true }));
    await settle();
  };
  const pointerOff = async (target: HTMLElement, onto: Element | null = null): Promise<void> => {
    target.dispatchEvent(new MouseEvent('mouseout', { bubbles: true, relatedTarget: onto }));
    await settle();
  };
  const tooltipSurface = (): HTMLElement | null => {
    return document.body.querySelector<HTMLElement>(
      '.cdk-overlay-container .mat-mdc-tooltip-show .mat-mdc-tooltip-surface',
    );
  };
  /** The words of the tooltip that is open, null while none is. */
  const tooltip = (): string | null => {
    return tooltipSurface()?.textContent?.trim() ?? null;
  };
  /** The browser's next frame, in which a text the focus arrived on is offered. */
  const nextFrame = async (): Promise<void> => {
    await new Promise<void>((resolve) => {
      requestAnimationFrame(() => {
        resolve();
      });
    });
    await settle();
  };

  it('a cell whose text is wider than its column offers the whole text while the pointer is on it', async () => {
    const cut = measured(cell(0, 1), 620, 180);
    await pointerOnto(cut);
    expect(tooltip()).toBe(notes);

    await pointerOff(cut);
    expect(tooltip()).toBeNull();
  });

  it('a cell whose text fits offers nothing', async () => {
    await pointerOnto(measured(cell(1, 1), 40, 180));
    expect(tooltip()).toBeNull();

    await pointerOnto(measured(cell(0, 0), 180, 180));
    expect(tooltip()).toBeNull();
  });

  it('measures when the pointer arrives, so a column made wider or narrower is followed', async () => {
    const text = measured(cell(0, 1), 620, 700);
    await pointerOnto(text);
    expect(tooltip()).toBeNull();
    await pointerOff(text);

    measured(text, 620, 180);
    await pointerOnto(text);
    expect(tooltip()).toBe(notes);
    await pointerOff(text);

    measured(text, 620, 700);
    await pointerOnto(text);
    expect(tooltip()).toBeNull();
  });

  it('moves from one cut-short cell to the next, and closes on a cell that fits', async () => {
    const first = measured(cell(0, 1), 620, 180);
    const second = measured(cell(1, 0), 90, 48);
    await pointerOnto(first);
    expect(tooltip()).toBe(notes);

    first.dispatchEvent(new MouseEvent('mouseout', { bubbles: true, relatedTarget: second }));
    await pointerOnto(second);
    expect(tooltip()).toBe('Anvil 2');

    second.dispatchEvent(new MouseEvent('mouseout', { bubbles: true, relatedTarget: cell(1, 1) }));
    await pointerOnto(cell(1, 1));
    expect(tooltip()).toBeNull();
  });

  it('stays open while the pointer goes onto the tooltip, so a long text can be read', async () => {
    const cut = measured(cell(0, 1), 620, 180);
    await pointerOnto(cut);
    const surface = tooltipSurface();
    expect(surface).not.toBeNull();

    await pointerOff(cut, surface);
    expect(tooltip()).toBe(notes);
  });

  it('closes when the table scrolls under it, and the next move of the pointer offers what it is on then', async () => {
    const cut = measured(cell(0, 1), 620, 180);
    await pointerOnto(cut);
    expect(tooltip()).toBe(notes);

    element.querySelector('.impulse-grid-scroll')?.dispatchEvent(new Event('scroll'));
    await settle();
    expect(tooltip()).toBeNull();

    // The same cell is still under the pointer, so the browser announces no arrival.
    cut.dispatchEvent(new MouseEvent('mousemove', { bubbles: true }));
    await settle();
    expect(tooltip()).toBe(notes);
  });

  it('hears one move of the pointer after a scroll that closed the tooltip, and no other', async () => {
    const cut = measured(cell(0, 1), 620, 180);
    const move = async (): Promise<void> => {
      cut.dispatchEvent(new MouseEvent('mousemove', { bubbles: true }));
      await settle();
    };
    const scroll = async (): Promise<void> => {
      element.querySelector('.impulse-grid-scroll')?.dispatchEvent(new Event('scroll'));
      await settle();
    };

    // A move with no scroll before it is not heard.
    await move();
    expect(tooltip()).toBeNull();

    // A scroll that closed nothing listens for nothing.
    await scroll();
    await move();
    expect(tooltip()).toBeNull();

    // The one move after a scroll that closed the tooltip is heard, and the next is not.
    await pointerOnto(cut);
    await scroll();
    await move();
    expect(tooltip()).toBe(notes);
    await pointerOff(cut);
    await move();
    expect(tooltip()).toBeNull();
  });

  describe('under the keyboard', () => {
    /** The rows drawn again, as after a read. */
    const drawnAgain = async (): Promise<void> => {
      fixture.componentRef.setInput('rowData', [...(fixture.componentInstance.rowData() as RecordData[])]);
      await settle();
    };
    /** A key pressed with the focus somewhere on the page, outside the list. */
    const press = async (key: string): Promise<void> => {
      document.body.dispatchEvent(new KeyboardEvent('keydown', { key, bubbles: true }));
      await settle();
    };
    /** A text measured as `measured` says, that counts how often its width is asked for. */
    const watched = (text: HTMLElement, textWidth: number, boxWidth: number): { looks: number } => {
      const seen = { looks: 0 };
      Object.defineProperty(text, 'scrollWidth', {
        configurable: true,
        get: (): number => {
          seen.looks++;
          return textWidth;
        },
      });
      Object.defineProperty(text, 'clientWidth', { configurable: true, value: boxWidth });
      return seen;
    };

    it('a cell is a stop of the Tab key where its text is cut, and no stop where it fits or draws its value, once the key is pressed', async () => {
      measured(cell(0, 1), 620, 180);
      measured(cell(1, 1), 40, 180);
      // A yes-or-no cell draws a mark: it has no text to cut, however narrow it is.
      measured(cell(0, 2), 620, 20);
      await drawnAgain();
      // Drawn, and the Tab key not pressed: no cell is a stop, and another key makes none.
      expect(cell(0, 1).hasAttribute('tabindex')).toBe(false);
      await press('ArrowDown');
      expect(cell(0, 1).hasAttribute('tabindex')).toBe(false);

      await press('Tab');
      expect(cell(0, 1).getAttribute('tabindex')).toBe('0');
      expect(cell(1, 1).hasAttribute('tabindex')).toBe(false);
      expect(cell(0, 0).hasAttribute('tabindex')).toBe(false);
      expect(cell(0, 2).hasAttribute('tabindex')).toBe(false);
    });

    it('looks at no cell when the list is drawn, at each once when the Tab key is pressed, and not again until what the list draws has changed', async () => {
      const seen = watched(cell(0, 1), 620, 180);
      await drawnAgain();
      expect(seen.looks).toBe(0);

      await press('Tab');
      expect(seen.looks).toBe(1);
      await press('Tab');
      await press('Tab');
      expect(seen.looks).toBe(1);

      await drawnAgain();
      expect(seen.looks).toBe(1);
      await press('Tab');
      expect(seen.looks).toBe(2);
    });

    it('looks again once a column has been dragged to another width', async () => {
      const seen = watched(cell(0, 1), 620, 180);
      await press('Tab');
      expect(seen.looks).toBe(1);

      const handle = element.querySelectorAll<HTMLElement>('thead th.data-col')[1].querySelector('.resize-handle');
      handle?.dispatchEvent(new MouseEvent('mousedown', { bubbles: true, clientX: 400 }));
      document.dispatchEvent(new MouseEvent('mousemove', { clientX: 900 }));
      document.dispatchEvent(new MouseEvent('mouseup'));
      await settle();
      expect(seen.looks).toBe(1);

      await press('Tab');
      expect(seen.looks).toBe(2);
    });

    it('a cut cell takes the focus and shows its text whole there, as under the pointer', async () => {
      const cut = measured(cell(0, 1), 620, 180);
      await press('Tab');

      cut.focus();
      expect(document.activeElement).toBe(cut);
      cut.dispatchEvent(new FocusEvent('focusin', { bubbles: true }));
      await nextFrame();
      expect(tooltip()).toBe(notes);

      cut.dispatchEvent(new FocusEvent('focusout', { bubbles: true }));
      await settle();
      expect(tooltip()).toBeNull();
    });

    it('a cell is no stop any more once its text fits', async () => {
      const text = measured(cell(0, 1), 620, 180);
      await press('Tab');
      expect(text.getAttribute('tabindex')).toBe('0');

      measured(text, 620, 700);
      await drawnAgain();
      await press('Tab');
      expect(text.hasAttribute('tabindex')).toBe(false);
    });
  });

  describe('the anchor the tooltip is hung on', () => {
    const box = (left: number, top: number, width: number, height: number): DOMRect => {
      return { left, top, width, height, right: left + width, bottom: top + height } as DOMRect;
    };
    const anchor = (): HTMLElement => {
      return element.querySelector('.cut-short-anchor') as HTMLElement;
    };
    /** The list's own box, which the anchor is placed in, and a cell's, as a browser's layout would give them. */
    const laidOut = (cut: HTMLElement, list: DOMRect, cellBox: DOMRect): void => {
      const host = element.querySelector('.impulse-grid-host') as HTMLElement;
      // jsdom lays nothing out, so it knows no box an element is positioned in.
      Object.defineProperty(anchor(), 'offsetParent', { configurable: true, value: host });
      host.getBoundingClientRect = (): DOMRect => list;
      // The list's box has a line of a pixel around it, and what it holds lies inside the line.
      Object.defineProperty(host, 'clientLeft', { configurable: true, value: 1 });
      Object.defineProperty(host, 'clientTop', { configurable: true, value: 1 });
      Object.defineProperty(host, 'clientWidth', { configurable: true, value: list.width - 2 });
      Object.defineProperty(host, 'clientHeight', { configurable: true, value: list.height - 2 });
      cut.getBoundingClientRect = (): DOMRect => cellBox;
    };
    const placed = (): string[] => {
      const style = anchor().style;
      return [style.left, style.top, style.width, style.height];
    };

    it('is laid over the text, in the list', async () => {
      const cut = measured(cell(0, 1), 620, 180);
      laidOut(cut, box(20, 100, 336, 400), box(120, 150, 180, 49));
      await pointerOnto(cut);

      expect(tooltip()).toBe(notes);
      expect(placed()).toEqual(['99px', '49px', '180px', '49px']);
    });

    it("is laid over no more of a text than is inside the list: a cell the list has partly scrolled out of view is offered over the part in view, and the anchor never reaches past the list's edge", async () => {
      const cut = measured(cell(0, 1), 620, 180);
      // The cell starts 40 before the list's right edge, 39 before the inside of its line,
      // and runs 140 past it.
      laidOut(cut, box(20, 100, 336, 400), box(316, 150, 180, 49));
      await pointerOnto(cut);

      expect(tooltip()).toBe(notes);
      expect(placed()).toEqual(['295px', '49px', '39px', '49px']);
      const [left, , width] = placed().map((length) => parseFloat(length));
      expect(left + width).toBeLessThanOrEqual(334);
    });

    it('is laid over the part in view of a text the list has scrolled out of view at its left edge', async () => {
      const cut = measured(cell(0, 1), 620, 180);
      // The cell starts 30 before the inside of the list's line and runs 150 into it.
      laidOut(cut, box(20, 100, 336, 400), box(-9, 150, 180, 49));
      await pointerOnto(cut);

      expect(tooltip()).toBe(notes);
      expect(placed()).toEqual(['0px', '49px', '150px', '49px']);
    });

    it('lies in a box that clips what it holds and is never scrolled, by a script or by the browser bringing something into view', () => {
      const sheet = Array.from(document.querySelectorAll('style'))
        .map((style) => style.textContent ?? '')
        .join('\n');
      const host = Array.from(sheet.matchAll(/([^{}]+)\{([^{}]*)\}/g))
        .filter(([, selector]) => selector.trim().startsWith('.impulse-grid-host') && !selector.trim().includes(' '))
        .map(([, , declarations]) => declarations)
        .join('\n');
      expect(host).toContain('overflow: clip');
      expect(host).not.toContain('overflow: hidden');
    });

    it('is taken back to nothing once the tooltip has closed and faded, so it is not left where the list may no longer be', async () => {
      const cut = measured(cell(0, 1), 620, 180);
      laidOut(cut, box(20, 100, 336, 400), box(120, 150, 180, 49));
      await pointerOnto(cut);
      await pointerOff(cut);

      // While the tooltip fades it stays where it was hung.
      expect(placed()).toEqual(['99px', '49px', '180px', '49px']);
      await new Promise((resolve) => setTimeout(resolve, 260));
      expect(placed()).toEqual(['0px', '0px', '0px', '0px']);
    });

    it('is kept where a text is offered again before the wait is over', async () => {
      const cut = measured(cell(0, 1), 620, 180);
      laidOut(cut, box(20, 100, 336, 400), box(120, 150, 180, 49));
      await pointerOnto(cut);
      await pointerOff(cut);
      await pointerOnto(cut);
      await new Promise((resolve) => setTimeout(resolve, 260));

      expect(tooltip()).toBe(notes);
      expect(placed()).toEqual(['99px', '49px', '180px', '49px']);
    });
  });

  describe('a cell that draws a list a line each', () => {
    const lines = ['Disabled', 'Also in another sector'];
    const quiet = ['Must change password', 'Also in another sector'];

    beforeEach(() => {
      fixture.componentRef.setInput('rowData', [
        { callSign: 'Anvil 1', state: lines },
        { callSign: 'Anvil 2', state: quiet },
      ]);
      fixture.componentRef.setInput('columnDefs', [
        { id: 'callSign', wraps: false },
        { id: 'state', lines: true, wraps: false },
      ]);
      fixture.detectChanges();
    });

    /** The line at `index` of the State cell of row `row`. */
    const lineOf = (row: number, index: number): HTMLElement => {
      return cell(row, 1).querySelectorAll<HTMLElement>('.cell-line')[index];
    };
    /** A key pressed with the focus somewhere on the page, outside the list. */
    const press = async (key: string): Promise<void> => {
      document.body.dispatchEvent(new KeyboardEvent('keydown', { key, bubbles: true }));
      await settle();
    };

    it('offers its lines whole, a comma between them, while the pointer is on a line that is cut and on one that fits', async () => {
      const fits = measured(lineOf(0, 0), 60, 136);
      const cut = measured(lineOf(0, 1), 160, 136);
      await pointerOnto(cut);
      expect(tooltip()).toBe('Disabled, Also in another sector');

      cut.dispatchEvent(new MouseEvent('mouseout', { bubbles: true, relatedTarget: fits }));
      await pointerOnto(fits);
      expect(tooltip()).toBe('Disabled, Also in another sector');

      await pointerOff(fits);
      expect(tooltip()).toBeNull();
    });

    it('offers nothing while every line fits, and its lines once one of them is cut', async () => {
      const first = measured(lineOf(1, 0), 150, 200);
      measured(lineOf(1, 1), 160, 200);
      await pointerOnto(first);
      expect(tooltip()).toBeNull();
      await pointerOnto(cell(1, 1));
      expect(tooltip()).toBeNull();

      measured(lineOf(1, 0), 150, 136);
      measured(lineOf(1, 1), 160, 136);
      await pointerOnto(first);
      expect(tooltip()).toBe('Must change password, Also in another sector');
    });

    it('is a stop of the Tab key where a line is cut, and no stop where every line fits', async () => {
      measured(lineOf(0, 0), 60, 136);
      measured(lineOf(0, 1), 160, 136);
      measured(lineOf(1, 0), 150, 200);
      measured(lineOf(1, 1), 160, 200);

      await press('Tab');
      expect(cell(0, 1).getAttribute('tabindex')).toBe('0');
      expect(cell(1, 1).hasAttribute('tabindex')).toBe(false);
    });

    it('takes the focus where a line is cut and shows its lines whole there, as under the pointer', async () => {
      measured(lineOf(0, 0), 60, 136);
      measured(lineOf(0, 1), 160, 136);
      await press('Tab');

      const held = cell(0, 1);
      held.focus();
      expect(document.activeElement).toBe(held);
      held.dispatchEvent(new FocusEvent('focusin', { bubbles: true }));
      await nextFrame();
      expect(tooltip()).toBe('Disabled, Also in another sector');

      held.dispatchEvent(new FocusEvent('focusout', { bubbles: true }));
      await settle();
      expect(tooltip()).toBeNull();
    });
  });

  describe('where the whole pixels call it a fit', () => {
    // jsdom has no measure of a text's own width; a browser's is put in its place.
    const ranges = Range.prototype as { getBoundingClientRect?: () => DOMRect };
    const widthOfText = (width: number): void => {
      ranges.getBoundingClientRect = (): DOMRect => {
        return { width } as DOMRect;
      };
    };
    /**
     * A cell the browser reports as 222 pixels wide, 12 of them padding on each side, and
     * its text as no wider: room for a text of 198 by the whole pixels, and of 197.6 in a
     * cell that is 221.6 wide before the browser rounds it.
     */
    const fitted = (text: HTMLElement): HTMLElement => {
      text.style.whiteSpace = 'nowrap';
      text.style.paddingLeft = '12px';
      text.style.paddingRight = '12px';
      return measured(text, 222, 222);
    };

    const own = ranges.getBoundingClientRect;

    afterEach(() => {
      if (own) {
        ranges.getBoundingClientRect = own;
      } else {
        delete ranges.getBoundingClientRect;
      }
    });

    it('a text a fraction of a pixel too wide is cut all the same, and offered', async () => {
      widthOfText(197.8);
      await pointerOnto(fitted(cell(0, 1)));
      expect(tooltip()).toBe(notes);
    });

    it('a text more than a pixel short of its box offers nothing', async () => {
      widthOfText(196.9);
      await pointerOnto(fitted(cell(0, 1)));
      expect(tooltip()).toBeNull();
    });

    it('a text that wraps is not a one-line text cut short', async () => {
      widthOfText(197.8);
      const wrapped = fitted(cell(0, 1));
      wrapped.style.whiteSpace = 'normal';
      await pointerOnto(wrapped);
      expect(tooltip()).toBeNull();
    });
  });

  it('a heading offers nothing, however it measures', async () => {
    const heading = measured(header(1), 300, 96);
    await pointerOnto(heading);
    expect(tooltip()).toBeNull();

    const button = heading.closest('button');
    expect(button).not.toBeNull();
    button?.dispatchEvent(new FocusEvent('focusin', { bubbles: true }));
    await nextFrame();
    expect(tooltip()).toBeNull();
  });

  it('offers what the focus arrived on once the scroll that brings it into view is over, so that scroll does not close it', async () => {
    const cut = measured(cell(0, 1), 620, 180);
    // The focus lands on a cell out of view: the list scrolls it into view at once.
    cut.dispatchEvent(new FocusEvent('focusin', { bubbles: true }));
    element.querySelector('.impulse-grid-scroll')?.dispatchEvent(new Event('scroll'));
    await nextFrame();
    expect(tooltip()).toBe(notes);
  });

  it('offers nothing for a focus that has left before its frame came', async () => {
    const cut = measured(cell(0, 1), 620, 180);
    cut.dispatchEvent(new FocusEvent('focusin', { bubbles: true }));
    cut.dispatchEvent(new FocusEvent('focusout', { bubbles: true }));
    await nextFrame();
    expect(tooltip()).toBeNull();
  });

  it("an empty list's sentence offers nothing, however it measures", async () => {
    const refusal = 'You do not have permission to see this list. The sector keeps its roster to its own marshal.';
    fixture.componentRef.setInput('rowData', []);
    fixture.componentRef.setInput('emptyMessage', refusal);
    fixture.detectChanges();
    const words = element.querySelector('tr.no-records-row td .impulse-grid-across') as HTMLElement;
    expect(words.textContent?.trim()).toBe(refusal);

    await pointerOnto(measured(words, 560, 296));
    expect(tooltip()).toBeNull();
  });

  describe('a column that wraps', () => {
    /** The same columns, none of them marked not to wrap. */
    const wrapping = [{ id: 'callSign' }, { id: 'notes', header: notesHeader }, { id: 'cleared' }];
    /** The Tab key pressed with the focus somewhere on the page, outside the list. */
    const tab = async (): Promise<void> => {
      document.body.dispatchEvent(new KeyboardEvent('keydown', { key: 'Tab', bubbles: true }));
      await settle();
    };
    /** The cells that are stops of the Tab key. */
    const stops = (): HTMLElement[] => {
      return Array.from(element.querySelectorAll<HTMLElement>('tr.impulse-row td[tabindex]'));
    };

    it('a cell of a column that wraps offers nothing and is no stop, however it measures', async () => {
      fixture.componentRef.setInput('columnDefs', wrapping);
      await settle();
      const long = measured(cell(0, 1), 620, 180);
      await pointerOnto(long);
      expect(tooltip()).toBeNull();

      await tab();
      expect(stops()).toEqual([]);
    });

    it('a cell loses its stop when its column wraps again', async () => {
      measured(cell(0, 1), 620, 180);
      await tab();
      expect(cell(0, 1).getAttribute('tabindex')).toBe('0');

      fixture.componentRef.setInput('columnDefs', wrapping);
      await settle();
      measured(cell(0, 1), 620, 180);
      await tab();
      expect(cell(0, 1).hasAttribute('tabindex')).toBe(false);
      expect(stops()).toEqual([]);
    });
  });

  it('offers nothing for a cell that draws its value: the check of a yes is not a text', async () => {
    // The check is an icon font's ligature, so the cell's text is the icon's name.
    await pointerOnto(measured(cell(0, 2), 60, 20));
    expect(tooltip()).toBeNull();
  });

  it('leaves a table inside one of its cells to that table', async () => {
    const inner = document.createElement('table');
    inner.innerHTML = '<tbody><tr><td>Inner text that is cut short</td></tr></tbody>';
    const holder = cell(1, 1);
    holder.appendChild(inner);
    const innerCell = inner.querySelector('td') as HTMLElement;

    await pointerOnto(measured(innerCell, 300, 96));
    expect(tooltip()).toBeNull();
  });
});

/**
 * The control a screen reader announces under the role with the name: a button or a link
 * whose accessible name is the words given. The name is the control's `aria-label`, else
 * the text it holds that is not hidden from assistive technology.
 */
const byRole = (root: HTMLElement, role: 'button' | 'link', name: string): HTMLElement | undefined => {
  const heard = (node: Element): string => {
    return Array.from(node.childNodes)
      .map((child) => {
        if (!(child instanceof Element)) {
          return child.textContent ?? '';
        }
        return child.getAttribute('aria-hidden') === 'true' ? '' : (child.getAttribute('aria-label') ?? heard(child));
      })
      .join('');
  };
  return Array.from(root.querySelectorAll<HTMLElement>(role === 'button' ? 'button' : 'a[href]')).find((control) => {
    return (control.getAttribute('aria-label') ?? heard(control)).trim() === name;
  });
};

// A row's button is an icon alone, and Material hides an icon from assistive technology,
// so the button's label is its accessible name: a screen reader announces "View, link"
// and "Delete, button", not an unnamed control. The label is the tooltip too.
describe("a row's buttons", () => {
  let fixture: ComponentFixture<AppGridComponent>;
  let element: HTMLElement;
  let deleted: unknown[];

  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [AppGridComponent],
      providers: [provideResourceTesting()],
    }).compileComponents();
    fixture = TestBed.createComponent(AppGridComponent);
    deleted = [];
    fixture.componentRef.setInput('rowData', [
      { id: 'm-1', name: 'Anvil run', opensAt: '/sectors/anvil/missions/m-1' },
    ]);
    fixture.componentRef.setInput('columnDefs', [
      { id: 'name' },
      {
        id: 'view',
        hideHeader: true,
        buttonConfig: { label: 'View', icon: 'arrow_forward', viewRoute: 'missions', actionType: 'link' },
      },
      {
        id: 'open',
        hideHeader: true,
        buttonConfig: { label: 'Open in its sector', icon: 'arrow_forward', linkField: 'opensAt', actionType: 'link' },
      },
      {
        id: 'delete',
        hideHeader: true,
        buttonConfig: {
          label: 'Delete',
          icon: 'delete',
          actionType: 'function',
          action: (row: unknown): void => {
            deleted.push(row);
          },
        },
      },
    ]);
    fixture.detectChanges();
    element = fixture.nativeElement as HTMLElement;
  });

  it('a link to the row by a route is found by its label', () => {
    expect(byRole(element, 'link', 'View')?.getAttribute('href')).toBe('/missions/m-1');
  });

  it('a link the row carries is found by its label', () => {
    expect(byRole(element, 'link', 'Open in its sector')?.getAttribute('href')).toBe('/sectors/anvil/missions/m-1');
  });

  it('a button that runs a function is found by its label, and runs it with the row', () => {
    const button = byRole(element, 'button', 'Delete');
    expect(button).toBeDefined();
    button?.click();
    expect(deleted).toEqual([{ id: 'm-1', name: 'Anvil run', opensAt: '/sectors/anvil/missions/m-1' }]);
  });
});

// A column that opens its row draws its words as the row's link, to the address the list
// wrote on the display row under the column's link key; a row with no address, and a cell
// with no words, draw the words alone.
describe('a column that opens its row', () => {
  let fixture: ComponentFixture<AppGridComponent>;
  let element: HTMLElement;

  const notes = 'Hold at the outer marker until the convoy clears, then follow the tender in on the night side.';

  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [AppGridComponent],
      providers: [provideResourceTesting()],
    }).compileComponents();
    fixture = TestBed.createComponent(AppGridComponent);
    fixture.componentRef.setInput('rowData', [
      { id: 'p-1', name: 'Armorer Arlo', notes, [linkCellKey('name')]: '/crew-accounts/p-1' },
      { id: 'p-2', name: 'Rigger Rook', notes: 'None' },
      { id: 'p-3', name: '', notes: 'None', [linkCellKey('name')]: '/crew-accounts/p-3' },
    ]);
    fixture.componentRef.setInput('columnDefs', [{ id: 'name', opensRow: true }, { id: 'notes' }]);
    fixture.detectChanges();
    element = fixture.nativeElement as HTMLElement;
  });

  /** The name's cell of each row, in order. */
  const nameCells = (): HTMLElement[] => {
    return Array.from(element.querySelectorAll<HTMLElement>('tr.impulse-row')).map(
      (row) => row.querySelector('td.data-col') as HTMLElement,
    );
  };

  it("draws a row's words as the link to the address the row carries, found by its words", () => {
    const link = byRole(element, 'link', 'Armorer Arlo');

    expect(link?.getAttribute('href')).toBe('/crew-accounts/p-1');
    expect(link?.classList.contains('cell-link')).toBe(true);
    // The link is the cell's one element: the cell is read and cut short by its words.
    expect(nameCells()[0].children).toHaveLength(1);
  });

  it('draws the words alone in a row that carries no address', () => {
    expect(byRole(element, 'link', 'Rigger Rook')).toBeUndefined();
    expect(nameCells()[1].textContent?.trim()).toBe('Rigger Rook');
    expect(nameCells()[1].children).toHaveLength(0);
  });

  it('draws no link in a cell with no words', () => {
    expect(nameCells()[2].querySelector('a')).toBeNull();
    expect(element.querySelectorAll('a.cell-link')).toHaveLength(1);
  });

  describe('cut short', () => {
    const settle = async (): Promise<void> => {
      fixture.detectChanges();
      await fixture.whenStable();
      await new Promise((resolve) => setTimeout(resolve, 0));
      fixture.detectChanges();
    };

    // A text is cut short only in a column marked not to wrap.
    beforeEach(() => {
      fixture.componentRef.setInput('columnDefs', [
        { id: 'name', opensRow: true, wraps: false },
        { id: 'notes', wraps: false },
      ]);
      fixture.detectChanges();
    });
    /** Says how wide the text is and how wide the box that holds it, as a browser's layout would. */
    const measured = (text: HTMLElement, textWidth: number, boxWidth: number): HTMLElement => {
      Object.defineProperty(text, 'scrollWidth', { configurable: true, value: textWidth });
      Object.defineProperty(text, 'clientWidth', { configurable: true, value: boxWidth });
      return text;
    };
    /** The words of the tooltip that is open, null while none is. */
    const tooltip = (): string | null => {
      return (
        document.body
          .querySelector<HTMLElement>('.cdk-overlay-container .mat-mdc-tooltip-show .mat-mdc-tooltip-surface')
          ?.textContent?.trim() ?? null
      );
    };
    /** The browser's next frame, in which a text the focus arrived on is offered. */
    const nextFrame = async (): Promise<void> => {
      await new Promise<void>((resolve) => {
        requestAnimationFrame(() => {
          resolve();
        });
      });
      await settle();
    };
    /** The Tab key pressed with the focus somewhere on the page, outside the list. */
    const tab = async (): Promise<void> => {
      document.body.dispatchEvent(new KeyboardEvent('keydown', { key: 'Tab', bubbles: true }));
      await settle();
    };
    const link = (): HTMLElement => {
      return nameCells()[0].querySelector('a.cell-link') as HTMLElement;
    };

    it('shows its whole words while the pointer is on its link', async () => {
      measured(nameCells()[0], 620, 48);

      link().dispatchEvent(new MouseEvent('mouseover', { bubbles: true }));
      await settle();

      expect(tooltip()).toBe('Armorer Arlo');
    });

    it('shows its whole words when its link takes the focus', async () => {
      measured(nameCells()[0], 620, 48);

      link().focus();
      link().dispatchEvent(new FocusEvent('focusin', { bubbles: true }));
      await nextFrame();

      expect(tooltip()).toBe('Armorer Arlo');
    });

    it('is no stop of the Tab key, since its link is, where a cut cell of words alone is one', async () => {
      const words = (row: number): HTMLElement => {
        return element.querySelectorAll('tr.impulse-row')[row].querySelectorAll<HTMLElement>('td.data-col')[1];
      };
      measured(nameCells()[0], 620, 48);
      measured(words(0), 620, 180);

      await tab();

      expect(nameCells()[0].hasAttribute('tabindex')).toBe(false);
      expect(words(0).getAttribute('tabindex')).toBe('0');
    });
  });
});

// A list drawn a line each, a link that opens nowhere, and an entry of a row's menu that
// only says something: what a page of groups and of a person's roles asks of the table.
describe('what a row says of a list, a missing key and a method it does not offer', () => {
  let fixture: ComponentFixture<AppGridComponent>;
  let element: HTMLElement;

  const draw = async (rows: RecordData[], columns: unknown[]): Promise<void> => {
    await TestBed.configureTestingModule({
      imports: [AppGridComponent],
      providers: [provideResourceTesting()],
    }).compileComponents();
    fixture = TestBed.createComponent(AppGridComponent);
    fixture.componentRef.setInput('rowData', rows);
    fixture.componentRef.setInput('columnDefs', columns);
    fixture.detectChanges();
    element = fixture.nativeElement as HTMLElement;
  };
  const cellsOf = (row: number): HTMLElement[] =>
    Array.from(
      element.querySelectorAll<HTMLElement>('tr.impulse-row')[row].querySelectorAll<HTMLElement>('td.data-col'),
    );

  it('draws a list a line each where its column says so, and one line of text otherwise', async () => {
    await draw(
      [
        { name: 'Night shift', roles: ['Reader', 'Warden in every sector'], tags: ['a', 'b'] },
        { name: 'Empty', roles: [], tags: [] },
      ],
      [{ id: 'name' }, { id: 'roles', lines: true }, { id: 'tags' }],
    );
    const lines = Array.from(cellsOf(0)[1].querySelectorAll<HTMLElement>('.cell-line')).map((line) =>
      line.textContent?.trim(),
    );
    expect(lines).toEqual(['Reader', 'Warden in every sector']);
    // A column that does not ask for lines draws its value as one text.
    expect(cellsOf(0)[2].querySelector('.cell-line')).toBeNull();
    // An empty list draws no line.
    expect(cellsOf(1)[1].querySelector('.cell-line')).toBeNull();
    expect(cellsOf(1)[1].textContent?.trim()).toBe('');
  });

  it('draws no link to a row whose key field is empty: the row opens nowhere', async () => {
    await draw(
      [
        { role: 'Reader', groupId: 'g-1' },
        { role: 'Warden', groupId: '' },
        { role: 'Scribe', groupId: null },
      ],
      [
        { id: 'role' },
        {
          id: 'view',
          hideHeader: true,
          buttonConfig: {
            label: 'View',
            icon: 'arrow_forward',
            viewRoute: 'groups',
            keyField: 'groupId',
            actionType: 'link',
          },
        },
      ],
    );
    const links = [0, 1, 2].map((row) => cellsOf(row)[1].querySelector('a')?.getAttribute('href') ?? null);
    expect(links).toEqual(['/groups/g-1', null, null]);
    // The key the column opens a row by is nothing for such a row, and for one that
    // carries no such field: never an empty text, which is a key to whoever reads it.
    const view = fixture.componentInstance.columnDefs()[1];
    const keys = [...fixture.componentInstance.rowData(), { role: 'Clerk' } as RecordData].map((row) =>
      fixture.componentInstance.linkKeyOf(row, view),
    );
    expect(keys).toEqual(['g-1', undefined, undefined, undefined]);
  });

  it("draws an entry that only says something grayed out in the row's menu, and runs nothing from it", async () => {
    const ran: string[] = [];
    await draw(
      [
        {
          name: 'Night shift',
          'actions:menu': [
            { id: 'Describe', label: 'Change the description', run: (): void => void ran.push('describe') },
            {
              id: 'Delete',
              label: '3 people and 2 roles',
              run: (): void => void ran.push('delete'),
              disabled: true,
            },
          ],
        } as unknown as RecordData,
      ],
      [
        { id: 'name' },
        {
          id: 'actions:menu',
          hideHeader: true,
          buttonConfig: { label: 'Actions', icon: 'more_vert', actionType: 'menu' },
        },
      ],
    );
    byRole(element, 'button', 'Actions')?.click();
    fixture.detectChanges();
    await fixture.whenStable();
    const entries = Array.from(document.querySelectorAll<HTMLButtonElement>('button.row-action'));
    expect(entries.map((entry) => [entry.textContent?.trim(), entry.disabled])).toEqual([
      ['Change the description', false],
      ['3 people and 2 roles', true],
    ]);
    expect(entries[1].classList.contains('row-action-says')).toBe(true);
    entries[1].click();
    entries[0].click();
    expect(ran).toEqual(['describe']);
  });

  // A row's menu draws a line above an entry whose group is not the one of the entry before
  // it: never above the first entry, and nowhere in a menu whose entries name no group.
  for (const tt of [
    {
      name: 'between two groups, where the group changes',
      groups: ['a', 'a', 'b'],
      want: ['One', 'Two', '-', 'Three'],
    },
    {
      name: 'nowhere where no entry names a group',
      groups: [undefined, undefined, undefined],
      want: ['One', 'Two', 'Three'],
    },
    {
      name: 'under a first entry alone in its group, and not above it',
      groups: ['a', 'b', 'b'],
      want: ['One', '-', 'Two', 'Three'],
    },
  ]) {
    it(`draws a line in a row's menu ${tt.name}`, async () => {
      const actions: RowAction[] = ['One', 'Two', 'Three'].map((label, index) => ({
        id: label,
        label,
        group: tt.groups[index],
        run: (): void => undefined,
      }));
      await draw(
        [{ name: 'Night shift', 'actions:menu': actions } as unknown as RecordData],
        [
          { id: 'name' },
          {
            id: 'actions:menu',
            hideHeader: true,
            buttonConfig: { label: 'Actions', icon: 'more_vert', actionType: 'menu' },
          },
        ],
      );
      byRole(element, 'button', 'Actions')?.click();
      fixture.detectChanges();
      await fixture.whenStable();
      const drawn = Array.from(document.querySelector('.mat-mdc-menu-content')?.children ?? []).map((child) =>
        child.tagName === 'MAT-DIVIDER' ? '-' : child.textContent?.trim(),
      );
      expect(drawn).toEqual(tt.want);
    });
  }
});

// A column keeps a readable width: the table is never narrower than its columns at the
// narrowest each is drawn, so a frame too narrow for them scrolls sideways, the frame and
// never the page, and the first column is then held at the left edge with the select and
// expand columns, while the widest of the other columns can be seen whole beside it; no
// second column is ever held. A list whose columns fit is drawn as it always was. jsdom lays nothing
// out and has no ResizeObserver, so each case says how wide the frame is, as the browser
// would report it.
describe('a list and the width of its frame', () => {
  const text = MIN_TEXT_COLUMN_WIDTH;
  const rows: RecordData[] = [
    { name: 'Commendations', description: 'Cites a pilot for a sortie flown well.', enabled: true, changedBy: 'ada' },
    { name: 'Debriefs', description: 'Files a debrief after each sortie.', enabled: false, changedBy: 'mo' },
    { name: 'Salvage', description: 'Lists what the salvage hold took in.', enabled: true, changedBy: 'ada' },
  ];
  // Three columns of text, one that declares its width, and a button column.
  const columns = [
    { id: 'name' },
    { id: 'description' },
    { id: 'enabled', width: 64 },
    { id: 'changedBy' },
    {
      id: 'history',
      hideHeader: true,
      buttonConfig: { label: 'History', icon: 'history', actionType: 'function', action: (): void => undefined },
    },
  ] as unknown as ColumnConfig[];
  const columnsAtTheirNarrowest = text + text + 64 + text + 66;
  // What a wide window leaves the list, and a phone held upright: one 390 wide, and one 360.
  const wide = 1226;
  const phone = 336;
  const smallPhone = 306;
  // The least frame in which the list with a select and an expand column holds its first
  // column: those two, the first column, and the widest of the others whole beside them.
  const holdsWithSelectAndExpand = 48 + 40 + text + text;

  /** A list with a select column and rows that expand, as a page that offers both hands them to the grid. */
  @Component({
    standalone: true,
    imports: [AppGridComponent],
    template: `
      <impulse-grid
        [rowData]="rows"
        [columnDefs]="columns"
        [rowKey]="key"
        selectionType="multiple"
        [enableRowExpansion]="true"
        [detailTemplate]="detail" />
      <ng-template #detail let-row>
        <p class="detail-words">More about {{ row.name }}</p>
      </ng-template>
    `,
  })
  class SelectAndExpandComponent {
    rows = rows;
    columns = columns;
    key = (row: RecordData): unknown => {
      return row['name'];
    };
  }

  /** The frames a ResizeObserver was asked to watch, each with the call that reports a new size, and the observer. */
  let watched: { frame: Element; report: () => void; by: FrameObserver }[];
  let element: HTMLElement;
  let detect: () => void;
  /** Hands the plain list an input, as its page would. */
  let give: (name: string, value: unknown) => void;
  /** Takes the list off the page. */
  let leave: () => void;
  const ground = document.body.style.backgroundColor;

  class FrameObserver {
    constructor(private readonly report: (entries: { target: Element; contentRect: DOMRectReadOnly }[]) => void) {}

    /** Watches the element: a report hands the observer the element's box as it is laid out then. */
    observe(frame: Element): void {
      watched.push({
        frame,
        report: (): void => {
          const contentRect = { width: frame.clientWidth, height: frame.clientHeight } as DOMRectReadOnly;
          this.report([{ target: frame, contentRect }]);
        },
        by: this,
      });
    }

    unobserve(): void {
      // Nothing to let go of: the specs end by forgetting every frame.
    }

    disconnect(): void {
      watched = watched.filter((entry) => entry.by !== this);
    }
  }

  beforeEach(async () => {
    watched = [];
    (globalThis as { ResizeObserver?: unknown }).ResizeObserver = FrameObserver;
    await TestBed.configureTestingModule({
      imports: [AppGridComponent, SelectAndExpandComponent],
      providers: [provideResourceTesting()],
    }).compileComponents();
  });

  afterEach(() => {
    delete (globalThis as { ResizeObserver?: unknown }).ResizeObserver;
    document.body.style.backgroundColor = ground;
    document.documentElement.removeAttribute('data-palette');
    document.body.removeAttribute('data-look');
    vi.restoreAllMocks();
  });

  const settle = async (fixture: ComponentFixture<unknown>): Promise<void> => {
    fixture.detectChanges();
    await fixture.whenStable();
    await new Promise((resolve) => setTimeout(resolve, 0));
    fixture.detectChanges();
  };
  const plain = async (data: RecordData[] = rows): Promise<AppGridComponent> => {
    const fixture = TestBed.createComponent(AppGridComponent);
    fixture.componentRef.setInput('rowData', data);
    fixture.componentRef.setInput('columnDefs', columns);
    element = fixture.nativeElement as HTMLElement;
    detect = (): void => fixture.detectChanges();
    give = (name, value): void => fixture.componentRef.setInput(name, value);
    leave = (): void => fixture.destroy();
    await settle(fixture);
    return fixture.componentInstance;
  };
  /**
   * What the list's stylesheet, as the page is given it, declares in the rules whose
   * selector names every one of `names` and none of `without`. For what jsdom cannot
   * answer as a computed style: a value read from a variable, a mixed color, a property
   * it does not know.
   */
  const declares = (names: string[], without: string[] = []): string => {
    const sheet = Array.from(document.querySelectorAll('style'))
      .map((style) => style.textContent ?? '')
      .join('\n');
    return Array.from(sheet.matchAll(/([^{}]+)\{([^{}]*)\}/g))
      .filter(([, selector]) => {
        return names.every((name) => selector.includes(name)) && without.every((name) => !selector.includes(name));
      })
      .map(([, , declarations]) => declarations)
      .join('\n');
  };
  const withSelectAndExpand = async (): Promise<void> => {
    const fixture = TestBed.createComponent(SelectAndExpandComponent);
    element = fixture.nativeElement as HTMLElement;
    detect = (): void => fixture.detectChanges();
    await settle(fixture);
  };
  const frame = (): HTMLElement => {
    return element.querySelector('.impulse-grid-scroll') as HTMLElement;
  };
  const table = (): HTMLElement => {
    return element.querySelector('table.impulse-grid-table') as HTMLElement;
  };
  /** The browser lays the frame out this wide and says so. */
  const frameIs = (width: number): void => {
    Object.defineProperty(frame(), 'clientWidth', { configurable: true, value: width });
    const reports = watched.filter((entry) => entry.frame === frame());
    expect(reports.length).toBeGreaterThan(0);
    reports.forEach((entry) => entry.report());
    detect();
  };
  const headers = (): HTMLElement[] => {
    return Array.from(element.querySelectorAll<HTMLElement>('thead th'));
  };
  const cells = (row: number): HTMLElement[] => {
    return Array.from(element.querySelectorAll<HTMLElement>('tr.impulse-row')[row].querySelectorAll('td'));
  };
  const held = (): boolean => {
    return frame().classList.contains('holds-first-column');
  };
  /** A person drags the column's edge from where it is to the right, by so many pixels. */
  const drag = (column: number, by: number): void => {
    const handle = element.querySelectorAll<HTMLElement>('thead th.data-col')[column].querySelector('.resize-handle');
    handle?.dispatchEvent(new MouseEvent('mousedown', { bubbles: true, clientX: 400 }));
    document.dispatchEvent(new MouseEvent('mousemove', { clientX: 400 + by }));
    document.dispatchEvent(new MouseEvent('mouseup'));
    detect();
  };

  describe('the narrowest a table is drawn', () => {
    it("is every column at its narrowest: a column of text at the library's width, a declared width as declared, a button column its own", async () => {
      await plain();
      expect(text).toBe(160);
      expect(table().style.minWidth).toBe(`${columnsAtTheirNarrowest}px`);
    });

    it('counts the select and expand columns, which keep their widths', async () => {
      await withSelectAndExpand();
      expect(table().style.minWidth).toBe(`${48 + 40 + columnsAtTheirNarrowest}px`);
      expect(headers().map((th) => th.style.width)).toEqual(['48px', '40px', '', '', '64px', '', '66px']);
    });

    it("follows a column a person dragged: the width they gave it is kept, over the library's and through a new page of rows", async () => {
      const grid = await plain();
      // jsdom measures the header as nothing wide, so the drag starts from nothing.
      drag(1, 220);
      expect(grid.widthFor(columns[1])).toBe(220);
      expect(headers()[1].style.width).toBe('220px');
      expect(table().style.minWidth).toBe(`${columnsAtTheirNarrowest - text + 220}px`);

      // Narrower than the library's width is the person's to choose too, down to the least a column goes.
      drag(1, -500);
      expect(headers()[1].style.width).toBe('48px');
      expect(table().style.minWidth).toBe(`${columnsAtTheirNarrowest - text + 48}px`);

      drag(1, 172);
      give('rowData', [rows[2]]);
      detect();
      frameIs(phone);
      frameIs(wide);
      expect(headers()[1].style.width).toBe('220px');
      expect(cells(0)[1].style.width).toBe('220px');
    });
  });

  describe('a list whose columns fit', () => {
    it('is drawn as it was: the table fills the frame, no column is given a width the page did not give it, nothing is held', async () => {
      await plain();
      const before = headers().map((th) => th.style.width);
      frameIs(wide);

      expect(headers().map((th) => th.style.width)).toEqual(before);
      expect(before).toEqual(['', '', '64px', '', '66px']);
      expect(held()).toBe(false);
      expect(getComputedStyle(table()).width).toBe('100%');
      expect(getComputedStyle(table()).borderCollapse).toBe('collapse');
      expect(getComputedStyle(cells(0)[0]).position).not.toBe('sticky');
    });

    it('fits to the pixel: a frame exactly as wide as the columns at their narrowest holds nothing, and one pixel less does', async () => {
      await plain();
      frameIs(columnsAtTheirNarrowest);
      expect(held()).toBe(false);
      frameIs(columnsAtTheirNarrowest - 1);
      expect(held()).toBe(true);
      frameIs(columnsAtTheirNarrowest);
      expect(held()).toBe(false);
    });

    it('holds nothing in a frame that is not laid out, which measures as nothing wide', async () => {
      await plain([]);
      frameIs(phone);
      expect(held()).toBe(true);
      // The list is inside something hidden: the browser reports no width at all.
      frameIs(0);
      expect(held()).toBe(false);
      expect((element.querySelector('.impulse-grid-across') as HTMLElement).style.width).toBe('');
    });

    it('holds nothing where nothing is measured, as in a spec of an application', async () => {
      delete (globalThis as { ResizeObserver?: unknown }).ResizeObserver;
      await plain();
      expect(watched).toEqual([]);
      expect(held()).toBe(false);
      expect(table().style.minWidth).toBe(`${columnsAtTheirNarrowest}px`);
    });
  });

  describe('a list drawn with its rows from the start, as a list in a dialog is', () => {
    it('is drawn for the width of its frame at its first drawing, before the browser reports any size', async () => {
      // The browser lays the frame out as wide as a phone leaves it, and reports a frame's
      // size only once it has drawn it: what is drawn before that report is what a person
      // sees for a frame.
      const laid = Object.getOwnPropertyDescriptor(HTMLElement.prototype, 'clientWidth');
      Object.defineProperty(HTMLElement.prototype, 'clientWidth', {
        configurable: true,
        get(this: HTMLElement): number {
          return this.classList.contains('impulse-grid-scroll') ? phone : 0;
        },
      });
      try {
        const fixture = TestBed.createComponent(AppGridComponent);
        fixture.componentRef.setInput('rowData', rows);
        fixture.componentRef.setInput('columnDefs', columns);
        element = fixture.nativeElement as HTMLElement;
        detect = (): void => fixture.detectChanges();
        fixture.detectChanges();

        // Its first drawing: the frame is too narrow for the columns, so the first is held
        // and each column that would cut a value is at its narrowest.
        const first = headers().map((th) => th.style.width);
        expect(held()).toBe(true);
        expect(first).toEqual([`${text}px`, `${text}px`, '64px', `${text}px`, '66px']);

        // The browser's report of the size it drew changes nothing.
        frameIs(phone);
        expect(headers().map((th) => th.style.width)).toEqual(first);
        expect(held()).toBe(true);
      } finally {
        if (laid) {
          Object.defineProperty(HTMLElement.prototype, 'clientWidth', laid);
        } else {
          delete (HTMLElement.prototype as { clientWidth?: number }).clientWidth;
        }
      }
    });
  });

  describe('a frame narrower than the columns', () => {
    it('is what scrolls sideways: the table keeps its width inside the frame, which scrolls whatever does not fit', async () => {
      await plain();
      frameIs(phone);

      // The table is the frame's own child, wider than it, and the frame scrolls its overflow.
      expect(table().parentElement).toBe(frame());
      expect(parseFloat(table().style.minWidth)).toBeGreaterThan(phone);
      expect(getComputedStyle(frame()).overflow).toBe('auto');
      expect(declares(['.impulse-grid-host'])).toContain('overflow: clip');
    });

    it('holds the first column at the left edge, in the header and in every row, and no other', async () => {
      await plain();
      frameIs(phone);

      expect(held()).toBe(true);
      expect(frame().style.getPropertyValue('--impulse-grid-first-left')).toBe('0px');
      expect(headers().map((th) => th.classList.contains('first-col'))).toEqual([true, false, false, false, false]);
      for (const row of [0, 1, 2]) {
        expect(cells(row).map((td) => td.classList.contains('first-col'))).toEqual([true, false, false, false, false]);
      }
      expect(getComputedStyle(headers()[0]).position).toBe('sticky');
      expect(getComputedStyle(cells(0)[0]).position).toBe('sticky');
      expect(getComputedStyle(cells(0)[1]).position).not.toBe('sticky');
      // The header's held cell lies over the header, which lies over the held cells of the rows.
      const layer = (cell: HTMLElement): number => Number(getComputedStyle(cell).zIndex);
      expect(layer(headers()[0])).toBeGreaterThan(layer(headers()[1]));
      expect(layer(headers()[1])).toBeGreaterThan(layer(cells(0)[0]));
      expect(layer(cells(0)[0])).toBeGreaterThan(3);
      // Each cell carries its own lines while a column is held, so the held column keeps its edge.
      expect(getComputedStyle(table()).borderCollapse).toBe('separate');
      // Where it stays is the length the frame carries.
      expect(declares(['holds-first-column', '.first-col'])).toMatch(/left:\s*var\(--impulse-grid-first-left/);
    });

    it('draws every held cell whole, on the color the list sits on, with the tints the rest of its row is drawn in', async () => {
      await plain();
      for (const column of ['.select-col', '.expand-col', '.first-col']) {
        const cell = ['holds-first-column', 'impulse-row', column];
        expect(declares(cell, [':hover', '.selected', 'impulse-row-shaded'])).toMatch(
          /background-color:\s*var\(--impulse-grid-ground,\s*var\(--mat-sys-surface,/,
        );
        expect(declares([...cell, 'impulse-row-shaded'])).toMatch(
          /background-color:\s*var\(--mat-sys-surface-container-low,/,
        );
        expect(declares([...cell, ':hover'])).toMatch(
          /background-color:\s*color-mix\(\s*in srgb,\s*var\(--mat-sys-on-surface,[^)]*\)\s*4%,\s*var\(--impulse-grid-ground,/,
        );
        expect(declares([...cell, '.selected'])).toMatch(
          /background-color:\s*color-mix\(\s*in srgb,\s*var\(--mat-sys-primary,[^)]*\)\s*8%,\s*var\(--impulse-grid-ground,/,
        );
      }
    });

    it('stacks what is in the frame among itself, never over the page around the list', async () => {
      await plain();
      expect(declares(['.impulse-grid-scroll'], ['holds-first-column', 'ng-deep'])).toMatch(/isolation:\s*isolate/);
    });

    it('holds the select and expand columns with it, each after the one before', async () => {
      await withSelectAndExpand();
      frameIs(holdsWithSelectAndExpand);

      expect(held()).toBe(true);
      expect(frame().style.getPropertyValue('--impulse-grid-expand-left')).toBe('48px');
      expect(frame().style.getPropertyValue('--impulse-grid-first-left')).toBe('88px');
      const classes = (cell: HTMLElement): string => {
        return ['select-col', 'expand-col', 'first-col'].filter((name) => cell.classList.contains(name)).join();
      };
      expect(headers().map(classes)).toEqual(['select-col', 'expand-col', 'first-col', '', '', '', '']);
      expect(cells(1).map(classes)).toEqual(['select-col', 'expand-col', 'first-col', '', '', '', '']);
      for (const cell of cells(1).slice(0, 3)) {
        expect(getComputedStyle(cell).position).toBe('sticky');
      }
      expect(getComputedStyle(cells(1)[3]).position).not.toBe('sticky');
      expect(declares(['holds-first-column', '.select-col'], ['.expand-col'])).toMatch(/left:\s*0/);
      expect(declares(['holds-first-column', '.expand-col'], ['.select-col'])).toMatch(
        /left:\s*var\(--impulse-grid-expand-left/,
      );
    });

    it('brings what the keyboard lands on into view beside the held columns, not under them', async () => {
      await plain();
      frameIs(phone);
      expect(held()).toBe(true);
      expect(frame().style.getPropertyValue('--impulse-grid-held-width')).toBe(`${text}px`);

      await withSelectAndExpand();
      frameIs(holdsWithSelectAndExpand);
      expect(held()).toBe(true);
      expect(frame().style.getPropertyValue('--impulse-grid-held-width')).toBe(`${48 + 40 + text}px`);
      expect(declares(['.holds-first-column'], ['impulse-grid-table'])).toMatch(
        /scroll-padding-left:\s*var\(--impulse-grid-held-width/,
      );
    });

    it('brings a control the keyboard lands on out from under the held column, and moves nothing for the pointer', async () => {
      await plain();
      frameIs(phone);
      // The frame starts 20 from the window's edge and is scrolled 300; the second header's
      // button lies 60 into the frame, under the held column, which is 160 wide.
      const at = (target: Element, left: number): void => {
        (target as HTMLElement).getBoundingClientRect = (): DOMRect => {
          return { left } as DOMRect;
        };
      };
      at(frame(), 20);
      frame().scrollLeft = 300;
      const second = headers()[1].querySelector('button') as HTMLButtonElement;
      at(second, 80);

      second.dispatchEvent(new FocusEvent('focusin', { bubbles: true }));
      expect(frame().scrollLeft).toBe(200);

      // Beside the held column already: nothing moves.
      at(second, 190);
      second.dispatchEvent(new FocusEvent('focusin', { bubbles: true }));
      expect(frame().scrollLeft).toBe(200);

      // A control of the held column itself is under nothing.
      const first = headers()[0].querySelector('button') as HTMLButtonElement;
      at(first, 28);
      first.dispatchEvent(new FocusEvent('focusin', { bubbles: true }));
      expect(frame().scrollLeft).toBe(200);

      // A press gives the focus too, and the list stays under the pointer until the click lands.
      at(second, 80);
      second.dispatchEvent(new MouseEvent('mousedown', { bubbles: true }));
      second.dispatchEvent(new FocusEvent('focusin', { bubbles: true }));
      expect(frame().scrollLeft).toBe(200);
      await new Promise((resolve) => setTimeout(resolve, 0));
      second.dispatchEvent(new FocusEvent('focusin', { bubbles: true }));
      expect(frame().scrollLeft).toBe(100);
    });

    it('lets the first column go where its widest other column could not be seen whole beside it, to the pixel: nothing is held then, and every column scrolls', async () => {
      await plain();
      // The first column and the widest of the others are 160 each: 320 of the 336 a list
      // has on a phone 390 wide, and more than the 306 it has on one 360 wide.
      frameIs(phone);
      expect(held()).toBe(true);
      frameIs(smallPhone);
      expect(held()).toBe(false);
      expect(parseFloat(table().style.minWidth)).toBeGreaterThan(smallPhone);
      // The title row stays at the top of the frame as ever; nothing stays at its left.
      expect(getComputedStyle(cells(0)[0]).position).not.toBe('sticky');
      expect(getComputedStyle(table()).borderCollapse).toBe('collapse');
      frameIs(2 * text);
      expect(held()).toBe(true);
      frameIs(2 * text - 1);
      expect(held()).toBe(false);

      // Dragged to 176 on the phone, the held column leaves the 160 the widest other needs.
      frameIs(phone);
      drag(0, 176);
      expect(held()).toBe(true);
      expect(frame().style.getPropertyValue('--impulse-grid-held-width')).toBe('176px');
      drag(0, 1);
      expect(held()).toBe(false);
      expect(parseFloat(table().style.minWidth)).toBeGreaterThan(phone);
    });

    it('counts the select and expand columns in what is held: the list lets all three go a pixel under the room they and the widest other column need', async () => {
      await withSelectAndExpand();
      frameIs(holdsWithSelectAndExpand - 1);

      expect(held()).toBe(false);
      for (const cell of cells(1).slice(0, 3)) {
        expect(getComputedStyle(cell).position).not.toBe('sticky');
      }
      // On a phone the two columns and a first column at the library's width leave 88.
      frameIs(phone);
      expect(held()).toBe(false);
    });

    it('goes by the widest column that scrolls as it is drawn: one a person dragged wider or narrower, and a column of buttons with the rest', async () => {
      await plain();
      // The second column dragged to 170: the first, at 160, needs 330 to hold.
      drag(1, 170);
      frameIs(330);
      expect(held()).toBe(true);
      frameIs(329);
      expect(held()).toBe(false);

      // Dragged down to 100, it is no longer the widest: the fourth is, at 160.
      drag(1, -70);
      expect(headers()[1].style.width).toBe('100px');
      frameIs(2 * text - 1);
      expect(held()).toBe(false);
      frameIs(2 * text);
      expect(held()).toBe(true);

      // A first column wider than every other is not counted twice: 200 and 160.
      drag(0, 200);
      frameIs(200 + text);
      expect(held()).toBe(true);
      frameIs(200 + text - 1);
      expect(held()).toBe(false);

      // Of a first column, a column 64 wide and a column of buttons, the buttons' 66 is
      // the widest that scrolls.
      give('columnDefs', [columns[0], columns[2], columns[4]]);
      detect();
      frameIs(200 + 66);
      expect(held()).toBe(true);
      frameIs(200 + 66 - 1);
      expect(held()).toBe(false);
    });

    it('holds nothing in a list of one column or of two: what scrolls would not be whole beside the first', async () => {
      await plain();
      give('columnDefs', [columns[0]]);
      detect();
      frameIs(text - 1);
      expect(parseFloat(table().style.minWidth)).toBeGreaterThan(text - 1);
      expect(held()).toBe(false);

      // Two columns scroll only in a frame narrower than both, where the second is not whole beside the first.
      give('columnDefs', [columns[0], columns[1]]);
      detect();
      frameIs(2 * text - 1);
      expect(held()).toBe(false);
      frameIs(phone);
      expect(held()).toBe(false);
    });

    it('draws a held cell on the color the list sits on, read off the page: a part-clear color nearer by is passed over', async () => {
      document.body.style.backgroundColor = 'rgb(242, 243, 252)';
      await plain();
      element.style.backgroundColor = 'rgba(0, 0, 0, 0.04)';
      frameIs(phone);
      expect(frame().style.getPropertyValue('--impulse-grid-ground')).toBe('rgb(242, 243, 252)');
    });

    it('passes over a color that lets what is under it show, in each form a browser reports one', async () => {
      await plain();
      const reported = new Map<Element, string>([[document.body, 'rgb(1, 2, 3)']]);
      const view = document.defaultView as Window & typeof globalThis;
      const real = view.getComputedStyle.bind(view);
      vi.spyOn(view, 'getComputedStyle').mockImplementation((asked: Element, pseudo?: string | null) => {
        const color = reported.get(asked);
        return color === undefined ? real(asked, pseudo) : ({ backgroundColor: color } as CSSStyleDeclaration);
      });
      const cases: [string, boolean][] = [
        ['rgba(0, 0, 0, 0)', false],
        ['transparent', false],
        ['', false],
        ['rgba(10, 20, 30, 0.5)', false],
        ['color(srgb 0.1 0.1 0.1 / 0.04)', false],
        ['rgb(10 20 30 / 50%)', false],
        ['oklch(0.5 0.1 200 / 0.3)', false],
        ['rgb(10, 20, 30)', true],
        ['rgba(10, 20, 30, 1)', true],
        ['color(srgb 0.9 0.9 0.9)', true],
        ['color(srgb 0.9 0.9 0.9 / 1)', true],
        ['rgb(10 20 30 / 100%)', true],
      ];
      for (const [color, covers] of cases) {
        reported.set(element, color);
        frameIs(phone);
        expect([color, frame().style.getPropertyValue('--impulse-grid-ground')]).toEqual([
          color,
          covers ? color : 'rgb(1, 2, 3)',
        ]);
      }
    });

    it("reads the color again when the page's root or its body is given another attribute, so a held cell follows a change from light to dark", async () => {
      document.body.style.backgroundColor = 'rgb(242, 243, 252)';
      await plain();
      frameIs(phone);
      expect(frame().style.getPropertyValue('--impulse-grid-ground')).toBe('rgb(242, 243, 252)');

      // The theme service sets the look on the page's root, and what the list sits on follows
      // it. (The color is changed here on the list's own element, which nothing watches, so
      // the root's attribute alone is what says to read again.)
      element.style.backgroundColor = 'rgb(25, 28, 34)';
      document.documentElement.setAttribute('data-palette', 'night');
      await new Promise((resolve) => setTimeout(resolve, 0));
      detect();
      expect(frame().style.getPropertyValue('--impulse-grid-ground')).toBe('rgb(25, 28, 34)');

      // An application that sets its look on the body is followed too.
      element.style.backgroundColor = 'rgb(9, 9, 9)';
      document.body.setAttribute('data-look', 'dusk');
      await new Promise((resolve) => setTimeout(resolve, 0));
      detect();
      expect(frame().style.getPropertyValue('--impulse-grid-ground')).toBe('rgb(9, 9, 9)');
    });

    it('stops watching the frame and the page when the list leaves it', async () => {
      document.body.style.backgroundColor = 'rgb(242, 243, 252)';
      const grid = await plain();
      frameIs(phone);
      expect(watched).toHaveLength(1);
      expect(grid.ground()).toBe('rgb(242, 243, 252)');

      leave();
      expect(watched).toEqual([]);
      document.body.style.backgroundColor = 'rgb(25, 28, 34)';
      document.documentElement.setAttribute('data-palette', 'night');
      document.body.setAttribute('data-look', 'dusk');
      await new Promise((resolve) => setTimeout(resolve, 0));
      expect(grid.ground()).toBe('rgb(242, 243, 252)');
    });

    it('reads nothing while the list is scrolled down and not sideways', async () => {
      document.body.style.backgroundColor = 'rgb(242, 243, 252)';
      await plain();
      frameIs(phone);
      element.style.backgroundColor = 'rgb(17, 19, 25)';
      Object.defineProperty(frame(), 'scrollTop', { configurable: true, value: 240 });
      frame().dispatchEvent(new Event('scroll'));
      detect();
      expect(frame().style.getPropertyValue('--impulse-grid-ground')).toBe('rgb(242, 243, 252)');
    });

    it('reads the color again as the list is scrolled sideways', async () => {
      document.body.style.backgroundColor = 'rgb(242, 243, 252)';
      await plain();
      frameIs(phone);
      // Changed with nothing said to the page's root: the next scroll sideways finds it.
      element.style.backgroundColor = 'rgb(17, 19, 25)';
      Object.defineProperty(frame(), 'scrollLeft', { configurable: true, value: 120 });
      frame().dispatchEvent(new Event('scroll'));
      detect();
      expect(frame().style.getPropertyValue('--impulse-grid-ground')).toBe('rgb(17, 19, 25)');
    });
  });

  describe('a row that is one cell across the table', () => {
    it("says an empty list's message as wide as the frame, where a person sees it, while the table is wider", async () => {
      await plain([]);
      const words = (): HTMLElement => {
        return element.querySelector('tr.no-records-row td .impulse-grid-across') as HTMLElement;
      };
      expect(words().textContent?.trim()).toBe('No records found');
      expect(words().style.width).toBe('');

      frameIs(phone);
      expect(words().style.width).toBe(`${phone}px`);
      expect(getComputedStyle(words()).position).toBe('sticky');
      expect(parseFloat(getComputedStyle(words()).left)).toBe(0);
      // A cell that clips would be what its words stay in place against.
      expect(getComputedStyle(words().parentElement as HTMLElement).overflow).toBe('visible');

      frameIs(wide);
      expect(words().style.width).toBe('');
    });

    it("draws an expanded row's detail as wide as the frame while the table is wider", async () => {
      await withSelectAndExpand();
      element.querySelector<HTMLButtonElement>('tr.impulse-row button.expand-toggle')?.click();
      detect();
      const detail = (): HTMLElement => {
        return element.querySelector('tr.detail-row td .impulse-grid-across') as HTMLElement;
      };
      expect(detail().querySelector('.detail-words')?.textContent).toBe('More about Commendations');
      expect(detail().style.width).toBe('');

      frameIs(phone);
      expect(detail().style.width).toBe(`${phone}px`);
      expect(getComputedStyle(detail()).position).toBe('sticky');
      expect(getComputedStyle(detail().parentElement as HTMLElement).overflow).toBe('visible');
    });

    it("wraps an empty list's message as any cell's words, inside the width it is given", async () => {
      await plain([]);
      const cell = element.querySelector('tr.no-records-row > td') as HTMLElement;

      expect(getComputedStyle(cell).whiteSpace).toBe('normal');
      expect(declares(['impulse-grid-across'])).not.toContain('text-overflow');
    });

    it("leaves how an expanded row's detail breaks its words to what it draws", async () => {
      await withSelectAndExpand();

      expect(declares(['detail-row', 'td'], ['impulse-grid-across'])).toContain('overflow-wrap: normal');
    });
  });

  describe('the shade of every second row', () => {
    /** For each row of the list in order, whether it is marked for its shade. */
    const marks = (): boolean[] => {
      return Array.from(element.querySelectorAll('tr.impulse-row')).map((row) => {
        return row.classList.contains('impulse-row-shaded');
      });
    };

    it('shades the second row, the fourth and the sixth of a list that draws all its rows', async () => {
      const again = rows.map((row) => ({ ...row, name: `${String(row['name'])} again` }));
      await plain([...rows, ...again]);

      expect(marks()).toEqual([false, true, false, true, false, true]);
    });

    it("changes no row's shade when a row is opened", async () => {
      await withSelectAndExpand();
      const toggles = (): HTMLButtonElement[] => {
        return Array.from(element.querySelectorAll<HTMLButtonElement>('tr.impulse-row button.expand-toggle'));
      };
      const bodyRows = (): HTMLTableRowElement[] => {
        return Array.from(element.querySelectorAll<HTMLTableRowElement>('tbody > tr'));
      };
      expect(marks()).toEqual([false, true, false]);

      toggles()[0].click();
      detect();
      expect(bodyRows()[1].classList.contains('detail-row')).toBe(true);
      expect(bodyRows()[1].classList.contains('impulse-row-shaded')).toBe(false);
      expect(marks()).toEqual([false, true, false]);

      toggles()[1].click();
      detect();
      expect(bodyRows().map((row) => (row.classList.contains('detail-row') ? 'detail' : 'row'))).toEqual([
        'row',
        'detail',
        'row',
        'detail',
        'row',
      ]);
      expect(marks()).toEqual([false, true, false]);
    });

    it('shades in its stylesheet the row the component marks, and counts nothing', async () => {
      await plain();

      expect(declares(['impulse-row', 'impulse-row-shaded'], ['holds-first-column'])).toMatch(
        /background-color:\s*var\(--mat-sys-surface-container-low,/,
      );
      expect(declares(['impulse-row', 'nth-child'])).toBe('');
    });
  });

  describe('the loading overlay', () => {
    it('is laid over the frame, not inside what scrolls, so it covers what is in view however far the list is scrolled', async () => {
      await plain();
      give('loading', true);
      detect();
      const overlay = element.querySelector('.impulse-grid-loading-overlay') as HTMLElement;
      const view = element.querySelector('.impulse-grid-view') as HTMLElement;

      expect(overlay.parentElement).toBe(view);
      expect(frame().parentElement).toBe(view);
      expect(frame().contains(overlay)).toBe(false);
      expect(getComputedStyle(view).position).toBe('relative');
      expect(getComputedStyle(overlay).position).toBe('absolute');
      expect(Number(getComputedStyle(overlay).zIndex)).toBeGreaterThan(0);
      expect(declares(['.impulse-grid-view'])).toMatch(/isolation:\s*isolate/);
    });
  });

  describe('a list inside an expanded row', () => {
    /** A list whose rows expand to another list, as a row's own page drawn in place draws the lists under the row. */
    @Component({
      standalone: true,
      imports: [AppGridComponent],
      template: `
        <impulse-grid
          class="outer"
          [rowData]="rows"
          [columnDefs]="columns"
          [rowKey]="key"
          [enableRowExpansion]="true"
          [detailTemplate]="detail" />
        <ng-template #detail let-row>
          <button type="button" class="detail-button">Rename {{ row.name }}</button>
          <impulse-grid class="inner" [rowData]="[row]" [columnDefs]="inside" />
        </ng-template>
      `,
    })
    class ListInARowComponent {
      rows = rows;
      columns = columns;
      inside = [{ id: 'name' }, { id: 'changedBy' }] as unknown as ColumnConfig[];
      key = (row: RecordData): unknown => {
        return row['name'];
      };
    }

    const frames = (): HTMLElement[] => {
      return Array.from(element.querySelectorAll<HTMLElement>('.impulse-grid-scroll'));
    };
    // The outer list's expand column, its first column and the widest of its others, whole.
    const outerHolds = 40 + text + text;
    /**
     * The browser lays the two frames out: the outer one too narrow for its columns and just
     * wide enough to hold its first, the inner one wide enough for its two columns.
     */
    const laidOut = (): void => {
      const [outer, inner] = frames();
      Object.defineProperty(outer, 'clientWidth', { configurable: true, value: outerHolds });
      Object.defineProperty(inner, 'clientWidth', { configurable: true, value: 2 * text + 4 });
      watched.forEach((entry) => entry.report());
      detect();
    };

    beforeEach(async () => {
      TestBed.resetTestingModule();
      await TestBed.configureTestingModule({
        imports: [ListInARowComponent],
        providers: [provideResourceTesting()],
      }).compileComponents();
      const fixture = TestBed.createComponent(ListInARowComponent);
      element = fixture.nativeElement as HTMLElement;
      detect = (): void => fixture.detectChanges();
      await settle(fixture);
      element.querySelector<HTMLButtonElement>('tr.impulse-row button.expand-toggle')?.click();
      await settle(fixture);
      laidOut();
    });

    it('is held or not by its own frame: the list around it holding its first column changes nothing in it', () => {
      const [outer, inner] = frames();
      expect(outer.classList.contains('holds-first-column')).toBe(true);
      expect(inner.classList.contains('holds-first-column')).toBe(false);

      const innerTable = inner.querySelector('table') as HTMLElement;
      const innerFirst = inner.querySelector('tr.impulse-row td.first-col') as HTMLElement;
      expect(getComputedStyle(innerFirst).position).not.toBe('sticky');
      expect(getComputedStyle(innerTable).borderCollapse).toBe('collapse');
      // Its cells keep their own padding and clipping: the expanded row's cell gives up its own, and no other's.
      expect(getComputedStyle(innerFirst).paddingLeft).toBe('12px');
      expect(getComputedStyle(innerFirst).overflow).toBe('hidden');
    });

    it('moves nothing for a control of the inner list, or of the detail, that takes the focus: neither is under the held column', () => {
      const [outer, inner] = frames();
      const at = (target: Element, left: number): void => {
        (target as HTMLElement).getBoundingClientRect = (): DOMRect => {
          return { left } as DOMRect;
        };
      };
      at(outer, 20);
      outer.scrollLeft = 300;
      // The inner list's second header: its first is in a column that could itself be held.
      const innerSecond = inner.querySelectorAll('thead th')[1].querySelector('button');
      for (const control of [innerSecond, element.querySelector('.detail-button')]) {
        expect(control).not.toBeNull();
        at(control as Element, 60);
        control?.dispatchEvent(new FocusEvent('focusin', { bubbles: true }));
        expect(outer.scrollLeft).toBe(300);
      }
    });
  });

  // A list that draws only the rows in view keeps the height of each row it has drawn, by
  // its place in the list, and leaves exactly that room where the row was once it scrolls
  // out. jsdom lays nothing out, so each case says how tall the frame is and each row, by
  // its place; the body's rows lie one under another, a spacer as tall as its style says,
  // and every box is handed back as drawn, at the scale the list is drawn at.
  describe('a list that draws only the rows in view', () => {
    /** How tall the frame is laid out. */
    let frameHeight: number;
    /** How tall the row at each place is laid out. */
    let heightAt: (place: number) => number;
    /** How much larger or smaller than it is laid out the list is drawn: 1 unless a case says. */
    let drawnAt: number;
    let fixture: ComponentFixture<AppGridComponent>;
    /** The length the list's stylesheet gives its scale rule. */
    const ruleLength = 100;
    /** 40 high at each even place and 80 at each odd one. */
    const evenAndOdd = (place: number): number => (place % 2 === 0 ? 40 : 80);
    /** A row's place in the list: the number its first cell says. */
    const placeOf = (row: Element): number => Number((row as HTMLTableRowElement).cells[0].textContent?.trim());
    /** Where each row of a body is laid out: one under another from the body's top. */
    const laidOutRows = (body: HTMLTableSectionElement): Map<Element, { top: number; height: number }> => {
      const laid = new Map<Element, { top: number; height: number }>();
      let top = 0;
      for (const row of Array.from(body.rows)) {
        const height = row.classList.contains('impulse-row')
          ? heightAt(placeOf(row))
          : parseFloat(row.style.height) || 0;
        laid.set(row, { top, height });
        top += height;
      }
      return laid;
    };
    /** A box as the browser hands back what it draws: at the scale the list is drawn at. */
    const asDrawn = (top: number, height: number): DOMRect => {
      return {
        top: top * drawnAt,
        bottom: (top + height) * drawnAt,
        height: height * drawnAt,
        left: 0,
        right: 0,
        width: 0,
      } as DOMRect;
    };

    beforeEach(() => {
      frameHeight = 400;
      heightAt = evenAndOdd;
      drawnAt = 1;
      vi.spyOn(Element.prototype, 'clientHeight', 'get').mockImplementation(function (this: Element): number {
        return this.classList.contains('impulse-grid-scroll') ? frameHeight : 0;
      });
      vi.spyOn(HTMLElement.prototype, 'offsetWidth', 'get').mockImplementation(function (this: HTMLElement): number {
        return this.classList.contains('scale-rule') ? ruleLength : 0;
      });
      vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(function (
        this: HTMLElement,
      ): DOMRect {
        if (this.classList.contains('scale-rule')) {
          return { left: 0, right: ruleLength * drawnAt, width: ruleLength * drawnAt, top: 0, bottom: 0 } as DOMRect;
        }
        if (this instanceof HTMLTableSectionElement && this.tagName === 'TBODY') {
          const rows = Array.from(laidOutRows(this).values());
          const last = rows.at(-1);
          return asDrawn(0, last ? last.top + last.height : 0);
        }
        const body = this.parentElement;
        if (
          this instanceof HTMLTableRowElement &&
          body instanceof HTMLTableSectionElement &&
          body.tagName === 'TBODY'
        ) {
          const laid = laidOutRows(body).get(this) ?? { top: 0, height: 0 };
          return asDrawn(laid.top, laid.height);
        }
        return asDrawn(0, 0);
      });
    });

    /** A list of rows numbered by their place, drawing only the rows in view. */
    const virtual = async (count: number): Promise<void> => {
      fixture = TestBed.createComponent(AppGridComponent);
      fixture.componentRef.setInput(
        'rowData',
        Array.from({ length: count }, (_, place) => ({ place: String(place), name: `Row ${place}` })),
      );
      fixture.componentRef.setInput('columnDefs', [{ id: 'place' }, { id: 'name' }]);
      fixture.componentRef.setInput('enableVirtualScroll', true);
      element = fixture.nativeElement as HTMLElement;
      detect = (): void => fixture.detectChanges();
      leave = (): void => fixture.destroy();
      fixture.detectChanges();
      // A frame scrolled by the browser: jsdom keeps no scroll place of its own, and lays out
      // nothing it could scroll over: the frame scrolls over the rows of its body.
      Object.defineProperty(frame(), 'scrollTop', { configurable: true, writable: true, value: 0 });
      Object.defineProperty(frame(), 'scrollHeight', {
        configurable: true,
        get: (): number => {
          return Array.from(laidOutRows(body() as HTMLTableSectionElement).values()).reduce(
            (sum, row) => sum + row.height,
            0,
          );
        },
      });
      await settle(fixture);
    };
    /** The frame is scrolled to `top`, and the list hears it and draws. */
    const scrollTo = async (top: number): Promise<void> => {
      frame().scrollTop = top;
      frame().dispatchEvent(new Event('scroll'));
      await settle(fixture);
    };
    /** The table reports a new size, and the list draws. */
    const tableReports = async (): Promise<void> => {
      const reports = watched.filter((entry) => entry.frame === table());
      expect(reports.length).toBeGreaterThan(0);
      reports.forEach((entry) => entry.report());
      await settle(fixture);
    };
    /** The places of the rows drawn, in order. */
    const drawnPlaces = (): number[] => {
      return Array.from(element.querySelectorAll('tr.impulse-row')).map(placeOf);
    };
    /** How tall the spacer over the rows and the one under them are drawn, '' for one that is not. */
    const spacers = (): [string, string] => {
      const rows = Array.from(element.querySelectorAll<HTMLTableRowElement>('tbody > tr'));
      const heightOf = (row: HTMLTableRowElement | undefined): string => {
        return row?.classList.contains('virtual-scroll-spacer') ? row.style.height : '';
      };
      return [heightOf(rows[0]), heightOf(rows.length > 1 ? rows.at(-1) : undefined)];
    };
    const body = (): HTMLElement => {
      return element.querySelector('tbody') as HTMLElement;
    };

    it('says in its body which row is its first', async () => {
      await plain();
      expect(body().hasAttribute('data-first-row-index')).toBe(false);
      leave();

      await virtual(60);
      expect(body().getAttribute('data-first-row-index')).toBe('0');
      await scrollTo(600);
      expect(body().getAttribute('data-first-row-index')).toBe('5');
    });

    it('leaves exactly the room of the rows it does not draw', async () => {
      await virtual(60);
      // Ten rows of the shortest, 40, and five more. Under them the rest of the fifty first
      // drawn, as read, and ten at the average of those, 60.
      expect(drawnPlaces()).toEqual(Array.from({ length: 15 }, (_, place) => place));
      expect(spacers()).toEqual(['', '2720px']);

      await scrollTo(600);
      expect(drawnPlaces()).toEqual(Array.from({ length: 20 }, (_, index) => 5 + index));
      expect(spacers()).toEqual(['280px', '2120px']);
    });

    it('marks the spacer over the rows, and not the one under them', async () => {
      await virtual(60);
      await scrollTo(600);

      const rows = Array.from(body().querySelectorAll(':scope > tr'));
      const marks = (row: Element | undefined): [boolean, boolean] => {
        return [
          row?.classList.contains('virtual-scroll-spacer') ?? false,
          row?.classList.contains('over-rows') ?? false,
        ];
      };
      expect(marks(rows[0])).toEqual([true, true]);
      expect(marks(rows.at(-1))).toEqual([true, false]);
      expect(rows.filter((row) => row.classList.contains('over-rows')).length).toBe(1);
    });

    it('draws over the rows the line a row draws under itself', async () => {
      await virtual(60);

      /** Each declaration of `text` as its property and its value. */
      const declarationsOf = (text: string): [string, string][] => {
        return text
          .split(';')
          .map((declaration) => declaration.trim())
          .filter((declaration) => declaration !== '')
          .map((declaration) => {
            const colon = declaration.indexOf(':');
            return [declaration.slice(0, colon).trim(), declaration.slice(colon + 1).trim()];
          });
      };
      const line = declarationsOf(declares(['impulse-grid-table', 'td'], ['one-line']))
        .filter(([property]) => property === 'border-bottom')
        .map(([, value]) => value);
      expect(line).toEqual(['1px solid var(--mat-sys-outline-variant, #eee)']);
      expect(declarationsOf(declares(['virtual-scroll-spacer', 'over-rows']))).toEqual([['border-bottom', line[0]]]);
      expect(declarationsOf(declares(['virtual-scroll-spacer'], ['over-rows']))).toEqual([
        ['padding', '0'],
        ['border', 'none'],
      ]);
    });

    it('reads its rows again when the table reports a new size', async () => {
      await virtual(60);
      // A font arrives, say, and every row is laid out 60 high.
      heightAt = (): number => 60;
      await tableReports();

      expect(drawnPlaces()).toEqual(Array.from({ length: 12 }, (_, place) => place));
      expect(spacers()).toEqual(['', '2880px']);
    });

    it('reads its rows as the page lays them out, however large it is drawn', async () => {
      drawnAt = 0.8;
      await virtual(60);

      expect(drawnPlaces()).toEqual(Array.from({ length: 15 }, (_, place) => place));
      expect(spacers()).toEqual(['', '2720px']);
    });

    it("keeps each row's shade as it is scrolled", async () => {
      /** Each row drawn, by its place in the list. */
      const drawnRows = (): Map<number, Element> => {
        return new Map(Array.from(element.querySelectorAll('tr.impulse-row')).map((row) => [placeOf(row), row]));
      };
      /** Each row drawn is marked for its shade exactly where its place is odd. */
      const expectShadedByPlace = (): void => {
        for (const [place, row] of drawnRows()) {
          expect([place, row.classList.contains('impulse-row-shaded')]).toEqual([place, place % 2 === 1]);
        }
      };
      await virtual(60);
      expect(drawnPlaces()).toEqual(Array.from({ length: 15 }, (_, place) => place));
      expect(spacers()[0]).toBe('');
      expectShadedByPlace();

      await scrollTo(600);
      expect(body().getAttribute('data-first-row-index')).toBe('5');
      expect(drawnPlaces()).toEqual(Array.from({ length: 20 }, (_, index) => 5 + index));
      expectShadedByPlace();
      const at600 = drawnRows();
      const marksAt600 = new Map(
        Array.from(at600).map(([place, row]) => [place, row.classList.contains('impulse-row-shaded')]),
      );

      // Place 11 begins at 640, and the list draws five rows over the first in view: the first
      // row drawn moves on by one.
      await scrollTo(640);
      expect(body().getAttribute('data-first-row-index')).toBe('6');
      expect(drawnPlaces()).toEqual(Array.from({ length: 20 }, (_, index) => 6 + index));
      expectShadedByPlace();
      const at640 = drawnRows();
      for (let place = 6; place <= 24; place++) {
        expect(at640.get(place)).toBe(at600.get(place));
        expect(at640.get(place)?.classList.contains('impulse-row-shaded')).toBe(marksAt600.get(place));
      }
    });

    describe('where rows turn out taller or shorter than it took them to be', () => {
      /** The first fifty places 40 high, and every other place 100. */
      const shortThenTall = (place: number): number => (place < 50 ? 40 : 100);
      /** The places from `from` up to but not including `to`. */
      const places = (from: number, to: number): number[] => {
        return Array.from({ length: to - from }, (_, index) => from + index);
      };

      it('moves its scroll place alone: the browser does not anchor it', async () => {
        await plain();
        expect(frame().classList.contains('scrolls-virtually')).toBe(false);
        leave();
        await virtual(60);
        expect(frame().classList.contains('scrolls-virtually')).toBe(true);

        expect(declares(['impulse-grid-scroll', 'scrolls-virtually'])).toContain('overflow-anchor: none');
        const sheet = Array.from(document.querySelectorAll('style'))
          .map((style) => style.textContent ?? '')
          .join('\n');
        const anchoring = Array.from(sheet.matchAll(/([^{}]+)\{([^{}]*)\}/g)).filter(([, , declarations]) => {
          return declarations.includes('overflow-anchor');
        });
        expect(anchoring.map(([, selector]) => selector.includes('scrolls-virtually'))).toEqual([true]);
      });

      it('keeps the rows in view where they are while rows over them are read taller', async () => {
        heightAt = shortThenTall;
        await virtual(200);
        expect(frame().scrollTop).toBe(0);
        await scrollTo(4000);

        // Places 95 to 99, over the row at 4000, are each 60 taller than they were taken to be.
        expect(frame().scrollTop).toBe(4300);
        expect(drawnPlaces()).toEqual(places(95, 115));
        expect(spacers()[0]).toBe('3800px');

        await settle(fixture);
        expect(frame().scrollTop).toBe(4300);
        expect(drawnPlaces()).toEqual(places(95, 115));
        expect(spacers()[0]).toBe('3800px');
      });

      it('keeps them where they are while rows over them are read again', async () => {
        heightAt = shortThenTall;
        await virtual(200);
        await scrollTo(4000);
        heightAt = (place): number => (place >= 95 && place < 100 ? 120 : shortThenTall(place));
        await tableReports();

        expect(frame().scrollTop).toBe(4400);
      });

      it('is moved by no row under the row in view first, and by nothing at its first drawing', async () => {
        heightAt = shortThenTall;
        await virtual(200);
        expect(frame().scrollTop).toBe(0);
        await scrollTo(4000);
        heightAt = (place): number => (place >= 105 && place < 115 ? 120 : shortThenTall(place));
        await tableReports();

        expect(frame().scrollTop).toBe(4300);
      });

      it('stays at its end while its last rows are read', async () => {
        heightAt = shortThenTall;
        await virtual(200);
        // As far as the frame goes while every place counts at 40.
        expect(frame().scrollHeight).toBe(8000);
        await scrollTo(7600);

        expect(drawnPlaces()).toEqual(places(185, 200));
        expect(frame().scrollHeight).toBe(8900);
        expect(frame().scrollTop).toBe(8900 - 400);
      });

      it('is not at its end where it is not scrolled', async () => {
        frameHeight = 800;
        heightAt = (): number => 40;
        await virtual(10);
        // Scrolled sideways.
        await scrollTo(0);
        heightAt = (): number => 100;
        await tableReports();

        expect(frame().scrollTop).toBe(0);
      });
    });
  });

  // A column is no wider than what it holds needs. The narrowest a column of text goes
  // is the widest of its heading, with the marks beside it, and the values the list is
  // showing, with the cell's padding and line and two pixels to spare, and never more
  // than the library's one width; it is read off what is drawn. A need only grows while
  // the list keeps its columns. A dragged width and a declared one are kept as they are.
  // A heading a person can sort by keeps the room of the sort's arrow whether or not the
  // arrow is drawn, so its column does not grow when they first sort by it.
  // jsdom draws nothing, so each case says how wide a text is drawn (eight pixels a
  // character), how wide an icon, and what a cell's padding and lines are, as the list's
  // stylesheet gives them to a browser: 25 around a cell's content, 13 around a heading's.
  describe('what a column needs', () => {
    const ranges = Range.prototype as { getBoundingClientRect?: () => DOMRect; getClientRects?: () => DOMRectList };
    const own = ranges.getBoundingClientRect;
    const ownRects = ranges.getClientRects;
    const character = 8;
    const aroundCell = 25;
    const aroundHeading = 13;
    const spare = 2;
    /** The room a heading a person can sort by keeps for the sort's arrow: the arrow's 14 pixels and the gap of 2 before it. */
    const arrow = 16;
    /**
     * What a text of so many characters needs in a cell; in a heading a person can sort
     * by, which every heading of these lists is unless a case says not; and in a heading
     * that is words alone.
     */
    const cellOf = (characters: number): number => characters * character + aroundCell + spare;
    const headingOf = (characters: number): number => characters * character + arrow + aroundHeading + spare;
    const wordsOf = (characters: number): number => characters * character + aroundHeading + spare;
    // Name: "Commendations", thirteen characters. Description: longer than the library's
    // width holds. Changed By: its heading, ten characters, over "ada".
    const name = cellOf(13);
    const changedBy = headingOf(10);
    const narrowest = name + text + 64 + changedBy + 66;
    /** How many times a drawn width was read. */
    let reads: number;
    /** Where an element is laid out, for the few a case places: every other is nowhere, as jsdom has it. */
    let placed: Map<Element, { left: number; right: number }>;
    /**
     * The page's set of fonts: whether a font is on its way, as it says it, what it tells
     * whoever listens when the fonts have arrived or failed, and whether a list still
     * listens (the wait the lists of a page share listens too, once).
     */
    let fonts: { arrived: () => void; listening: boolean; status: 'loading' | 'loaded' };
    /** Who is told when the fonts have arrived, and whether only the once. */
    let told: Map<() => void, boolean>;
    /** How much wider than the font's the letters are drawn: wider while a font has not arrived. */
    let wider: number;
    /** Whether laying a text out starts the load of its font, as the first text drawn in a font does. */
    let startsFont: boolean;
    /**
     * Whether an icon is laid out as the letters of its name, as it is where the icons'
     * font is not there: the letters run past the icon's box, which clips them and keeps
     * its width.
     */
    let iconsAsLetters: boolean;
    /** How wide the box of a line is laid out in a list drawn a line each: as wide as its cell leaves it, whatever the line says. */
    let lineBox: number;
    /**
     * How much what is around the list draws it smaller or larger than it is laid out: 1
     * unless a case says, as on a page. A dialog that grows open draws what it holds
     * at nine tenths of its size and more until it has opened.
     */
    let scale: number;
    /** The length the list's stylesheet gives its rule, which a browser lays out and jsdom does not. */
    const ruleLength = 100;
    /** How wide the list's space rule is laid out: a character's width unless a case says. */
    let spaceRule: number;
    /** How many times the space rule's drawn width was read. */
    let spaceReads: number;
    /**
     * The elements whose text a case draws in a box of so many pixels, over as many lines as
     * that takes, as a browser draws a text that wraps; every other text is on one line.
     */
    let boxed: Map<Element, number>;
    /** How far below the one before it a line of a text drawn in a box starts. */
    const lineHeight = 20;
    /** How wide the characters a range over part of a text takes in are laid out, on one line. */
    const wordOf = (range: Range): number => (range.endOffset - range.startOffset) * character * wider;
    /** How wide the box of an icon is laid out, whatever is drawn in it: a check's, any other icon's, and nothing for what is no icon. */
    const iconBox = (drawn: Element): number => {
      return drawn.tagName !== 'MAT-ICON' ? 0 : drawn.classList.contains('cell-yes') ? 30 : 24;
    };
    /**
     * A length as a browser hands back what it draws: scaled, and no finer than the
     * numbers it keeps a drawing in, so a length brought back from it is a hair off.
     */
    const asDrawn = (length: number): number => {
      return scale === 1 ? length : Math.fround(length * scale);
    };
    /**
     * How wide what an element holds is laid out on one line: an icon's box, with its
     * letters where it is drawn as the letters of its name; the box of a line set on its
     * own with the line's text; any other text's characters.
     */
    const oneLineOf = (drawn: Element): number => {
      const icon = drawn.querySelector('mat-icon');
      const letters = (drawn.textContent ?? '').trim().length * character * wider;
      return icon
        ? Math.max(iconBox(icon), iconsAsLetters ? letters : 0)
        : drawn.querySelector('.cell-line')
          ? Math.max(lineBox, letters)
          : letters;
    };
    /** A word of a text drawn in a box: the text it is in, where it starts there, and its pieces, each on its line. */
    interface LaidWord {
      node: Node;
      at: number;
      pieces: { line: number; width: number }[];
    }
    /**
     * A text drawn in a box so many pixels wide, as a browser draws a text that wraps: its
     * words laid one after another, a space as wide as the space rule between two words on
     * a line and none at a line's end; a word that does not fit after the last on its line
     * begins the next, and a word longer than the box is drawn in pieces, each on a line of
     * its own. Answers how wide each line is, and each word (its text and where it starts
     * there) with its pieces, each on its line.
     */
    const layOut = (drawn: Element, box: number): { lines: number[]; words: LaidWord[] } => {
      const lines = [0];
      const words: LaidWord[] = [];
      const walker = document.createTreeWalker(drawn, NodeFilter.SHOW_TEXT);
      for (let node = walker.nextNode(); node !== null; node = walker.nextNode()) {
        const text = node.textContent ?? '';
        const runs = /\S+/g;
        for (let run = runs.exec(text); run !== null; run = runs.exec(text)) {
          const word: LaidWord = { node, at: run.index, pieces: [] };
          let left = run[0].length * character * wider;
          if (lines[lines.length - 1] > 0) {
            if (lines[lines.length - 1] + spaceRule + left <= box) {
              lines[lines.length - 1] += spaceRule;
            } else {
              lines.push(0);
            }
          }
          for (;;) {
            const line = lines.length - 1;
            const piece = Math.min(left, box - lines[line]);
            word.pieces.push({ line, width: piece });
            lines[line] += piece;
            left -= piece;
            if (left <= 0) {
              break;
            }
            lines.push(0);
          }
          words.push(word);
        }
      }
      return { lines, words };
    };

    beforeEach(() => {
      reads = 0;
      wider = 1;
      scale = 1;
      startsFont = false;
      iconsAsLetters = false;
      lineBox = 0;
      spaceRule = character;
      spaceReads = 0;
      boxed = new Map();
      placed = new Map();
      told = new Map();
      fonts = {
        status: 'loaded',
        get listening(): boolean {
          return Array.from(told.values()).some((once) => !once);
        },
        arrived: (): void => {
          for (const [listener, once] of Array.from(told)) {
            if (once) {
              told.delete(listener);
            }
            listener();
          }
        },
      };
      ranges.getBoundingClientRect = function (this: Range): DOMRect {
        reads++;
        if (startsFont) {
          fonts.status = 'loading';
        }
        // A range over part of a text takes in that part's characters, a word the list
        // reads; a word longer than a column at the library's width is drawn broken over
        // lines there, and its box is as wide as its widest piece.
        if (this.startContainer.nodeType === Node.TEXT_NODE) {
          return { width: asDrawn(Math.min(wordOf(this), text - aroundCell)) } as DOMRect;
        }
        // What a range over what an element holds takes in, as a browser has it: the box
        // of each element in it and the line of each text in it, an icon's letters with
        // its box and the box of a line set on its own with the line's text. A text drawn
        // in a box is as wide as its widest line.
        const drawn = this.startContainer as HTMLElement;
        const box = boxed.get(drawn);
        const width = box === undefined ? oneLineOf(drawn) : Math.max(...layOut(drawn, box).lines);
        return { width: asDrawn(width) } as DOMRect;
      };
      ranges.getClientRects = function (this: Range): DOMRectList {
        const boxes = (pieces: { line: number; width: number }[]): DOMRectList => {
          return pieces.map(({ line, width }) => {
            return { width: asDrawn(width), top: asDrawn(line * lineHeight) } as DOMRect;
          }) as unknown as DOMRectList;
        };
        // What an element holds: one box a line, each at a height of its own; on one line
        // unless a case draws it in a box.
        if (this.startContainer.nodeType !== Node.TEXT_NODE) {
          const drawn = this.startContainer as HTMLElement;
          const box = boxed.get(drawn);
          const lines = box === undefined ? [oneLineOf(drawn)] : layOut(drawn, box).lines;
          return boxes(lines.map((width, line) => ({ line, width })));
        }
        // A word of a text drawn in a box: its pieces, each on its line.
        const container = this.startContainer;
        const holder = Array.from(boxed.keys()).find((drawn) => drawn.contains(container));
        if (holder !== undefined) {
          const { words } = layOut(holder, boxed.get(holder) as number);
          return boxes(words.find((word) => word.node === container && word.at === this.startOffset)?.pieces ?? []);
        }
        // Each piece of a word broken over lines is a box of its own, as wide as the column's
        // text at the library's width, the last what is left.
        const pieces: DOMRect[] = [];
        for (let left = wordOf(this); left > 0; left -= text - aroundCell) {
          pieces.push({ width: asDrawn(Math.min(left, text - aroundCell)) } as DOMRect);
        }
        return pieces as unknown as DOMRectList;
      };
      const view = document.defaultView as Window;
      const real = view.getComputedStyle.bind(view);
      vi.spyOn(view, 'getComputedStyle').mockImplementation((asked: Element, pseudo?: string | null) => {
        const style = real(asked, pseudo);
        const lengths: Record<string, string> | undefined =
          asked.tagName === 'TD'
            ? { paddingLeft: '12px', paddingRight: '12px', borderLeftWidth: '0px', borderRightWidth: '1px' }
            : asked.tagName === 'TH'
              ? { paddingLeft: '8px', paddingRight: '4px', borderLeftWidth: '0px', borderRightWidth: '1px' }
              : undefined;
        if (lengths === undefined) {
          return style;
        }
        return new Proxy(style, {
          get: (target, key): unknown => {
            const value: unknown = typeof key === 'string' && key in lengths ? lengths[key] : Reflect.get(target, key);
            return typeof value === 'function' ? (value as (...args: unknown[]) => unknown).bind(target) : value;
          },
        });
      });
      vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(function (
        this: HTMLElement,
      ): DOMRect {
        if (this.classList.contains('space-rule')) {
          spaceReads++;
        }
        const laid = this.classList.contains('scale-rule')
          ? { left: 0, right: ruleLength }
          : this.classList.contains('space-rule')
            ? { left: 0, right: spaceRule }
            : (placed.get(this) ?? { left: 0, right: this.closest('td') ? iconBox(this) : 0 });
        const at = { left: asDrawn(laid.left), right: asDrawn(laid.right) };
        return { ...at, width: at.right - at.left, top: 0, bottom: 0, height: 0 } as DOMRect;
      });
      vi.spyOn(HTMLElement.prototype, 'offsetWidth', 'get').mockImplementation(function (this: HTMLElement): number {
        return this.classList.contains('scale-rule') ? ruleLength : 0;
      });
      Object.defineProperty(document, 'fonts', {
        configurable: true,
        value: {
          get status(): string {
            return fonts.status;
          },
          addEventListener: (_: string, listener: () => void, options?: { once?: boolean }): void => {
            told.set(listener, options?.once === true);
          },
          removeEventListener: (_: string, listener: () => void): void => {
            told.delete(listener);
          },
        },
      });
    });

    afterEach(() => {
      if (own) {
        ranges.getBoundingClientRect = own;
      } else {
        delete ranges.getBoundingClientRect;
      }
      if (ownRects) {
        ranges.getClientRects = ownRects;
      } else {
        delete ranges.getClientRects;
      }
      delete (document as { fonts?: unknown }).fonts;
      vi.useRealTimers();
    });

    /** New rows, columns or sorts, drawn and read. */
    const hand = async (name: string, value: unknown): Promise<void> => {
      give(name, value);
      detect();
      await new Promise((resolve) => setTimeout(resolve, 0));
      detect();
    };
    const widths = (): string[] => {
      return headers().map((th) => th.style.width);
    };
    /** Whether the list is drawn: not held back until it has loaded for the first time, or until a font has arrived. */
    const drawn = (): boolean => {
      return !(frame().closest('.impulse-grid-host') as HTMLElement).classList.contains('held-back');
    };
    /** Whether the loading cover, with its spinner, is over the list. */
    const covered = (): boolean => {
      return element.querySelector('.impulse-grid-loading-overlay') !== null;
    };
    const longer = { name: 'Commendations and citations', description: 'None.', enabled: false, changedBy: 'ada' };
    const shorter = { name: 'Tugs', description: 'None.', enabled: false, changedBy: 'mo' };

    describe('the narrowest a column of text goes', () => {
      // Every text here is on one line, and is read as it always was: the space rule is not read.
      afterEach(() => {
        expect(spaceReads).toBe(0);
      });

      it("is what its heading and the longest value it shows need, with the cell's padding and line and two pixels to spare", async () => {
        await plain();
        frameIs(phone);

        expect([name, changedBy]).toEqual([131, 111]);
        expect(table().style.minWidth).toBe(`${narrowest}px`);
        expect(widths()).toEqual([`${name}px`, `${text}px`, '64px', `${changedBy}px`, '66px']);
      });

      it("is never more than the library's one width: a column whose values need more stays at it and wraps them there", async () => {
        await plain();
        frameIs(phone);

        // "Cites a pilot for a sortie flown well." needs more than twice the width.
        expect(cellOf(38)).toBeGreaterThan(2 * text);
        expect(widths()[1]).toBe(`${text}px`);
      });

      it('is never less than the least a column goes, whatever little it holds', async () => {
        const fixture = TestBed.createComponent(AppGridComponent);
        fixture.componentRef.setInput('rowData', [{ mark: '' }]);
        fixture.componentRef.setInput('columnDefs', [
          { id: 'mark', hideHeader: true },
          { id: 'more' },
          { id: 'again' },
        ]);
        element = fixture.nativeElement as HTMLElement;
        detect = (): void => fixture.detectChanges();
        await settle(fixture);
        frameIs(100);

        expect(widths()[0]).toBe('48px');
      });

      it("counts the marks beside a heading's words, the sort's arrow in the room kept for it and the filter's button after it, so they stay whole", async () => {
        await plain();
        await hand('sorts', [{ field: 'changedBy', direction: 'asc' }]);
        await hand('filterability', { changedBy: 'always' });
        const heading = headers()[3];
        const words = heading.querySelector('.col-header') as HTMLElement;
        const mark = heading.querySelector('.sort-icon') as HTMLElement;
        const label = heading.querySelector('.header-label') as HTMLElement;
        const filter = heading.querySelector('.header-cell > .filter-trigger') as HTMLElement;
        expect([mark, filter].map((drawn) => drawn !== null)).toEqual([true, true]);
        // The words end at 80; the arrow, after a gap of 2, ends at 96, where the label
        // ends; the filter's button is 22 wide after it.
        placed.set(words, { left: 0, right: 80 });
        placed.set(mark, { left: 82, right: 96 });
        placed.set(label, { left: 0, right: 96 });
        placed.set(filter, { left: 96, right: 118 });
        frameIs(phone);

        expect(widths()[3]).toBe(`${wordsOf(10) + 16 + 22}px`);
        expect(widths()[3]).toBe(`${changedBy + 22}px`);
      });

      it("keeps the room of a sort's arrow in every heading a person can sort by, from the start: a column as wide as its heading needs does not grow when they first sort by it", async () => {
        await plain();
        frameIs(phone);
        expect(changedBy).toBe(wordsOf(10) + arrow);
        expect(widths()[3]).toBe(`${changedBy}px`);

        await hand('sorts', [{ field: 'changedBy', direction: 'asc' }]);
        const heading = headers()[3];
        placed.set(heading.querySelector('.col-header') as HTMLElement, { left: 0, right: 80 });
        placed.set(heading.querySelector('.sort-icon') as HTMLElement, { left: 82, right: 96 });
        // The arrow is drawn in the room kept for it: the next read finds nothing more to need.
        await hand('sorts', [{ field: 'changedBy', direction: 'desc' }]);
        expect(widths()[3]).toBe(`${changedBy}px`);

        // The sort moves to another column: the arrow goes, and the column keeps its width.
        await hand('sorts', [{ field: 'name', direction: 'asc' }]);
        expect(widths()[3]).toBe(`${changedBy}px`);
      });

      it("keeps for the arrow what the list's stylesheet draws it at: the arrow's 14 pixels and the gap of 2 before it", async () => {
        await plain();
        await hand('sortable', false);
        frameIs(phone);
        // What the heading needs as words alone, and what it needs once a person can sort
        // by it: the difference is the room the list keeps for the arrow.
        const asWords = parseFloat(widths()[3]);
        await hand('sortable', true);
        const kept = parseFloat(widths()[3]) - asWords;
        expect(asWords).toBe(wordsOf(10));

        /** How many pixels a rule of the stylesheet gives a property. */
        const drawnAt = (rule: string, property: string): number => {
          const lengths = Array.from(rule.matchAll(/(?:^|[\s;])([a-z-]+):\s*(\d+)px/g));
          return Number(lengths.find(([, name]) => name === property)?.[2]);
        };
        const arrowIs = drawnAt(declares(['.sort-icon']), 'width');
        const gapIs = drawnAt(declares(['.header-label'], ['.header-words']), 'gap');
        expect([arrowIs, gapIs]).toEqual([14, 2]);
        expect(kept).toBe(arrowIs + gapIs);
        expect(arrow).toBe(kept);
      });

      it('grows by what a second sort draws past the room kept, and by no more: the number that says which sort the column is, the arrow being in the room kept for it', async () => {
        await plain();
        frameIs(phone);
        const unsorted = parseFloat(widths()[3]);
        await hand('sorts', [
          { field: 'name', direction: 'asc' },
          { field: 'changedBy', direction: 'asc' },
        ]);
        const heading = headers()[3];
        const number = heading.querySelector('.sort-priority') as HTMLElement;
        expect(number.textContent).toBe('2');
        // The number is drawn after the arrow and ends 6 pixels past it.
        placed.set(heading.querySelector('.col-header') as HTMLElement, { left: 0, right: 80 });
        placed.set(heading.querySelector('.sort-icon') as HTMLElement, { left: 82, right: 96 });
        placed.set(number, { left: 96, right: 102 });
        await hand('sorts', [
          { field: 'name', direction: 'desc' },
          { field: 'changedBy', direction: 'asc' },
        ]);

        expect(widths()[3]).toBe(`${changedBy + 6}px`);
        // The arrow and the gap before it are in the room the heading kept from the start:
        // the column grows by the number alone, not by the arrow and the number.
        expect(parseFloat(widths()[3]) - unsorted).toBe(6);
      });

      it('keeps no such room in a heading with nothing to press: a list told its rows have one order', async () => {
        await plain();
        await hand('sortable', false);
        frameIs(phone);

        expect(headers()[3].querySelector('button.header-label')).toBeNull();
        expect(widths()[3]).toBe(`${wordsOf(10)}px`);
      });

      it('keeps no such room in the heading of a column that opts out of sorting, and keeps it in the others', async () => {
        const fixture = TestBed.createComponent(AppGridComponent);
        fixture.componentRef.setInput('rowData', [{ flag: 'x', changedBy: 'mo' }]);
        fixture.componentRef.setInput('columnDefs', [
          { id: 'flag', header: 'Commendation' },
          { id: 'changedBy', sortable: false },
          { id: 'more' },
        ]);
        element = fixture.nativeElement as HTMLElement;
        detect = (): void => fixture.detectChanges();
        await settle(fixture);
        frameIs(100);

        expect(widths().slice(0, 2)).toEqual([`${headingOf(12)}px`, `${wordsOf(10)}px`]);
      });

      it('measures what a cell draws, not what it is written with: a check is as wide as its icon', async () => {
        const fixture = TestBed.createComponent(AppGridComponent);
        fixture.componentRef.setInput('rowData', [{ name: 'Commendations', enabled: true }]);
        fixture.componentRef.setInput('columnDefs', [{ id: 'name' }, { id: 'enabled', header: 'On' }, { id: 'more' }]);
        element = fixture.nativeElement as HTMLElement;
        detect = (): void => fixture.detectChanges();
        await settle(fixture);
        frameIs(100);

        // The icon's 30 pixels, not the five letters it is written with, and more than the
        // least a column goes.
        expect(cells(0)[1].querySelector('mat-icon.cell-yes')?.textContent).toBe('check');
        expect(widths()[1]).toBe(`${30 + aroundCell + spare}px`);
        expect(30 + aroundCell + spare).toBeGreaterThan(48);
        expect(5 * character + aroundCell + spare).toBeGreaterThan(30 + aroundCell + spare);
      });

      it('is the same for the first column, which is held at it: the held width and the room kept beside it follow', async () => {
        await plain();
        frameIs(phone);

        expect(held()).toBe(true);
        expect(frame().style.getPropertyValue('--impulse-grid-held-width')).toBe(`${name}px`);
      });

      it("stays at the library's width where nothing is laid out to be read", async () => {
        await plain();
        frameIs(0);
        expect(reads).toBe(0);
        expect(table().style.minWidth).toBe(`${columnsAtTheirNarrowest}px`);
      });
    });

    // A dialog grows open: Material draws its surface, and the list in it, at nine tenths of
    // its size and more until it has opened, and a browser hands back what it draws.
    describe('a list that something around it draws smaller or larger than it is laid out', () => {
      it('lays a rule out with the list, a hundred pixels long, that takes no room and is not seen', async () => {
        await plain();
        const rule = element.querySelector('.impulse-grid-host > .scale-rule');
        expect(rule).not.toBeNull();
        expect(rule?.textContent).toBe('');
        // What jsdom lays out for it, the spec does (`ruleLength`): the stylesheet is what a browser goes by.
        const drawnAs = declares(['.scale-rule']);
        expect(drawnAs).toMatch(new RegExp(`width:\\s*${ruleLength}px`));
        expect(drawnAs).toMatch(/position:\s*absolute/);
        expect(drawnAs).toMatch(/height:\s*0/);
        expect(drawnAs).toMatch(/visibility:\s*hidden/);
      });

      it('needs what it is laid out at, not what it is drawn at: a list read while its dialog grows open keeps its longest value whole once the dialog has opened', async () => {
        for (const drawnBy of [0.8, 0.907, 0.937, 0.94, 1.1, 1.25]) {
          scale = drawnBy;
          await plain();
          frameIs(phone);

          expect(widths()).toEqual([`${name}px`, `${text}px`, '64px', `${changedBy}px`, '66px']);
          expect(table().style.minWidth).toBe(`${narrowest}px`);
        }
        // What the same reads come to taken as drawn: seven pixels short for "Commendations" at 0.937.
        expect(Math.ceil(Math.fround(13 * character * 0.937) + aroundCell) + spare).toBe(name - 6);
      });

      it('brings a length back to the pixel it was laid out at: what the division leaves over does not carry a whole number of pixels on to the next', async () => {
        // "Commendations" is laid out 104 wide, and drawn at 0.937 a browser hands back a
        // length that comes back as a hair more than 104.
        scale = 0.937;
        expect(asDrawn(13 * character) / (asDrawn(ruleLength) / ruleLength)).toBeGreaterThan(13 * character);
        await plain();
        frameIs(phone);

        expect(widths()[0]).toBe(`${name}px`);
      });

      it("reads the marks beside a heading's words as they are laid out too", async () => {
        scale = 0.907;
        await plain();
        await hand('sorts', [{ field: 'changedBy', direction: 'asc' }]);
        await hand('filterability', { changedBy: 'always' });
        const heading = headers()[3];
        const words = heading.querySelector('.col-header') as HTMLElement;
        const mark = heading.querySelector('.sort-icon') as HTMLElement;
        const label = heading.querySelector('.header-label') as HTMLElement;
        const filter = heading.querySelector('.header-cell > .filter-trigger') as HTMLElement;
        // Laid out as in the case of the marks above: the words to 80, the arrow to 96,
        // where the label ends, and the filter's button 22 wide after it.
        placed.set(words, { left: 0, right: 80 });
        placed.set(mark, { left: 82, right: 96 });
        placed.set(label, { left: 0, right: 96 });
        placed.set(filter, { left: 96, right: 118 });
        frameIs(phone);

        expect(widths()[3]).toBe(`${changedBy + 22}px`);
      });

      it('reads a second sort past the room kept for the arrow as it is laid out', async () => {
        scale = 0.8;
        await plain();
        await hand('sorts', [
          { field: 'name', direction: 'asc' },
          { field: 'changedBy', direction: 'asc' },
        ]);
        const heading = headers()[3];
        const words = heading.querySelector('.col-header') as HTMLElement;
        const label = heading.querySelector('.header-label') as HTMLElement;
        const last = label.lastElementChild as HTMLElement;
        expect(last).not.toBe(words);
        // The arrow and the number after it end 26 past the words: 10 past the room kept.
        placed.set(words, { left: 0, right: 80 });
        placed.set(last, { left: 98, right: 106 });
        placed.set(label, { left: 0, right: 106 });
        frameIs(phone);

        expect(widths()[3]).toBe(`${changedBy + 10}px`);
      });

      it("reads an icon's box and the longest line of a list drawn a line each as they are laid out too", async () => {
        scale = 0.8;
        const fixture = TestBed.createComponent(AppGridComponent);
        fixture.componentRef.setInput('rowData', [
          {
            name: 'Ada',
            standing: 'Cleared',
            [iconCellKey('standing')]: 'verified_user',
            roles: ['Reader', 'Deck warden'],
          },
        ]);
        fixture.componentRef.setInput('columnDefs', [
          { id: 'name' },
          { id: 'standing', header: 'Is', iconConfig: { icons: { Cleared: 'verified_user' } } },
          { id: 'roles', lines: true },
          { id: 'more' },
        ]);
        element = fixture.nativeElement as HTMLElement;
        detect = (): void => fixture.detectChanges();
        await settle(fixture);
        frameIs(100);

        // An icon's box is 24 and "Deck warden" eleven characters, each drawn at eight tenths of that.
        expect(asDrawn(24)).toBeLessThan(20);
        expect(widths().slice(1, 3)).toEqual([`${24 + aroundCell + spare}px`, `${cellOf(11)}px`]);
      });

      describe('drawn at no size at all', () => {
        const view = document.defaultView as Window;
        const own = ['requestAnimationFrame', 'cancelAnimationFrame'].map((name): [string, unknown] => {
          return [name, Reflect.get(view, name)];
        });
        /** The frames the list has asked the page for, which a case draws when it says. */
        let asked: Map<number, FrameRequestCallback>;
        const nextFrame = (): void => {
          const due = Array.from(asked.values());
          asked.clear();
          due.forEach((draw) => draw(0));
          detect();
        };

        beforeEach(() => {
          asked = new Map();
          let last = 0;
          view.requestAnimationFrame = (draw: FrameRequestCallback): number => {
            asked.set(++last, draw);
            return last;
          };
          view.cancelAnimationFrame = (id: number): void => {
            asked.delete(id);
          };
        });

        afterEach(() => {
          own.forEach(([name, was]) => Reflect.set(view, name, was));
        });

        it('reads nothing off it, keeps nothing and draws nothing of a list it has never read, and reads and draws it at the first frame that draws it at some size', async () => {
          scale = 0;
          await plain();
          frameIs(phone);
          expect(reads).toBe(0);
          expect(widths()[0]).toBe(`${text}px`);
          expect(drawn()).toBe(false);
          expect(asked.size).toBe(1);

          // A frame later it is still drawn at no size: it asks for the next, and for one only.
          nextFrame();
          await hand('rowData', [rows[0], shorter]);
          expect(reads).toBe(0);
          expect(drawn()).toBe(false);
          expect(asked.size).toBe(1);

          scale = 0.5;
          nextFrame();
          expect(drawn()).toBe(true);
          expect(widths()).toEqual([`${name}px`, `${text}px`, '64px', `${changedBy}px`, '66px']);
          expect(asked.size).toBe(0);
        });

        it('keeps a list a person has seen as it is while it is drawn at no size, and reads it again at the first frame that draws it at some size', async () => {
          await plain([shorter]);
          frameIs(phone);
          expect(drawn()).toBe(true);
          expect(widths()[0]).toBe(`${headingOf(4)}px`);
          const read = reads;

          // Something around the list draws it at no size, and a longer value arrives meanwhile.
          scale = 0;
          await hand('rowData', rows);
          expect(reads).toBe(read);
          expect(drawn()).toBe(true);
          expect(widths()[0]).toBe(`${headingOf(4)}px`);
          expect(asked.size).toBe(1);

          scale = 1;
          nextFrame();
          expect(drawn()).toBe(true);
          expect(widths()[0]).toBe(`${name}px`);
          expect(asked.size).toBe(0);
        });

        it('gives up the frame it asked for once it has left', async () => {
          scale = 0;
          await plain();
          frameIs(phone);
          expect(asked.size).toBe(1);
          const [its] = asked.keys();

          // The page may ask for a frame of its own as the list leaves: the list's is the one given up.
          leave();
          expect(asked.has(its)).toBe(false);
        });
      });
    });

    describe('a need only grows while the list keeps its columns', () => {
      it('grows when a longer value arrives', async () => {
        await plain();
        frameIs(phone);
        await hand('rowData', [longer]);

        // Twenty-seven characters need more than the library's width, which it stays at.
        expect(widths()[0]).toBe(`${text}px`);
        await hand('rowData', [shorter]);
        expect(widths()[0]).toBe(`${text}px`);
      });

      it('does not shrink when a page of shorter values arrives, when the rows are sorted, or when a filter leaves none', async () => {
        await plain();
        frameIs(phone);
        const before = widths();

        await hand('rowData', [shorter]);
        expect(widths()).toEqual(before);
        await hand('sorts', [{ field: 'name', direction: 'desc' }]);
        expect(widths()).toEqual(before);
        await hand('rowData', []);
        expect(widths()).toEqual(before);
        expect(table().style.minWidth).toBe(`${narrowest}px`);
      });

      it('starts again when the columns change, a heading among them: the same rows are then measured anew', async () => {
        await plain();
        frameIs(phone);
        await hand('rowData', [shorter]);
        expect(widths()[0]).toBe(`${name}px`);

        // The same columns, the first under another heading.
        await hand(
          'columnDefs',
          columns.map((col) => (col.id === 'name' ? { ...col, header: 'Flag' } : col)),
        );
        // "Tugs" and "Flag", four characters each: the heading, with the room of its arrow, needs the more.
        expect(widths()[0]).toBe(`${headingOf(4)}px`);
        expect(headingOf(4)).toBeGreaterThan(cellOf(4));
        expect(headingOf(4)).toBeLessThan(name);
      });

      it('starts again when the list is opened again', async () => {
        await plain();
        frameIs(phone);
        leave();

        await plain([shorter]);
        frameIs(phone);
        // "Tugs" under "Name": the heading, with the room of its arrow, needs the more.
        expect(widths()[0]).toBe(`${headingOf(4)}px`);
      });
    });

    describe("a width that is not the library's to choose", () => {
      it('a width a person dragged wins over what the column needs, and stays through other rows', async () => {
        await plain();
        frameIs(phone);
        // The drag starts from the width the column is drawn at.
        placed.set(headers()[0], { left: 0, right: name });
        drag(0, 60);
        expect(headers()[0].style.width).toBe(`${name + 60}px`);

        await hand('rowData', [shorter]);
        expect(headers()[0].style.width).toBe(`${name + 60}px`);
        await hand('rowData', [longer]);
        expect(headers()[0].style.width).toBe(`${name + 60}px`);
        expect(table().style.minWidth).toBe(`${narrowest + 60}px`);
      });

      it('a width a person dragged narrower than the column needs is theirs too', async () => {
        await plain();
        frameIs(phone);
        drag(0, -500);

        expect(headers()[0].style.width).toBe('48px');
        await hand('rowData', [longer]);
        expect(headers()[0].style.width).toBe('48px');
      });

      it('a width the page declared wins over what the column needs: more or less, it is drawn as declared and never read', async () => {
        await plain();
        frameIs(phone);

        // "Enabled" needs more than the 64 its column declares.
        expect(headingOf(7)).toBeGreaterThan(64);
        expect(widths()[2]).toBe('64px');
        expect(table().style.minWidth).toBe(`${narrowest}px`);
      });
    });

    describe('when a list scrolls', () => {
      it("a list that fits with every value whole is drawn as it always was, no column of text given a width; at the library's width for each, the room left over is the column's whose value does not fit on one line", async () => {
        await plain();
        frameIs(wide);

        expect(widths()).toEqual(['', '', '64px', '', '66px']);
        expect(held()).toBe(false);
        // A frame that holds each column of text at the library's width: Description's longest
        // value does not fit on one line there, so what the frame has over the columns at their
        // narrowest is Description's. Name and Changed By are held at what they need, and Description,
        // given no width, takes all that they leave.
        frameIs(columnsAtTheirNarrowest);
        expect(held()).toBe(false);
        expect(widths()).toEqual([`${name}px`, '', '64px', `${changedBy}px`, '66px']);
      });

      it('a list that fits once its columns are as narrow as they need does not scroll: what the frame has over that goes to the column whose value does not fit on one line, and the others stay at what they need', async () => {
        await plain();
        // Ten more than the columns need. Description's longest value does not fit on one line
        // at its narrowest: the ten are Description's. Name and Changed By are held at what they
        // need, and Description is the column given no width, which takes what is left.
        const descriptionTakesTheRest = [`${name}px`, '', '64px', `${changedBy}px`, '66px'];
        frameIs(narrowest + 10);
        expect(held()).toBe(false);
        expect(widths()).toEqual(descriptionTakesTheRest);

        // Sixty more, where half of what Description leaves at the library's width holds
        // Name: Description's too, and Name is not let go to share them.
        frameIs(narrowest + 60);
        expect(held()).toBe(false);
        expect(widths()).toEqual(descriptionTakesTheRest);

        // Seventy-eight more, where a third of the frame is the library's width: the value
        // still does not fit on one line there, and the frame's room is still Description's.
        frameIs(narrowest + 78);
        expect(held()).toBe(false);
        expect(widths()).toEqual(descriptionTakesTheRest);
      });

      it('scrolls only in a frame narrower than its columns at their narrowest, to the pixel, and is in the same state at the same width from either side', async () => {
        await plain();
        const at = (width: number): [boolean, string[]] => {
          frameIs(width);
          return [held(), widths()];
        };
        // Description's longest value does not fit on one line at its narrowest. In a frame
        // the columns fit it is the one given no width, and takes what the others leave: nothing over what it
        // needs in the frame that holds them to the pixel, and a pixel in the next.
        const fits: [boolean, string[]] = [false, [`${name}px`, '', '64px', `${changedBy}px`, '66px']];
        const scrolls: [boolean, string[]] = [true, [`${name}px`, `${text}px`, '64px', `${changedBy}px`, '66px']];

        expect(at(narrowest)).toEqual(fits);
        expect(at(narrowest - 1)).toEqual(scrolls);
        expect(at(narrowest)).toEqual(fits);
        expect(at(narrowest + 1)).toEqual(fits);
        expect(at(narrowest)).toEqual(fits);
        expect(at(narrowest - 1)).toEqual(scrolls);
        // What it needs does not move with the frame.
        expect(table().style.minWidth).toBe(`${narrowest}px`);
      });

      it('leaves one column of text without a width in every frame its columns fit, so that the table is as wide as the frame and no wider, and gives every one a width only in a frame that scrolls', async () => {
        // A table whose every column carries a width is drawn as wide as they and its border
        // add up to: past a frame they fill to the pixel, which would then scroll sideways.
        const withAWidth = (): number => [0, 1, 3].filter((column) => widths()[column] !== '').length;
        const everyFrameFrom = (least: number): void => {
          expect(table().style.minWidth).toBe(`${least}px`);
          // From the frame the columns fill to the pixel, past the one every value is whole in.
          for (let width = least; width <= least + 300; width++) {
            frameIs(width);
            expect(withAWidth(), `in a frame of ${width}`).toBeLessThan(3);
          }
          frameIs(wide);
          expect(withAWidth()).toBe(0);
          // A pixel under what the columns need: each at its narrowest, and the frame scrolls.
          frameIs(least - 1);
          expect(withAWidth()).toBe(3);
        };

        // One column whose value does not fit on one line at its narrowest, and then two.
        await plain();
        frameIs(wide);
        everyFrameFrom(narrowest);
        await hand('rowData', [longer, ...rows]);
        everyFrameFrom(text + text + 64 + changedBy + 66);
      });

      it('holds its first column while the widest of the others, as narrow as that one goes, is whole beside it, and lets it go a pixel under that', async () => {
        await plain();
        // Name is held at the 131 it needs; Description, at the library's width, is the
        // widest of those that scroll.
        frameIs(name + text);
        expect(held()).toBe(true);
        frameIs(name + text - 1);
        expect(held()).toBe(false);
        expect(widths()).toEqual([`${name}px`, `${text}px`, '64px', `${changedBy}px`, '66px']);

        // Without Description the widest is Changed By, at the 111 its heading needs.
        await hand('columnDefs', [columns[0], columns[2], columns[3], columns[4]]);
        expect(widths()).toEqual([`${name}px`, '64px', `${changedBy}px`, '66px']);
        frameIs(name + changedBy);
        expect(held()).toBe(true);
        frameIs(name + changedBy - 1);
        expect(held()).toBe(false);
      });
    });

    describe('the room a frame has left over', () => {
      // Description's longest value, "Cites a pilot for a sortie flown well.", is thirty-eight
      // characters: more than the library's width holds, so it does not fit on one line in its
      // column at its narrowest.
      const whole = cellOf(38);
      // "Commendations and citations" is twenty-seven: a Name that does not fit on one line at
      // its narrowest either.
      const longName = cellOf(27);

      it('goes first to the column whose value does not fit on one line: in a frame wide enough for every value, every value is whole', async () => {
        await plain();
        expect(whole).toBeGreaterThan(text);
        // An equal share of this frame is more than Name and Changed By need and less than
        // Description does: shared equally, the one column whose value does not fit on one line
        // would still wrap it.
        // Description and Name keep what they need, and Changed By, the last to share, is
        // given no width and takes what is left, which is what it needs to the pixel.
        frameIs(name + whole + 64 + changedBy + 66);

        expect(held()).toBe(false);
        expect(widths()).toEqual([`${name}px`, `${whole}px`, '64px', '', '66px']);
      });

      it('is shared by two columns whose values do not fit on one line, the one that lacks least given all it lacks first', async () => {
        await plain([longer, ...rows]);
        expect(longName).toBeGreaterThan(text);
        const bothAtTheirNarrowest = text + text + 64 + changedBy + 66;

        // A hundred over: fifty each, and neither is whole. Name is given its fifty, and
        // Description, the one of the two that lacks more, is given no width and takes what is left.
        frameIs(bothAtTheirNarrowest + 100);
        expect(widths()).toEqual([`${text + 50}px`, '', '64px', `${changedBy}px`, '66px']);
        // Two hundred and fifty over: Name lacks 83 and is whole; Description takes the rest.
        frameIs(bothAtTheirNarrowest + 250);
        expect(longName - text).toBe(83);
        expect(widths()).toEqual([`${longName}px`, '', '64px', `${changedBy}px`, '66px']);
        expect(held()).toBe(false);
      });

      it('is shared as it always was once every value is whole: a column that needs more than an equal share keeps what it needs', async () => {
        await plain();
        // Ten over what every value needs. A third of what the declared and the button
        // column leave is under what Description needs, and half of the rest under what
        // Name needs: both keep theirs, and Changed By takes what is left.
        frameIs(name + whole + 64 + changedBy + 66 + 10);
        expect(held()).toBe(false);
        expect(widths()).toEqual([`${name}px`, `${whole}px`, '64px', '', '66px']);
        // Thirty over: Description still needs more than a third, and Name fits in half of the rest.
        frameIs(name + whole + 64 + changedBy + 66 + 30);
        expect(widths()).toEqual(['', `${whole}px`, '64px', '', '66px']);
        // A third of a wide frame holds Description whole: no column of text is given a width.
        frameIs(3 * whole + 64 + 66);
        expect(widths()).toEqual(['', '', '64px', '', '66px']);
        frameIs(3 * whole + 64 + 66 - 1);
        expect(widths()).toEqual(['', `${whole}px`, '64px', '', '66px']);
      });

      it('gives a column no more than the frame is wide, and reads no value of a column that needs all of it', async () => {
        const endless = { name: 'Logs', description: 'x'.repeat(400), enabled: false, changedBy: 'ada' };
        await plain([endless, ...rows]);
        frameIs(narrowest + 200);

        // Description takes all the frame has over the others, and the frame does not scroll:
        // the table needs no more than its columns at their narrowest.
        expect(held()).toBe(false);
        expect(widths()).toEqual([`${name}px`, '', '64px', `${changedBy}px`, '66px']);
        expect(table().style.minWidth).toBe(`${narrowest}px`);
        // Three headings; Name's four values; Description's first, which needs more than the
        // whole frame, and none after it; Changed By's two.
        expect(reads).toBe(3 + 4 + 1 + 2);

        await hand('rowData', [endless, rows[1]]);
        // Name's heading and its two values; Changed By's heading and its two. Nothing of Description.
        expect(reads).toBe(10 + 3 + 3);
      });

      it('reads a column again in a frame wider than the one its value needed all of, and gives it the room it finds there', async () => {
        const long = { name: 'Logs', description: 'x'.repeat(60), enabled: false, changedBy: 'ada' };
        await plain([long, ...rows]);
        // A phone's frame: the value needs more than all of it, and is read no further.
        expect(cellOf(60)).toBeGreaterThan(phone);
        frameIs(phone);
        const narrow = reads;

        // A wide frame holds the value whole, which the list reads again to know: Description
        // keeps what it needs, more than a third of the frame, and the others share the rest.
        frameIs(wide);
        expect(reads).toBeGreaterThan(narrow);
        expect(widths()).toEqual(['', `${cellOf(60)}px`, '64px', '', '66px']);

        // Every value is read to its end now: a frame that changes width asks nothing more.
        const whole = reads;
        frameIs(wide - 100);
        frameIs(wide + 100);
        expect(reads).toBe(whole);
      });

      describe('beside a column that draws its list a line each', () => {
        // Groups, the roles each holds a line each, and how many people are in it. "Inspectors
        // of the far harbor" is twenty-eight characters, a Name that does not fit on one line
        // in its column at its narrowest. "Harbormaster in sector Bastion", thirty, is the longest line: as a column
        // of text it would need more than the library's width as well.
        const groups: RecordData[] = [
          { name: 'Inspectors of the far harbor', roles: ['Harbormaster in sector Bastion', 'Pilot'], members: 2 },
          { name: 'Pilots', roles: ['Pilot'], members: 1 },
        ];
        const groupName = cellOf(28);
        const longestLine = cellOf(30);
        // "Members" is seven characters, more than "2" needs.
        const members = headingOf(7);
        /** The list of groups, its Roles column drawn a line each unless a case says otherwise. */
        const listOfGroups = async (
          roles: { lines?: boolean; width?: number; wraps?: boolean } = { lines: true },
        ): Promise<void> => {
          const fixture = TestBed.createComponent(AppGridComponent);
          fixture.componentRef.setInput('rowData', groups);
          fixture.componentRef.setInput('columnDefs', [{ id: 'name' }, { id: 'roles', ...roles }, { id: 'members' }]);
          element = fixture.nativeElement as HTMLElement;
          detect = (): void => fixture.detectChanges();
          give = (name, value): void => fixture.componentRef.setInput(name, value);
          leave = (): void => fixture.destroy();
          await settle(fixture);
          // A line's box is as wide as the column is drawn, the library's width until it is read.
          lineBox = text - aroundCell;
        };

        it('gives a long line no room of its own: the column whose value does not fit on one line is given what it needs, and the column of lines shares what is left as a column whose values fit does', async () => {
          await listOfGroups();
          expect(groupName).toBeGreaterThan(text);
          expect(longestLine).toBeGreaterThan(text);
          // Room for the Name whole and more. An equal share of the frame is less than the Name
          // needs, which keeps what it needs; Roles and Members share the rest, each more than
          // Roles' narrowest and less than its longest line.
          frameIs(700);

          expect(held()).toBe(false);
          expect(widths()).toEqual([`${groupName}px`, '', '']);
          expect((700 - groupName) / 2).toBeGreaterThan(text);
          expect((700 - groupName) / 2).toBeLessThan(longestLine);
          expect(Array.from(cells(0)[1].querySelectorAll('.cell-line')).map((line) => line.textContent)).toEqual([
            'Harbormaster in sector Bastion',
            'Pilot',
          ]);
        });

        it('is whole by its share alone: in a frame whose equal share holds the long line no column is given a width, and a pixel under it the column of lines is given none still', async () => {
          await listOfGroups();
          frameIs(3 * longestLine);
          expect(widths()).toEqual(['', '', '']);
          // As a column of text, the long line would ask for its width here.
          frameIs(3 * longestLine - 1);
          expect(held()).toBe(false);
          expect(widths()).toEqual(['', '', '']);
        });

        it('stays at its narrowest where not every value can be whole: the room goes to the column of text whose value does not fit on one line', async () => {
          await listOfGroups();
          // Fifty over the columns at their narrowest. Roles and Members keep their narrowest,
          // and the Name, the one column whose value does not fit on one line, takes all fifty:
          // the last to take, it is given no width and takes what is left.
          frameIs(text + text + members + 50);

          expect(held()).toBe(false);
          expect(widths()).toEqual(['', `${text}px`, `${members}px`]);
        });

        it('is a rule of the lines: the same column drawn on one line, its items joined, is given what the joined text needs', async () => {
          await listOfGroups({});
          frameIs(700);

          const joined = 'Harbormaster in sector Bastion,Pilot';
          expect(cells(0)[1].textContent?.trim()).toBe(joined);
          expect(widths()).toEqual([`${groupName}px`, `${cellOf(joined.length)}px`, '']);
        });

        it('keeps a width the page declares and one a person dragged', async () => {
          await listOfGroups({ lines: true, width: 120 });
          frameIs(700);
          expect(widths()[1]).toBe('120px');
          frameIs(3 * longestLine);
          expect(widths()[1]).toBe('120px');

          leave();
          await listOfGroups();
          frameIs(701);
          // The drag starts from the width the column is drawn at, its share of what the Name leaves.
          expect((701 - groupName) / 2).toBe(225);
          placed.set(headers()[1], { left: 0, right: 225 });
          drag(1, 60);
          expect(widths()[1]).toBe('285px');
          frameIs(3 * longestLine);
          expect(widths()[1]).toBe('285px');
        });

        it('draws a line longer than its column over more lines, and cuts it short in a column marked not to wrap', async () => {
          await listOfGroups();
          expect(cells(0)[1].classList.contains('one-line')).toBe(false);
          // Each item on a line of its own, which wraps as any cell's words do.
          expect(declares(['cell-line'], ['one-line'])).toContain('display: block');
          expect(declares(['cell-line'], ['one-line'])).not.toMatch(/overflow/);

          leave();
          await listOfGroups({ lines: true, wraps: false });
          expect(cells(0)[1].classList.contains('one-line')).toBe(true);
          expect(declares(['one-line', 'cell-line'])).toContain('overflow: hidden');
          expect(declares(['one-line', 'cell-line'])).toContain('text-overflow: ellipsis');
        });
      });

      describe('a value longer than its column', () => {
        // An audit log's rows: what was done, and why. "Gave the role Briefing clerk for the
        // whole application" is fifty-four characters, a sentence that needs far more than the
        // library's width on one line. "Covering the briefing desk", twenty-six, is a Reason
        // that needs more than it too.
        const acts: RecordData[] = [
          { what: 'Gave the role Briefing clerk for the whole application', reason: 'Covering the briefing desk' },
          { what: 'Required a new password', reason: '' },
        ];
        const sentence = cellOf(54);
        const why = cellOf(26);
        // Who acted, through an RPC whose name, "GiveCrewSectorGroupRole", is twenty-three
        // characters: one word that needs more than the library's width. The whole value is
        // forty-nine.
        const who = cellOf(49);
        const word = cellOf(23);
        /** Draws a list of these columns over these rows, a list of its own: what a column needs only grows. */
        const listOf = async (rows: RecordData[], columns: ColumnConfig[]): Promise<void> => {
          const fixture = TestBed.createComponent(AppGridComponent);
          fixture.componentRef.setInput('rowData', rows);
          fixture.componentRef.setInput('columnDefs', columns);
          element = fixture.nativeElement as HTMLElement;
          detect = (): void => fixture.detectChanges();
          give = (name, value): void => fixture.componentRef.setInput(name, value);
          leave = (): void => fixture.destroy();
          await settle(fixture);
        };
        /** The list of acts, its What column declaring what a case gives it. */
        const listOfActs = async (what: Partial<ColumnConfig>): Promise<void> => {
          await listOf(acts, [{ id: 'what', ...what }, { id: 'reason' }] as ColumnConfig[]);
        };
        /** The list of who acted and why, its Who column declaring what a case gives it. */
        const listOfWho = async (whoAs: Partial<ColumnConfig>): Promise<void> => {
          await listOf(
            [{ who: 'governor, through the RPC GiveCrewSectorGroupRole', reason: 'Covering the briefing desk' }],
            [{ id: 'who', ...whoAs }, { id: 'reason' }] as ColumnConfig[],
          );
        };

        it('wraps a cell unless its column says not', async () => {
          for (const what of [{}, { wraps: true }]) {
            await listOfActs(what);
            const cell = cells(0)[0];
            expect(cell.textContent?.trim()).toBe('Gave the role Briefing clerk for the whole application');
            expect(getComputedStyle(cell).whiteSpace).toBe('normal');
            expect(getComputedStyle(cell).textOverflow).not.toBe('ellipsis');
            expect([cell.classList.contains('wraps'), cell.classList.contains('one-line')]).toEqual([false, false]);
            leave();
          }
          await listOfActs({});
          expect(declares(['impulse-grid-table', 'td'], ['one-line'])).toContain('overflow-wrap: anywhere');
          leave();

          await listOfActs({ wraps: false });
          for (const row of [0, 1]) {
            const [what, reason] = cells(row);
            expect(what.classList.contains('one-line')).toBe(true);
            expect(getComputedStyle(what).whiteSpace).toBe('nowrap');
            expect(getComputedStyle(what).textOverflow).toBe('ellipsis');
            expect(reason.classList.contains('one-line')).toBe(false);
            expect(getComputedStyle(reason).whiteSpace).toBe('normal');
          }
        });

        it('wraps a heading as a cell, over a column marked not to wrap too', async () => {
          await listOfActs({ wraps: false });
          expect(getComputedStyle(headers()[0]).whiteSpace).toBe('normal');
          const words = declares(['col-header']);
          expect(words).toContain('overflow-wrap: anywhere');
          expect(words).not.toMatch(/(^|[\s;])overflow:/);
          expect(words).not.toContain('text-overflow');
        });

        it('moves none of the room a frame has left over by either option', async () => {
          expect(sentence).toBeGreaterThan(text);
          expect(why).toBeGreaterThan(text);
          // Room for both on one line, and an equal share of it holds the Reason and not the
          // sentence: the What is given what its sentence needs on one line, and the Reason,
          // given no width, takes the rest.
          expect(sentence + why).toBeLessThan(700);
          expect(700 / 2).toBeGreaterThan(why);
          expect(700 / 2).toBeLessThan(sentence);
          for (const what of [{}, { wraps: true }, { wraps: false }, { wholeWords: true }]) {
            await listOfActs(what);
            frameIs(700);

            expect(held()).toBe(false);
            expect(widths(), JSON.stringify(what)).toEqual([`${sentence}px`, '']);
            leave();
          }
        });

        it("makes its column no wider for a word longer than the library's width", async () => {
          expect(who).toBeGreaterThan(text);
          expect(word).toBeGreaterThan(text);
          for (const whoAs of [{}, { wraps: true }]) {
            // A phone 360 wide: the columns do not fit at the library's width, and the frame scrolls.
            await listOfWho(whoAs);
            frameIs(smallPhone);

            expect(widths(), JSON.stringify(whoAs)).toEqual([`${text}px`, `${text}px`]);
            expect(table().style.minWidth).toBe(`${2 * text}px`);
            expect(cells(0)[0].textContent?.trim()).toBe('governor, through the RPC GiveCrewSectorGroupRole');
            leave();
          }
        });

        it('makes its column as wide as its longest word where the column keeps its words whole', async () => {
          await listOfWho({ wholeWords: true });
          frameIs(smallPhone);

          expect(widths()).toEqual([`${word}px`, `${text}px`]);
          expect(table().style.minWidth).toBe(`${word + text}px`);
        });

        it('makes a column that keeps its words whole no wider than its frame: a word longer than that still breaks', async () => {
          await listOfWho({ wholeWords: true });
          frameIs(200);

          expect(word).toBeGreaterThan(200);
          expect(widths()).toEqual(['200px', `${text}px`]);
        });

        it('keeps the words whole and the cells on one line where a column sets both options', async () => {
          await listOfWho({ wholeWords: true, wraps: false });
          frameIs(smallPhone);

          expect(widths()).toEqual([`${word}px`, `${text}px`]);
          expect(cells(0)[0].classList.contains('one-line')).toBe(true);
        });
      });
    });

    describe('reading what is drawn', () => {
      // Every text here is on one line, and is read as it always was: the space rule is not read.
      afterEach(() => {
        expect(spaceReads).toBe(0);
      });

      it('reads once when the list is first laid out, and nothing more for a frame that only changes width', async () => {
        await plain();
        expect(reads).toBe(0);
        frameIs(phone);
        const first = reads;
        expect(first).toBeGreaterThan(0);

        frameIs(wide);
        frameIs(phone);
        detect();
        expect(reads).toBe(first);
      });

      it('reads once where the frame has its width from the first, as in a browser: the report of its size that follows reads nothing more', async () => {
        const laid = Object.getOwnPropertyDescriptor(HTMLElement.prototype, 'clientWidth');
        Object.defineProperty(HTMLElement.prototype, 'clientWidth', {
          configurable: true,
          get(this: HTMLElement): number {
            return this.classList.contains('impulse-grid-scroll') ? phone : 0;
          },
        });
        try {
          await plain();
          const first = reads;
          expect(first).toBeGreaterThan(0);

          frameIs(phone);
          expect(reads).toBe(first);
        } finally {
          if (laid) {
            Object.defineProperty(HTMLElement.prototype, 'clientWidth', laid);
          } else {
            delete (HTMLElement.prototype as { clientWidth?: number }).clientWidth;
          }
        }
      });

      it('works out no width again after a read that found nothing new, so the list is not drawn again for it', async () => {
        const list = await plain();
        frameIs(phone);
        // Counts each time the width the first column is drawn at is worked out.
        let workedOut = 0;
        const watch = TestBed.runInInjectionContext(() =>
          effect(() => {
            list.drawnWidthFor(columns[0]);
            workedOut++;
          }),
        );
        TestBed.tick();
        expect(workedOut).toBe(1);
        const first = reads;

        // Another page of values the list has shown: read, and nothing found that the columns did not have.
        await hand('rowData', [rows[1], rows[0]]);
        TestBed.tick();
        expect(reads).toBeGreaterThan(first);
        expect(workedOut).toBe(1);

        // A longer value: its column needs more, and the widths are worked out again.
        await hand('rowData', [longer]);
        TestBed.tick();
        expect(workedOut).toBe(2);
        watch.destroy();
      });

      it("reads a value once for each column it is shown in, past the library's width as far as the frame is wide, and no column with a width of its own", async () => {
        await plain();
        frameIs(phone);
        // Three headings; Name's three values; Description's three, each past the library's
        // width and none as wide as the frame; Changed By's two, "ada" twice being one.
        // Nothing of the declared column and nothing of the button column.
        expect(reads).toBe(3 + 3 + 3 + 2);

        await hand('rowData', [rows[0], rows[0], shorter]);
        // Each heading and its column's two values, Description's with them.
        expect(reads).toBe(11 + 3 + 3 + 3);
      });

      it('reads once for a change of the rows, and nothing for a turn in which nothing the list draws has changed', async () => {
        await plain();
        frameIs(phone);
        const first = reads;

        detect();
        await hand('rowData', rows);
        expect(reads).toBe(first);
        // What the list would say were it empty is drawn in no column.
        await hand('emptyMessage', 'No flags are declared.');
        expect(reads).toBe(first);
        await hand('rowData', [shorter]);
        expect(reads).toBeGreaterThan(first);
      });

      it("reads nothing while the list is loading, and what it shows once it has loaded: a related record's key, drawn until the record is read, does not hold the column wide", async () => {
        await plain([{ ...shorter, name: 'Sector 9f3c0e2a-5b7d' }]);
        await hand('loading', true);
        frameIs(phone);
        expect(reads).toBe(0);
        expect(widths()[0]).toBe(`${text}px`);

        // The record is read: the row is drawn with its name, and the list has loaded.
        give('rowData', [shorter]);
        await hand('loading', false);
        expect(widths()[0]).toBe(`${headingOf(4)}px`);
        expect(cellOf(20)).toBeGreaterThan(text);
      });

      it('reads once the list has loaded, though nothing it draws has changed', async () => {
        await plain([shorter]);
        await hand('loading', true);
        frameIs(phone);
        expect(widths()[0]).toBe(`${text}px`);

        await hand('loading', false);
        expect(widths()[0]).toBe(`${headingOf(4)}px`);
      });

      it("draws nothing of a list on its first load, not its headings at the library's width, its pager or a loading cover, and draws it whole once it has loaded, each column at what it needs", async () => {
        await plain([]);
        give('page', { offset: 0, hasPrev: false, hasNext: false });
        await hand('loading', true);
        frameIs(phone);
        // Nothing is read, and nothing of the list is drawn: its frame and its pager are
        // hidden where they will be, and no cover with a spinner stands in for them.
        expect(reads).toBe(0);
        expect(drawn()).toBe(false);
        expect(covered()).toBe(false);
        expect(declares(['.held-back', '.impulse-grid-scroll'])).toMatch(/visibility:\s*hidden/);
        expect(declares(['.held-back', '.impulse-grid-pager'])).toMatch(/visibility:\s*hidden/);
        expect(element.querySelector('.held-back > .impulse-grid-pager')).not.toBeNull();
        expect(element.querySelector('.held-back > .impulse-grid-view > .impulse-grid-scroll')).toBe(frame());

        // The rows arrive: the list is read with them and drawn, no column at the library's width first.
        give('rowData', rows);
        await hand('loading', false);
        expect(drawn()).toBe(true);
        expect(covered()).toBe(false);
        expect(widths()).toEqual([`${name}px`, `${text}px`, '64px', `${changedBy}px`, '66px']);
      });

      it('draws a list whose first load brings no rows, or fails, once it has: its headings, each at what it needs, over what the list says', async () => {
        await plain([]);
        await hand('loading', true);
        frameIs(phone);
        expect(drawn()).toBe(false);

        give('emptyMessage', 'This list could not be loaded.');
        await hand('loading', false);
        expect(drawn()).toBe(true);
        expect(widths()[0]).toBe(`${headingOf(4)}px`);
        expect(element.querySelector('.no-records-row')?.textContent).toContain('This list could not be loaded.');
      });

      it('keeps a list a person has seen on the screen, under the loading cover, while it is read again for a page turn, a sort or a filter, and narrows nothing when the rows arrive', async () => {
        await plain();
        frameIs(phone);
        expect(drawn()).toBe(true);
        const seen = widths();

        await hand('loading', true);
        expect(drawn()).toBe(true);
        expect(covered()).toBe(true);
        expect(widths()).toEqual(seen);

        give('rowData', [shorter]);
        await hand('loading', false);
        expect(drawn()).toBe(true);
        expect(covered()).toBe(false);
        expect(widths()).toEqual(seen);
      });

      it('holds a list handed other columns back while it loads with them: those have not been read, and it is drawn whole with their rows', async () => {
        await plain();
        frameIs(phone);
        expect(drawn()).toBe(true);

        // The same columns, the first under another heading, and a load for them.
        give(
          'columnDefs',
          columns.map((col) => (col.id === 'name' ? { ...col, header: 'Flag' } : col)),
        );
        await hand('loading', true);
        expect(drawn()).toBe(false);
        expect(covered()).toBe(false);

        // "Tugs" under "Flag": read anew with the rows the load brought, not kept at what "Commendations" needed.
        give('rowData', [shorter]);
        await hand('loading', false);
        expect(drawn()).toBe(true);
        expect(widths()[0]).toBe(`${headingOf(4)}px`);
        expect(headingOf(4)).toBeLessThan(name);
      });

      it('holds no list back that is not laid out, though it is loading: nothing can be read to end it, and a list that cannot be seen keeps its cover for when it can', async () => {
        await plain([]);
        await hand('loading', true);
        expect(drawn()).toBe(true);
        expect(covered()).toBe(true);
      });

      it('reads again when a font arrives, since every text is then drawn another width, and listens no more once the list has left', async () => {
        await plain();
        frameIs(phone);
        const first = reads;
        expect(fonts.listening).toBe(true);

        fonts.arrived();
        expect(reads).toBeGreaterThan(first);
        leave();
        expect(fonts.listening).toBe(false);
      });

      it('looks again for the cells the Tab key stops on once a font has arrived, since a text is cut or whole by its letters', async () => {
        await plain();
        frameIs(phone);
        // A text is cut short only in a column marked not to wrap: the first is.
        await hand('columnDefs', [{ ...columns[0], wraps: false }, ...columns.slice(1)]);
        const text = element.querySelector('tr.impulse-row td.data-col') as HTMLElement;
        let looks = 0;
        Object.defineProperty(text, 'scrollWidth', {
          configurable: true,
          get: (): number => {
            looks++;
            return 620;
          },
        });
        Object.defineProperty(text, 'clientWidth', { configurable: true, value: 180 });
        const tab = (): boolean =>
          document.body.dispatchEvent(new KeyboardEvent('keydown', { key: 'Tab', bubbles: true }));
        tab();
        tab();
        expect(looks).toBe(1);
        expect(text.getAttribute('tabindex')).toBe('0');

        fonts.arrived();
        tab();
        expect(looks).toBe(2);
      });

      it('grows a column whose text needs more in the letters of a font that arrives, and narrows none: the width a column grew to on a page a person has left stays', async () => {
        await plain();
        frameIs(phone);
        // The person turns to a page of shorter values, and a font the page asked for arrives.
        await hand('rowData', [shorter]);
        fonts.arrived();
        detect();
        expect(widths()).toEqual([`${name}px`, `${text}px`, '64px', `${changedBy}px`, '66px']);

        // A font whose letters are a quarter wider: "Changed By" needs more, and "Tugs" still less than Name has.
        wider = 1.25;
        fonts.arrived();
        detect();
        expect(widths()[3]).toBe(`${changedBy + 20}px`);
        expect(widths()[0]).toBe(`${name}px`);

        // And one whose letters are narrower again narrows nothing.
        wider = 1;
        fonts.arrived();
        detect();
        expect(widths()[3]).toBe(`${changedBy + 20}px`);
        expect(widths()[0]).toBe(`${name}px`);
      });

      it("does not draw a list it has not read while a font is on its way, and draws it whole once the font has arrived, each column at what it needs: no column is seen at the library's width and then narrowed", async () => {
        wider = 1.25;
        fonts.status = 'loading';
        await plain();
        frameIs(phone);
        // Nothing is read in the letters drawn in the font's place, and nothing of the
        // list is drawn: its headings and rows are hidden, with the frame they scroll in.
        expect(reads).toBe(0);
        expect(drawn()).toBe(false);
        const heldBack = declares(['.held-back', '.impulse-grid-scroll']);
        expect(heldBack).toMatch(/visibility:\s*hidden/);
        expect(heldBack).toMatch(/overflow:\s*hidden/);

        // New rows while the font is still on its way are not read either.
        await hand('rowData', [rows[0], shorter]);
        expect(reads).toBe(0);
        expect(drawn()).toBe(false);

        wider = 1;
        fonts.status = 'loaded';
        fonts.arrived();
        detect();
        expect(drawn()).toBe(true);
        expect(widths()).toEqual([`${name}px`, `${text}px`, '64px', `${changedBy}px`, '66px']);
      });

      it("keeps nothing of a pass of reads that started a font on its way, and does not draw the list it read so: what it read was drawn in the font's place", async () => {
        // The first text laid out in a font is what asks the page for it.
        wider = 1.25;
        startsFont = true;
        await plain();
        frameIs(phone);
        expect(reads).toBeGreaterThan(0);
        expect(fonts.status).toBe('loading');
        expect(drawn()).toBe(false);
        expect(Math.ceil(13 * character * 1.25) + aroundCell + spare).toBeLessThan(text);

        startsFont = false;
        wider = 1;
        fonts.status = 'loaded';
        fonts.arrived();
        detect();
        expect(drawn()).toBe(true);
        expect(widths()[0]).toBe(`${name}px`);
      });

      it('waits three seconds for a font and no longer: the list is then read in the letters the screen shows and drawn, and a font that arrives after all grows a column and narrows none', async () => {
        await plain();
        vi.useFakeTimers({ shouldAdvanceTime: true });
        wider = 1.25;
        fonts.status = 'loading';
        frameIs(phone);
        expect(drawn()).toBe(false);

        vi.advanceTimersByTime(2999);
        detect();
        expect(reads).toBe(0);
        expect(drawn()).toBe(false);

        vi.advanceTimersByTime(1);
        detect();
        expect(drawn()).toBe(true);
        // "Commendations" and "Changed By" in letters a quarter wider than the font's.
        const inItsPlace = [
          `${Math.ceil(13 * character * 1.25) + aroundCell + spare}px`,
          `${Math.ceil(10 * character * 1.25) + arrow + aroundHeading + spare}px`,
        ];
        expect([widths()[0], widths()[3]]).toEqual(inItsPlace);
        expect(Math.ceil(13 * character * 1.25) + aroundCell + spare).toBeGreaterThan(name);

        // The font arrives after all, and its letters are narrower: nothing a person has seen narrows.
        wider = 1;
        fonts.status = 'loaded';
        fonts.arrived();
        detect();
        expect(drawn()).toBe(true);
        expect([widths()[0], widths()[3]]).toEqual(inItsPlace);
      });

      it("reads an icon by its box, not by the letters of its name: a column of icons read once the wait for the icons' font has run out is as wide as the icon needs", async () => {
        const fixture = TestBed.createComponent(AppGridComponent);
        fixture.componentRef.setInput('rowData', [
          { name: 'Commendations', enabled: true, standing: 'Cleared', [iconCellKey('standing')]: 'verified_user' },
        ]);
        fixture.componentRef.setInput('columnDefs', [
          { id: 'name' },
          { id: 'enabled', header: 'On' },
          { id: 'standing', header: 'Is', iconConfig: { icons: { Cleared: 'verified_user' } } },
          { id: 'more' },
        ]);
        element = fixture.nativeElement as HTMLElement;
        detect = (): void => fixture.detectChanges();
        await settle(fixture);
        vi.useFakeTimers({ shouldAdvanceTime: true });
        // The icons' font is on its way and does not arrive: each icon is laid out as the
        // letters of its name, which its box clips.
        iconsAsLetters = true;
        fonts.status = 'loading';
        frameIs(100);
        expect(drawn()).toBe(false);
        vi.advanceTimersByTime(3000);
        detect();
        expect(drawn()).toBe(true);

        // A check's box is 30 where "check" is five letters, and the other icon's 24 where
        // "verified_user" is thirteen: each column is as wide as the box needs.
        expect(cells(0)[1].querySelector('mat-icon.cell-yes')?.textContent).toBe('check');
        expect(cells(0)[2].querySelector('mat-icon.cell-icon')?.textContent?.trim()).toBe('verified_user');
        const boxes = [`${30 + aroundCell + spare}px`, `${24 + aroundCell + spare}px`];
        expect(widths().slice(1, 3)).toEqual(boxes);
        expect(5 * character).toBeGreaterThan(30);
        expect(13 * character).toBeGreaterThan(24);

        // The font arrives after all: the icons are drawn, and nothing moves.
        iconsAsLetters = false;
        fonts.status = 'loaded';
        fonts.arrived();
        detect();
        expect(widths().slice(1, 3)).toEqual(boxes);
      });

      it('reads a list drawn a line each by its longest line, not by the box of a line, which is as wide as its cell whatever the line says', async () => {
        const fixture = TestBed.createComponent(AppGridComponent);
        fixture.componentRef.setInput('rowData', [
          { name: 'Ada', roles: ['Reader', 'Deck warden'] },
          { name: 'Mo', roles: ['Reader'] },
        ]);
        fixture.componentRef.setInput('columnDefs', [{ id: 'name' }, { id: 'roles', lines: true }, { id: 'more' }]);
        element = fixture.nativeElement as HTMLElement;
        detect = (): void => fixture.detectChanges();
        await settle(fixture);
        // The column is drawn at the library's width until it is read: its lines' boxes
        // are what that leaves inside the cell's padding and line.
        lineBox = text - aroundCell;
        frameIs(100);

        expect(Array.from(cells(0)[1].querySelectorAll('.cell-line')).map((line) => line.textContent)).toEqual([
          'Reader',
          'Deck warden',
        ]);
        // "Deck warden" is eleven characters, more than the heading needs.
        expect(widths()[1]).toBe(`${cellOf(11)}px`);
        expect(cellOf(11)).toBeGreaterThan(headingOf(5));
        expect(cellOf(11)).toBeLessThan(text);
      });

      it('counts that wait once for the page, not again for each list: a list opened while it runs waits what is left of it, and one opened after it has run out is drawn at once', async () => {
        await plain();
        vi.useFakeTimers({ shouldAdvanceTime: true });
        fonts.status = 'loading';
        frameIs(phone);
        expect(drawn()).toBe(false);
        vi.advanceTimersByTime(2000);
        leave();

        // A second list, two seconds into the wait: it is held back for the third.
        await plain([shorter]);
        frameIs(phone);
        expect(drawn()).toBe(false);
        vi.advanceTimersByTime(1000);
        detect();
        expect(drawn()).toBe(true);
        leave();

        // A third, after the wait has run out, the font still on its way.
        await plain([shorter]);
        frameIs(phone);
        expect(fonts.status).toBe('loading');
        expect(drawn()).toBe(true);
        expect(widths()[0]).toBe(`${headingOf(4)}px`);
      });

      it('ends that wait when the fonts arrive, though no list is on the screen then: the next font to be on its way is waited for from its own start', async () => {
        await plain();
        vi.useFakeTimers({ shouldAdvanceTime: true });
        fonts.status = 'loading';
        frameIs(phone);
        expect(drawn()).toBe(false);
        vi.advanceTimersByTime(1000);
        leave();

        // The fonts arrive with no list to hear of it, and long after another is on its way.
        fonts.status = 'loaded';
        fonts.arrived();
        vi.advanceTimersByTime(5000);
        fonts.status = 'loading';

        await plain([shorter]);
        frameIs(phone);
        expect(drawn()).toBe(false);
        fonts.status = 'loaded';
        fonts.arrived();
        detect();
        expect(drawn()).toBe(true);
        expect(widths()[0]).toBe(`${headingOf(4)}px`);
      });

      it('holds a list back from when it first knows of the font, though it is loading then, and counts the wait from then: its headings are not drawn under the loading cover and taken away when its rows arrive', async () => {
        await plain([shorter]);
        vi.useFakeTimers({ shouldAdvanceTime: true });
        fonts.status = 'loading';
        give('loading', true);
        frameIs(phone);
        expect(drawn()).toBe(false);
        vi.advanceTimersByTime(2000);

        // The list has loaded, two seconds into the wait: it is held back for the third.
        await hand('loading', false);
        expect(reads).toBe(0);
        expect(drawn()).toBe(false);
        vi.advanceTimersByTime(1000);
        detect();
        expect(drawn()).toBe(true);
        expect(widths()[0]).toBe(`${headingOf(4)}px`);
      });

      it('keeps a list it held back for a font held back until it is read: one still loading when the wait runs out is drawn whole once it has loaded', async () => {
        await plain([shorter]);
        vi.useFakeTimers({ shouldAdvanceTime: true });
        fonts.status = 'loading';
        give('loading', true);
        frameIs(phone);
        expect(drawn()).toBe(false);

        // The wait runs out, and the font arrives after all, while the list is loading.
        vi.advanceTimersByTime(3000);
        detect();
        fonts.status = 'loaded';
        fonts.arrived();
        detect();
        expect(reads).toBe(0);
        expect(drawn()).toBe(false);

        await hand('loading', false);
        expect(drawn()).toBe(true);
        expect(widths()[0]).toBe(`${headingOf(4)}px`);
      });

      it('reads nothing once it has left, though its wait for a font runs out after', async () => {
        await plain();
        vi.useFakeTimers({ shouldAdvanceTime: true });
        fonts.status = 'loading';
        frameIs(phone);
        expect(drawn()).toBe(false);

        leave();
        vi.advanceTimersByTime(3000);
        expect(reads).toBe(0);
      });

      it('never takes a list a person has seen off the screen for a font: it keeps the widths it was drawn at, is not read while the font is on its way, and grows when the font has arrived', async () => {
        await plain();
        frameIs(phone);
        const before = widths();
        const first = reads;
        expect(drawn()).toBe(true);

        // A font is asked for, and a longer value arrives while it is on its way.
        fonts.status = 'loading';
        await hand('rowData', [longer]);
        expect(reads).toBe(first);
        expect(drawn()).toBe(true);
        expect(widths()).toEqual(before);

        fonts.status = 'loaded';
        fonts.arrived();
        detect();
        expect(drawn()).toBe(true);
        expect(widths()[0]).toBe(`${text}px`);
      });

      it('holds back a list handed other columns while a font is on its way: those have not been read, and what they were drawn at now would narrow', async () => {
        await plain();
        frameIs(phone);
        expect(drawn()).toBe(true);

        fonts.status = 'loading';
        await hand(
          'columnDefs',
          columns.map((col) => (col.id === 'name' ? { ...col, header: 'Flag' } : col)),
        );
        expect(drawn()).toBe(false);

        fonts.status = 'loaded';
        fonts.arrived();
        detect();
        expect(drawn()).toBe(true);
        // "Commendations" under "Flag".
        expect(widths()[0]).toBe(`${name}px`);
      });
    });

    // A browser draws a text over several lines where its column wraps its words, and a
    // heading over two where it has too little room: the box around the text is then no
    // wider than the room it was drawn in, wherever its lines happened to break. The list
    // reads what the text takes on one line all the same: its words, each as it is drawn,
    // and a space, as wide as the list's space rule, between each two.
    describe('a text drawn over several lines', () => {
      /** "Covers the desk": fifteen characters, three words. */
      const desk = cellOf(15);
      /** A list holding these values in its What column, beside a Reason column that holds none. */
      const listOf = async (values: string[]): Promise<void> => {
        const fixture = TestBed.createComponent(AppGridComponent);
        fixture.componentRef.setInput(
          'rowData',
          values.map((what) => ({ what, reason: '' })),
        );
        fixture.componentRef.setInput('columnDefs', [{ id: 'what' }, { id: 'reason' }]);
        element = fixture.nativeElement as HTMLElement;
        detect = (): void => fixture.detectChanges();
        give = (name, value): void => fixture.componentRef.setInput(name, value);
        leave = (): void => fixture.destroy();
        await settle(fixture);
      };
      /** How many lines what an element holds is drawn over. */
      const linesOf = (drawn: Element): number => {
        const range = document.createRange();
        range.selectNodeContents(drawn);
        return range.getClientRects().length;
      };

      it('needs what it needs on one line, wherever its lines broke', async () => {
        // Its lines broken at spaces, two words on the first; and every word on a line of its own.
        for (const [box, lines] of [
          [90, 2],
          [50, 3],
        ]) {
          await listOf(['Covers the desk']);
          boxed.set(cells(0)[0], box);
          expect(linesOf(cells(0)[0])).toBe(lines);
          frameIs(100);

          expect(widths()[0]).toBe(`${desk}px`);
          leave();
        }
        // A word longer than its box, drawn in pieces: "Extraordinary", thirteen characters,
        // in a box of 60, and "go" on a line after it.
        await listOf(['Extraordinary go']);
        boxed.set(cells(0)[0], 60);
        expect(linesOf(cells(0)[0])).toBe(3);
        frameIs(100);

        expect(widths()[0]).toBe(`${cellOf(16)}px`);
      });

      it("reads how wide a space is off the list's rule, once in a pass", async () => {
        spaceRule = 5;
        await listOf(['Covers the desk', 'Holds the bay']);
        boxed.set(cells(0)[0], 50);
        boxed.set(cells(1)[0], 50);
        expect([linesOf(cells(0)[0]), linesOf(cells(1)[0])]).toEqual([3, 3]);
        frameIs(100);

        // Thirteen characters of words and two spaces of five: 141.
        expect(widths()[0]).toBe(`${13 * character + 2 * 5 + aroundCell + spare}px`);
        expect(spaceReads).toBe(1);
      });

      it('needs what it is laid out at, not what it is drawn at', async () => {
        scale = 0.8;
        await listOf(['Covers the desk']);
        boxed.set(cells(0)[0], 50);
        expect(linesOf(cells(0)[0])).toBe(3);
        frameIs(100);

        expect(widths()[0]).toBe(`${desk}px`);
      });

      it('reads a line of a cell drawn a line each, itself drawn over two lines, by what the line needs on one', async () => {
        const fixture = TestBed.createComponent(AppGridComponent);
        fixture.componentRef.setInput('rowData', [{ name: 'Ada', roles: ['Reader', 'Deck warden'] }]);
        fixture.componentRef.setInput('columnDefs', [{ id: 'name' }, { id: 'roles', lines: true }, { id: 'more' }]);
        element = fixture.nativeElement as HTMLElement;
        detect = (): void => fixture.detectChanges();
        await settle(fixture);
        const line = cells(0)[1].querySelectorAll('.cell-line')[1];
        expect(line.textContent).toBe('Deck warden');
        boxed.set(line, 50);
        expect(linesOf(line)).toBe(2);
        frameIs(100);

        // "Deck warden" is eleven characters.
        expect(widths()[1]).toBe(`${cellOf(11)}px`);
      });

      it("reads a heading's words drawn over two lines by what they need on one, with the room of the marks beside them", async () => {
        const fixture = TestBed.createComponent(AppGridComponent);
        fixture.componentRef.setInput('rowData', [{ changedWhen: 'today', more: '' }]);
        fixture.componentRef.setInput('columnDefs', [{ id: 'changedWhen', header: 'Changed when' }, { id: 'more' }]);
        element = fixture.nativeElement as HTMLElement;
        detect = (): void => fixture.detectChanges();
        await settle(fixture);
        const words = headers()[0].querySelector('.col-header') as HTMLElement;
        expect(words.textContent?.trim()).toBe('Changed when');
        // One word to a line in a box of 64.
        boxed.set(words, 64);
        expect(linesOf(words)).toBe(2);
        frameIs(100);

        expect(widths()[0]).toBe(`${headingOf(12)}px`);
        expect(headingOf(12)).toBe(127);
      });

      it("lays a rule out with the list, one space in the list's type, that takes no room, holds no text and is not seen", async () => {
        await listOf(['Covers the desk']);
        const rule = element.querySelector('.impulse-grid-host > .space-rule');
        expect(rule).not.toBeNull();
        expect(rule?.textContent).toBe('');
        // What jsdom lays out for it, the spec does (`spaceRule`): the stylesheet is what a browser goes by.
        const drawnAs = declares(['.space-rule'], ['::before']);
        expect(drawnAs).toMatch(/position:\s*absolute/);
        expect(drawnAs).toMatch(/top:\s*0/);
        expect(drawnAs).toMatch(/left:\s*0/);
        expect(drawnAs).toMatch(/visibility:\s*hidden/);
        expect(drawnAs).toMatch(/pointer-events:\s*none/);
        expect(drawnAs).toMatch(/white-space:\s*pre\s*(;|$)/m);
        expect(declares(['.space-rule', '::before'])).toMatch(/content:\s*["'] ["']/);
        // Its type size is the table's, in the one declaration that sets both.
        expect(declares(['.impulse-grid-table', '.space-rule'])).toMatch(/font-size:\s*14px/);
      });
    });
  });
});

// The pager under the list: the rows the page spans and the buttons that turn it. On one
// line while they fit; in a frame too narrow for both, the buttons go under the words, at
// the far end, and wrap among themselves, so nothing of the pager is cut off by the
// list's edge, which clips whatever leaves it.
describe("the list's pager", () => {
  let element: HTMLElement;

  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [AppGridComponent],
      providers: [provideResourceTesting()],
    }).compileComponents();
    const fixture = TestBed.createComponent(AppGridComponent);
    fixture.componentRef.setInput('rowData', [{ name: 'Commendations' }]);
    fixture.componentRef.setInput('columnDefs', [{ id: 'name' }]);
    fixture.componentRef.setInput('page', { offset: 0, total: 34, hasPrev: false, hasNext: true });
    fixture.detectChanges();
    element = fixture.nativeElement as HTMLElement;
  });

  /** What the list's stylesheet declares in the rules whose selector names `name`. */
  const declares = (name: string): string => {
    const sheet = Array.from(document.querySelectorAll('style'))
      .map((style) => style.textContent ?? '')
      .join('\n');
    return Array.from(sheet.matchAll(/([^{}]+)\{([^{}]*)\}/g))
      .filter(([, selector]) => selector.includes(name))
      .map(([, , declarations]) => declarations)
      .join('\n');
  };

  it('says the rows and offers the three buttons, each with its icon and its words', () => {
    const pager = element.querySelector('.impulse-grid-pager') as HTMLElement;

    expect(pager.querySelector('.pager-rows')?.textContent).toBe('1–1 of 34');
    expect(
      Array.from(pager.querySelectorAll('.pager-buttons button')).map((b) =>
        b.textContent?.replace(/\s+/g, ' ').trim(),
      ),
    ).toEqual(['first_page First', 'chevron_left Previous', 'Next chevron_right']);
  });

  it('wraps in a frame too narrow for the words and the buttons on one line: the buttons go under the words, at the far end, and wrap among themselves', () => {
    const pager = element.querySelector('.impulse-grid-pager') as HTMLElement;
    const buttons = pager.querySelector('.pager-buttons') as HTMLElement;

    expect(getComputedStyle(pager).flexWrap).toBe('wrap');
    expect(getComputedStyle(buttons).flexWrap).toBe('wrap');
    expect(declares('.pager-buttons')).toContain('margin-left: auto');
    expect(declares('.pager-buttons')).toContain('justify-content: flex-end');
    // What is past the list's edge is not drawn, so the pager must not reach past it.
    expect(declares('.impulse-grid-host')).toContain('overflow: clip');
  });
});

// A list is never taller than the room its page hands it (the library's frame measures it),
// and one with more rows than fit scrolls inside its own frame. A list a person pages, sorts
// or filters is shown from its first row: its frame, scrolled down and sideways, goes back to
// the top and stays where it was sideways.
describe('a list and the room its page has', () => {
  let fixture: ComponentFixture<AppGridComponent>;
  let element: HTMLElement;

  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [AppGridComponent],
      providers: [provideResourceTesting()],
    }).compileComponents();
    fixture = TestBed.createComponent(AppGridComponent);
    fixture.componentRef.setInput('rowData', [{ name: 'Commendations' }, { name: 'Debriefs' }]);
    fixture.componentRef.setInput('columnDefs', [{ id: 'name' }]);
    fixture.componentRef.setInput('filterability', { name: 'always' });
    fixture.componentRef.setInput('page', { offset: 0, total: 34, hasPrev: false, hasNext: true });
    fixture.detectChanges();
    element = fixture.nativeElement as HTMLElement;
  });

  const frame = (): HTMLElement => {
    return element.querySelector('.impulse-grid-scroll') as HTMLElement;
  };
  /** The person has scrolled the frame down to a later row and sideways to a later column. */
  const scrollAway = (): void => {
    frame().scrollTop = 400;
    frame().scrollLeft = 120;
  };
  const settle = async (): Promise<void> => {
    fixture.detectChanges();
    await fixture.whenStable();
    await new Promise((resolve) => setTimeout(resolve, 0));
    fixture.detectChanges();
  };
  /** Opens the name's filter menu by its header button and hands back the menu's panel in the overlay. */
  const openMenu = async (): Promise<HTMLElement> => {
    element.querySelector<HTMLButtonElement>('button.filter-trigger')?.click();
    await settle();
    const menu = document.body.querySelector<HTMLElement>('.cdk-overlay-container .impulse-grid-filter-menu');
    if (!menu) {
      throw new Error('no menu open');
    }
    return menu;
  };
  /** Presses the menu's button that says `words`. */
  const press = async (menu: HTMLElement, words: string): Promise<void> => {
    const button = Array.from(menu.querySelectorAll('button')).find((b) => b.textContent?.trim() === words);
    if (!button) {
      throw new Error(`no ${words} button`);
    }
    button.click();
    await settle();
  };

  it('is never taller than the room its page hands it, its border included, and as tall as its rows where nothing is handed', () => {
    const sheet = Array.from(document.querySelectorAll('style'))
      .map((style) => style.textContent ?? '')
      .filter((text) => text.includes('.impulse-grid-host'))
      .join('\n')
      .replace(/@media print\s*\{((?:[^{}]*\{[^{}]*\})*)\s*\}/g, '');
    const host = Array.from(sheet.matchAll(/([^{}]+)\{([^{}]*)\}/g))
      .filter(([, named]) => named.replace(/\[_ngcontent[^\]]*\]/g, '').trim() === '.impulse-grid-host')
      .map(([, , declarations]) => declarations)
      .join('\n');

    expect(host).toMatch(/max-height:\s*var\(--impulse-list-max-height,\s*none\)/);
    // The room is the list's whole box: its border is inside it, as the frame counts it.
    expect(host).toMatch(/box-sizing:\s*border-box/);
  });

  it('is shown from its first row after Next, where it stays scrolled sideways', () => {
    const next = Array.from(element.querySelectorAll<HTMLButtonElement>('.pager-buttons button')).find((b) =>
      b.textContent?.includes('Next'),
    );
    scrollAway();

    next?.click();

    expect(frame().scrollTop).toBe(0);
    expect(frame().scrollLeft).toBe(120);
  });

  it('is shown from its first row after a heading is pressed to sort it', () => {
    scrollAway();

    element.querySelector<HTMLButtonElement>('th button.header-label')?.click();

    expect(frame().scrollTop).toBe(0);
    expect(frame().scrollLeft).toBe(120);
  });

  it('is shown from its first row after a filter is applied', async () => {
    const menu = await openMenu();
    const input = menu.querySelector('input') as HTMLInputElement;
    input.value = 'Comm';
    input.dispatchEvent(new Event('input'));
    fixture.detectChanges();
    scrollAway();

    await press(menu, 'Apply');

    expect(frame().scrollTop).toBe(0);
    expect(frame().scrollLeft).toBe(120);
  });

  it('is shown from its first row after a filter is cleared', async () => {
    fixture.componentRef.setInput('filters', [{ field: 'name', operator: 'contains', value: 'Comm' }]);
    const menu = await openMenu();
    scrollAway();

    await press(menu, 'Clear');

    expect(frame().scrollTop).toBe(0);
    expect(frame().scrollLeft).toBe(120);
  });

  for (const words of ['Apply', 'Clear']) {
    it(`stays where it was scrolled when a filter menu's ${words} has nothing to change`, async () => {
      const asked: unknown[] = [];
      fixture.componentInstance.filterChange.subscribe((filters) => asked.push(filters));
      const menu = await openMenu();
      scrollAway();

      await press(menu, words);

      expect(asked).toEqual([]);
      expect(frame().scrollTop).toBe(400);
      expect(frame().scrollLeft).toBe(120);
    });
  }
});

describe('a list on paper', () => {
  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [AppGridComponent],
      providers: [provideResourceTesting()],
    }).compileComponents();
    const fixture = TestBed.createComponent(AppGridComponent);
    fixture.componentRef.setInput('rowData', [{ name: 'Commendations' }]);
    fixture.componentRef.setInput('columnDefs', [{ id: 'name' }]);
    fixture.componentRef.setInput('page', { offset: 0, total: 34, hasPrev: false, hasNext: true });
    fixture.detectChanges();
  });

  /**
   * What the list's stylesheet declares for print in the rules whose selector, with what
   * the framework adds to it taken away, is `selector`. jsdom draws no page for paper, so
   * the rules are read as the page is given them.
   */
  const onPaper = (selector: string): string => {
    const sheet = Array.from(document.querySelectorAll('style'))
      .map((style) => style.textContent ?? '')
      .filter((text) => text.includes('.impulse-grid-host'))
      .join('\n');
    return Array.from(sheet.matchAll(/@media print\s*\{((?:[^{}]*\{[^{}]*\})*)\s*\}/g))
      .flatMap(([, held]) => Array.from(held.matchAll(/([^{}]+)\{([^{}]*)\}/g)))
      .filter(([, named]) => {
        const plain = named
          .replace(/\[_nghost[^\]]*\]/g, ':host')
          .replace(/\[_ngcontent[^\]]*\]/g, '')
          .replace(/\s+/g, ' ')
          .trim();
        return plain === selector;
      })
      .map(([, , declarations]) => declarations)
      .join('\n');
  };

  it('is as long as its rows, laid out as blocks one under the other: the pager comes after the last row of the last page', () => {
    expect(onPaper(':host')).toMatch(/(^|[;\s])height:\s*auto/);
    expect(onPaper('.impulse-grid-host')).toMatch(/(^|[;\s])display:\s*block/);
    expect(onPaper('.impulse-grid-host')).toMatch(/(^|[;\s])height:\s*auto/);
    expect(onPaper('.impulse-grid-view')).toMatch(/(^|[;\s])display:\s*block/);
  });

  it('is as long as its rows whatever the room its page has on the screen', () => {
    expect(onPaper('.impulse-grid-host')).toMatch(/(^|[;\s])max-height:\s*none/);
  });

  it('scrolls nothing and cuts nothing off', () => {
    expect(onPaper('.impulse-grid-host')).toMatch(/(^|[;\s])overflow:\s*visible/);
    expect(onPaper('.impulse-grid-scroll')).toMatch(/(^|[;\s])overflow:\s*visible/);
  });

  it("draws a heading's button as its words alone, which a browser repeats whole on every page", () => {
    expect(onPaper('.header-cell .header-label')).toMatch(/(^|[;\s])display:\s*contents/);
  });
});
