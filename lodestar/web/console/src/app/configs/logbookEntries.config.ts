import { Injector } from '@angular/core';
import { MatDialog } from '@angular/material/dialog';
import { Api } from '@app/service/zz_gen_api';
import { LogbookEntries, Resources } from '@app/service/zz_gen_constants';
import { RESOURCE_CLIENT } from '@impulseframework/resource-angular/resource-client';
import {
  ColumnConfig,
  enumeratedConfig,
  field,
  listViewConfig,
  RecordData,
  rootConfig,
  section,
} from '@impulseframework/resource-angular/types';

/** The list's columns: when each entry was written, its title, and the entry it continues, by that entry's title. */
const entryColumns: ColumnConfig[] = [
  { id: LogbookEntries.fieldName.writtenOn, header: 'Written on' },
  { id: LogbookEntries.fieldName.title, header: 'Title' },
  { id: LogbookEntries.fieldName.continuesId, header: 'Continues' },
];

/**
 * Opens a logbook entry's history over the page, from its row on the list and from its own
 * page alike: the library's pop-up (`@impulseframework/resource-angular/change-history`),
 * loaded when a person first asks for one, titled with the entry's title. The logbook is
 * outside every sector, so the entry's change records are read on the generated client's
 * root, and the pop-up is handed the LogbookEntries resource and the list's columns
 * (`entryColumns`), so each field reads under the list's heading and Continues by the
 * title of the entry it pointed at, as the change record kept it.
 */
export function openLogbookEntryHistory(row: RecordData, injector: Injector): void {
  const dialog = injector.get(MatDialog);
  const logbookEntries = (injector.get(RESOURCE_CLIENT) as Api).logbookEntries;
  const id = String(row['id'] ?? '');
  void import('@impulseframework/resource-angular/change-history').then((history) =>
    history.openChangeHistory(dialog, {
      title: `History of ${String(row['title'] ?? '')}`,
      read: (query) => logbookEntries.changes([id], query),
      resource: Resources.LogbookEntries,
      columns: entryColumns,
    }),
  );
}

// LogbookEntries is each crew member's logbook: a table whose rows each belong to the crew
// account that wrote them (@belongsToAccount). Its page is one every place has, so the
// routes mount it in Headquarters and in every sector, and the menu file places it in the
// person's own menu after Your API keys: a crew member opens Your logbook wherever they
// are and finds the same entries. The person's own entries are all a list shows them, and
// an entry they write is theirs, whatever the form sends.
//
// An entry may continue an earlier one: the picker lists the logbook, so it offers the
// person their own entries, and the list draws Continues by the continued entry's title.
// Each entry offers its History, where the person reads the titles of the entries it
// continued, as the change record kept them, still after an earlier entry is deleted.
//
// Demonstrates: @belongsToAccount, change-history.own-row-names.
export const logbookEntriesConfig = rootConfig({
  page: { label: 'Your logbook', icon: 'menu_book' },
  parentConfig: listViewConfig({
    title: 'Your logbook',
    createTitle: 'Logbook entry',
    primaryResource: Resources.LogbookEntries,
    listColumns: entryColumns,
    elements: [
      section({
        label: 'Logbook entry',
        children: [
          field({ name: LogbookEntries.fieldName.title, label: 'Title', cols: 6 }),
          field({ name: LogbookEntries.fieldName.writtenOn, label: 'Written on', cols: 3 }),
          field({
            name: LogbookEntries.fieldName.continuesId,
            label: 'Continues',
            cols: 3,
            enumeratedConfig: enumeratedConfig({
              listDisplay: [LogbookEntries.fieldName.title],
              viewDisplay: [LogbookEntries.fieldName.title],
            }),
          }),
          field({ name: LogbookEntries.fieldName.entry, label: 'Entry', cols: 12 }),
        ],
      }),
    ],
    rowButtons: [{ label: 'History', icon: 'history', run: openLogbookEntryHistory }],
  }),
});
