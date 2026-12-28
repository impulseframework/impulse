import { FilterEligibility, SearchMatch } from '@impulseframework/resource';
import { RecordData } from '@impulseframework/resource-angular/types';

export type { FilterEligibility, FilterOperator, SearchMatch } from '@impulseframework/resource';
// A column filter and the operators it names are what a link to a filtered list needs too,
// so they live in the types entry point, which draws nothing; the grid exports them again.
export { FILTER_OPERATORS, MATCH_OPERATORS } from '@impulseframework/resource-angular/types';
export type { ColumnFilter, FilterOperatorOption, MatchOperatorOption } from '@impulseframework/resource-angular/types';

/**
 * A row's identity in the grid: what the row track expression, the selection, and the
 * expansion are keyed by. The grid asks it for every row of the page with the row's
 * position in the page; a list page hands it the row's key fields joined into one value,
 * and a grid given none identifies each row by its position.
 */
export type RowKey = (row: RecordData, index: number) => unknown;

/** One sort the rows were requested in. */
export interface SortRule {
  field: string;
  direction: 'asc' | 'desc';
}

/**
 * Which columns the server filters, by column id: the generated field metadata's
 * `filterable` for the field the column shows. A column absent here draws no filter
 * control. It also answers for each field the page's own filter names
 * (`externalFilterFields`), which may be no column: the grid asks it whether an indexed
 * filter is already in the request.
 */
export type ColumnFilterability = Readonly<Record<string, FilterEligibility | undefined>>;

/**
 * Which text matches each column's field answers, by column id: the generated field
 * metadata's `search` for the field the column shows. A column absent here offers none.
 */
export type ColumnSearches = Readonly<Record<string, readonly SearchMatch[] | undefined>>;

/**
 * The control a column header draws: none where the server would refuse a filter,
 * enabled where it answers one, or waiting for an indexed filter to join first — a
 * `withIndexed` column is accepted only beside one.
 */
export type FilterControl = 'none' | 'enabled' | 'needsIndexed';

/**
 * How a column's filter menu takes a value: typed text; a day, from a date control, on a
 * `civildate` column; or a day with an optional time of day, from a date and a time
 * control, on a `date` column (a timestamp). The value travels as the server reads it,
 * `2026-12-15` or `2026-12-15T09:30`, the whole of that day or minute in the person's
 * zone, which the resource client sends with every request.
 */
export type FilterInput = 'text' | 'date' | 'datetime';

/**
 * Which control each column's menu takes a value from, by column id, from the generated
 * field metadata's display type. A column absent here takes typed text.
 */
export type ColumnFilterInputs = Readonly<Record<string, FilterInput | undefined>>;

/** One value a column's field takes, as its filter menu offers it: the name a person reads in the column, and the value the server filters by. */
export interface FilterChoice {
  value: string;
  label: string;
}

/**
 * The values each column's field takes, by column id, where they are known: a fixed set
 * the generated field metadata lists (`enumeration`), or the roles of a field that holds a
 * role's name, those the metadata lists (`roles`) and those the list was found to hold
 * beyond them. The column's menu offers the names, as the column's cells write them, and
 * the filter carries the values. A column absent here takes its value from its control
 * (`ColumnFilterInputs`).
 */
export type ColumnFilterChoices = Readonly<Record<string, readonly FilterChoice[] | undefined>>;

/**
 * What a column's menu draws for a value under an operator: one of the column's controls
 * (`FilterInput`), or, on a column whose field takes fixed values, one name to pick
 * (`choice`) or, under a list operator, each name to tick (`choices`).
 */
export type FilterValueInput = FilterInput | 'choice' | 'choices';

/** Where the rows sit in the server's list: the rows before this page, whether neighbors exist, and the total when the first page asked for it. */
export interface GridPageState {
  offset: number;
  hasPrev: boolean;
  hasNext: boolean;
  total?: number;
}

/** A page turn the grid asks for; the data source performs it. */
export type PageTurn = 'first' | 'prev' | 'next';

export interface VirtualScrollConfig {
  /**
   * The height the grid takes a row at before it has drawn it, in pixels. A row that has
   * been drawn counts at the height it was drawn at, whatever this says. When omitted, the
   * grid takes a row it has not drawn yet at the average height of the rows it has drawn.
   */
  rowHeight?: number;
  /**
   * Number of extra rows rendered above and below the visible viewport, as a
   * buffer against blank flashes while scrolling. For example, if 10 rows are
   * visible and virtualizedPadding is 5, 20 rows are rendered in total (5
   * above, 10 visible, 5 below). Defaults to 5.
   */
  virtualizedPadding?: number;
}
