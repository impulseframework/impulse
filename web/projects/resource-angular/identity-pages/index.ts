export * from './identity-pages';
export { sharingConfig } from './sharing';
export * from './tenant-sign-in';
export * from './tenant-pages';
export * from './create-tenant';
// The dialog's code is loaded when it is first opened (openCreateTenantDialog), so the
// entry point names its class as a type alone.
export type { CreateTenantDialogComponent } from './create-tenant-dialog.component';
export * from './create-tenant-offer.component';
