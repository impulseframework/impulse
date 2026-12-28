import { MatDialog, MatDialogRef } from '@angular/material/dialog';
import { ApiDescriptor } from '@impulseframework/resource';
import type { CreateTenantDialogComponent } from './create-tenant-dialog.component';

/**
 * Opens the dialog a signed-in person who holds no tenant creates their own through, and
 * answers a promise of its reference: it closes with the new tenant's id, or with nothing
 * when dismissed. The dialog draws its fields with the resource pages' form, so its code
 * is loaded when it is first opened, and an application's first download holds none of
 * it: the promise settles once the code is there and the dialog is open. Refused at once,
 * before anything is loaded, where the description carries no create-your-tenant route
 * (`tenantCreation`).
 */
export function openCreateTenantDialog(
  dialog: MatDialog,
  descriptor: ApiDescriptor,
): Promise<MatDialogRef<CreateTenantDialogComponent, string | undefined>> {
  if (!descriptor.tenantCreation) {
    throw new Error(
      "openCreateTenantDialog: the API description carries no create-your-tenant route (tenantCreation): this outlet does not serve it, or the application's tenants are not made by the people who sign up",
    );
  }
  return import('./create-tenant-dialog.component').then(({ CreateTenantDialogComponent }) =>
    dialog.open<CreateTenantDialogComponent, ApiDescriptor, string | undefined>(CreateTenantDialogComponent, {
      width: '480px',
      maxWidth: 'calc(100vw - 32px)',
      data: descriptor,
    }),
  );
}
