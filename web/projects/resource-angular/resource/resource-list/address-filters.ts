import {
  ColumnFilterability,
  ColumnFilterChoices,
  ColumnFilterInputs,
  ColumnSearches,
  filterInputFor,
  fitsInput,
  indexedFilterActive,
  listValues,
  operatorsFor,
  withoutOrphanedCompanions,
} from '@impulseframework/resource-angular/grid';
import {
  addressOperators,
  ColumnFilter,
  entryFiltersState,
  filterPart,
} from '@impulseframework/resource-angular/types';

// What a link to a filtered list needs (filterLink, and how a filter is written into an
// address) lives in the types entry point, which draws nothing, since an application's
// configuration writes such links and is loaded at start; the resource entry point exports
// each of them again.
export {
  entryFiltersState,
  filterLink,
  withFragmentFilters,
  writeAddressFilter,
} from '@impulseframework/resource-angular/types';
export type { FilterLink } from '@impulseframework/resource-angular/types';

// A list page's column filters in its address: the list a page is built on writes each
// filter the person commits into the address's fragment, one `filter=` part a filter, and
// reads them back when the page is opened, reloaded, or reached by Back, so a link can open
// a list filtered. A browser sends a fragment to no server, so the request for the page
// holds no filter. A filter on a field or a name field the metadata marks PII is never
// written into the address: the list keeps it in the page's history entry, as the
// navigation's state (entryFiltersState), which a reload, Back and Forward bring back and
// a copied link, a bookmark and a link opened in a new tab do not carry. Each filter is one
// condition of the server's grammar, `field:operator` or `field:operator:value`, with the
// value as the grid holds it.

/**
 * The key of the navigation state a list sets on its own write of the page's address, so
 * the end of that navigation is told from one a person made (a link, the page's own menu
 * entry): an address with no filter that the list wrote says the person cleared every
 * filter, and does not open the list on the page's own filters again.
 */
export const addressWrittenState = 'impulseListWroteAddress';

/** A field as the server's grammar names one: a letter or an underscore, then letters, digits and underscores. */
const fieldName = /^[A-Za-z_][A-Za-z0-9_]*$/;

/**
 * One column filter read from an address's `filter` value, or undefined where the text is
 * no filter the grid holds. The field is the text before the first colon, the operator the
 * text up to the second colon, and the value everything after it, colons and all. The text
 * is read only when the field is a field name, the operator is one the grid offers, an
 * operator that takes a value has one that is not blank, an operator that takes a list has
 * at least one value in it, and one that takes none has none.
 */
export function readAddressFilter(text: string): ColumnFilter | undefined {
  const first = text.indexOf(':');
  if (first === -1) {
    return undefined;
  }
  const field = text.slice(0, first);
  const rest = text.slice(first + 1);
  const second = rest.indexOf(':');
  const operator = second === -1 ? rest : rest.slice(0, second);
  const value = second === -1 ? '' : rest.slice(second + 1);
  if (!fieldName.test(field)) {
    return undefined;
  }
  const option = addressOperators.find((candidate) => candidate.value === operator);
  if (option === undefined) {
    return undefined;
  }
  if (option.takesValue ? value.trim() === '' : value !== '') {
    return undefined;
  }
  if (option.takesList && listValues(value).length === 0) {
    return undefined;
  }
  return { field, operator: option.value, value };
}

/**
 * The filters a fragment carries, in order, as writeAddressFilter writes them: the text
 * after `filter=` of each part, the parts joined by `&`, with `%26` read as `&` and `%25`
 * as `%` (withFragmentFilters escapes the two, since the router writes a fragment with a
 * `&` in it as it is). A part that does not start with `filter=` is no filter.
 */
export function fragmentFilters(fragment: string | null | undefined): string[] {
  if (!fragment) {
    return [];
  }
  return fragment
    .split('&')
    .filter((part) => part.startsWith(filterPart))
    .map((part) => part.slice(filterPart.length).replace(/%2[56]/g, (escaped) => (escaped === '%26' ? '&' : '%')));
}

/**
 * The filters a navigation's state carries under entryFiltersState, in order: the texts
 * of the array it holds there, anything else in that array skipped; none where the state
 * holds no array there.
 */
export function entryFilters(state: unknown): string[] {
  if (typeof state !== 'object' || state === null) {
    return [];
  }
  const filters = (state as Record<string, unknown>)[entryFiltersState];
  return Array.isArray(filters) ? filters.filter((text): text is string => typeof text === 'string') : [];
}

/** Whether two lists of column filters are the same filters in the same order: field, operator and value, place by place. */
export function sameFilters(a: readonly ColumnFilter[], b: readonly ColumnFilter[]): boolean {
  return (
    a.length === b.length &&
    a.every(
      (filter, i) => filter.field === b[i].field && filter.operator === b[i].operator && filter.value === b[i].value,
    )
  );
}

/**
 * Of the filters an address asks for, those the list can show the person, in the order
 * asked: the grid draws a filter only where the server answers it for this person, and a
 * filter nobody could see or clear is not applied. A filter stands where its field is a
 * column the list draws with a filter control, no earlier filter names the same field, the
 * column's menu offers its operator, and the column's control can hold its value. The
 * companion-only filters then go where nothing indexed is left beside them, as they go
 * when the person clears the last indexed filter.
 */
export function standingFilters(
  asked: readonly ColumnFilter[],
  list: {
    columns: readonly { id: string; hidden?: boolean; filterable?: boolean }[];
    filterability: ColumnFilterability;
    externalFields: readonly string[];
    searches: ColumnSearches;
    inputs: ColumnFilterInputs;
    choices: ColumnFilterChoices;
    boxActive: boolean;
  },
): ColumnFilter[] {
  const drawn = new Set(
    list.columns.filter((column) => !column.hidden && column.filterable !== false).map((column) => column.id),
  );
  const named = new Set<string>();
  const onColumns: ColumnFilter[] = [];
  for (const filter of asked) {
    if (drawn.has(filter.field) && !named.has(filter.field)) {
      named.add(filter.field);
      onColumns.push(filter);
    }
  }
  const active = indexedFilterActive(onColumns, list.filterability, list.externalFields, list.searches, list.boxActive);
  const offered = onColumns.filter(
    (filter) =>
      operatorsFor(filter.field, list.filterability, active, list.searches).some(
        (option) => option.value === filter.operator,
      ) &&
      fitsInput(
        filter.value,
        filterInputFor(filter.field, list.inputs, filter.operator, list.choices),
        list.choices[filter.field] ?? [],
      ),
  );
  return withoutOrphanedCompanions(offered, list.filterability, list.externalFields, list.searches, list.boxActive);
}
