import { FilterOperator } from '@impulseframework/resource';
import { ResourceMeta, SearchMatch } from './resource-meta';

// What a link to a list page opened filtered needs, and nothing that draws: the server's
// filter operators as the grid offers them, a column filter as the grid holds it, the
// fields a filter may not carry in an address, and how a filter is written into a list's
// address. A list's configuration writes its links with filterLink, and an application
// loads its configuration files at start, so these live in the types entry point, which
// draws nothing: the grid and the resource entry points export each of them again.

/** One of the server's filter operators as the column filter menu offers it. */
export interface FilterOperatorOption {
  value: FilterOperator;
  label: string;
  /** Whether the operator compares against a value; the null tests take none. */
  takesValue: boolean;
  /** Whether the value is a comma-separated list. */
  takesList: boolean;
}

/**
 * The server's filter grammar, and nothing else: a filter the grid offers is one the
 * server answers. These are the ten comparisons every filterable column answers; the
 * text matches are MATCH_OPERATORS, offered where a column's field lists them.
 */
export const FILTER_OPERATORS: readonly FilterOperatorOption[] = [
  { value: 'eq', label: 'Equals', takesValue: true, takesList: false },
  { value: 'ne', label: 'Not equal to', takesValue: true, takesList: false },
  { value: 'gt', label: 'Greater than', takesValue: true, takesList: false },
  { value: 'gte', label: 'Greater than or equal to', takesValue: true, takesList: false },
  { value: 'lt', label: 'Less than', takesValue: true, takesList: false },
  { value: 'lte', label: 'Less than or equal to', takesValue: true, takesList: false },
  { value: 'in', label: 'One of', takesValue: true, takesList: true },
  { value: 'notin', label: 'None of', takesValue: true, takesList: true },
  { value: 'isnull', label: 'Is empty', takesValue: false, takesList: false },
  { value: 'isnotnull', label: 'Is not empty', takesValue: false, takesList: false },
];

/** A text match as the column filter menu offers it. */
export interface MatchOperatorOption extends FilterOperatorOption {
  value: SearchMatch;
}

/**
 * The three text matches, offered on a column whose field's `search` metadata lists
 * them: the server answers each from the schema's search fact, and a match stands alone
 * in a filter, so a companion-only column that lists one filters without an indexed
 * filter beside it. The value travels quoted where it needs to.
 */
export const MATCH_OPERATORS: readonly MatchOperatorOption[] = [
  { value: 'startswith', label: 'Starts with', takesValue: true, takesList: false },
  { value: 'endswith', label: 'Ends with', takesValue: true, takesList: false },
  { value: 'contains', label: 'Contains', takesValue: true, takesList: false },
];

/** One column's filter as the grid holds it: the field, the operator, and the typed value (a comma list for `in`/`notin`, empty for the null tests). */
export interface ColumnFilter {
  field: string;
  operator: FilterOperator;
  value: string;
}

/**
 * The fields and the name fields the metadata marks PII, by JSON name (the name beside an
 * id is PII where the pointed-to name is). A filter that names one travels in the body,
 * never in a URL, which the server refuses with a 400.
 */
export function piiFieldNames(meta: ResourceMeta | undefined): Set<string> {
  return new Set([
    ...(meta?.fields ?? []).filter((field) => field.pii).map((field) => field.fieldName),
    ...(meta?.nameFields ?? []).filter((name) => name.pii).map((name) => name.fieldName),
  ]);
}

// A list page's column filters in its address: the list a page is built on writes each
// filter the person commits into the address's fragment, one `filter=` part a filter, and
// reads them back when the page is opened, reloaded, or reached by Back, so a link can open
// a list filtered. A filter on a field or a name field the metadata marks PII is never
// written into the address: the list keeps it in the page's history entry, as the
// navigation's state (entryFiltersState). The rest of how a list reads and keeps them is
// the resource entry point's (resource-list/address-filters.ts).

/**
 * The key of the navigation state a list keeps its filters on fields the metadata marks
 * PII under, in the page's history entry and never in its address: the filters as
 * writeAddressFilter writes them, in order. The router hands an entry's state to the
 * navigation that brings the page back (a reload, Back, Forward), and a copied link, a
 * bookmark and a link opened in a new tab carry none.
 */
export const entryFiltersState = 'impulseListFilters';

/** The start of each part of a fragment that carries one filter. */
export const filterPart = 'filter=';

/** The operators a filter in an address may name: the comparisons and the text matches the grid offers. */
export const addressOperators: readonly FilterOperatorOption[] = [...FILTER_OPERATORS, ...MATCH_OPERATORS];

/**
 * One column filter as an address carries it: `field:operator` for an operator that takes
 * no value (the null tests), and `field:operator:value` for every other.
 */
export function writeAddressFilter(filter: ColumnFilter): string {
  const option = addressOperators.find((candidate) => candidate.value === filter.operator);
  if (option !== undefined && !option.takesValue) {
    return `${filter.field}:${filter.operator}`;
  }
  return `${filter.field}:${filter.operator}:${filter.value}`;
}

/**
 * The fragment with its filters replaced by these texts: its other parts first, in the
 * order they came, then one `filter=` part a text, with each `%` in it written `%25` and
 * each `&` written `%26`, all joined by `&`. Null where no part is left, so the address
 * has no fragment.
 */
export function withFragmentFilters(fragment: string | null | undefined, texts: readonly string[]): string | null {
  const others = (fragment ?? '').split('&').filter((part) => part !== '' && !part.startsWith(filterPart));
  const filters = texts.map(
    (text) => `${filterPart}${text.replace(/[%&]/g, (character) => (character === '%' ? '%25' : '%26'))}`,
  );
  const parts = [...others, ...filters];
  return parts.length === 0 ? null : parts.join('&');
}

/**
 * What a link hands the router to open a list page filtered (filterLink): the address's
 * fragment, and the navigation state, each absent where it says nothing.
 */
export interface FilterLink {
  fragment?: string;
  state?: Record<string, unknown>;
}

/**
 * What a link to a list page hands the router to open the list with these column filters,
 * told apart by the metadata of the resource the page lists: the fragment holds each
 * filter on a field the metadata does not mark PII, and the navigation state
 * (entryFiltersState) each on a field or a name field it marks, so that filter's value is
 * in no address. Each is left out where it holds no filter, so no filter gives nothing. A
 * page binds the two to the link's `fragment` and `state`.
 */
export function filterLink(filters: readonly ColumnFilter[], meta: ResourceMeta | undefined): FilterLink {
  const pii = piiFieldNames(meta);
  const link: FilterLink = {};
  const fragment = withFragmentFilters(
    null,
    filters.filter((filter) => !pii.has(filter.field)).map(writeAddressFilter),
  );
  if (fragment !== null) {
    link.fragment = fragment;
  }
  const kept = filters.filter((filter) => pii.has(filter.field)).map(writeAddressFilter);
  if (kept.length > 0) {
    link.state = { [entryFiltersState]: kept };
  }
  return link;
}
