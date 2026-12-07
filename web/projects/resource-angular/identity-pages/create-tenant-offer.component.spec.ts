import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { signal } from '@angular/core';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import { MatDialog, MatDialogRef } from '@angular/material/dialog';
import { ApiDescriptor, Resource } from '@impulseframework/resource';
import { TenantService } from '@impulseframework/resource-angular/auth-frame';
import { API_URL } from '@impulseframework/resource-angular/types';
import { describe, expect, it, vi } from 'vitest';
import { CreateTenantDialogComponent } from './create-tenant-dialog.component';
import { CreateTenantOfferComponent } from './create-tenant-offer.component';

// The offer of a tenant of one's own on an application's first page: it asks the server
// whether a tenant can be created now, for a session that holds none, and shows the card
// with the button that opens the library's dialog only where the server says yes.

/** The description of an application whose people create their own tenant, by the word given. */
const descriptorOf = (word: { one: string; many: string } = { one: 'Tenant', many: 'Tenants' }): ApiDescriptor => ({
  permissionDigestRoute: 'permission-digest',
  userDomainsRoute: 'user-domains',
  features: { route: 'features' },
  resources: {},
  methods: {},
  domainRoute: { segment: 'tenants', param: 'tenantID', word },
  tenantCreation: { route: 'create-tenant', resource: 'Tenants' as Resource, key: 'id', fields: [] },
});

/** Where the component asks whether the person may create a tenant of their own now. */
const offerUrl = '/console/api/create-tenant';

interface Placed {
  fixture: ComponentFixture<CreateTenantOfferComponent>;
  http: HttpTestingController;
  element: HTMLElement;
}

/** The component over a session holding the tenants given, placed with the description. */
async function place(held: string[], api: ApiDescriptor = descriptorOf()): Promise<Placed> {
  await TestBed.configureTestingModule({
    imports: [CreateTenantOfferComponent],
    providers: [
      provideHttpClient(),
      provideHttpClientTesting(),
      { provide: API_URL, useValue: '/console/api' },
      { provide: TenantService, useValue: { tenants: signal<readonly string[]>(held) } },
    ],
  }).compileComponents();
  const fixture = TestBed.createComponent(CreateTenantOfferComponent);
  fixture.componentRef.setInput('api', api);
  fixture.detectChanges();
  return { fixture, http: TestBed.inject(HttpTestingController), element: fixture.nativeElement as HTMLElement };
}

describe('CreateTenantOfferComponent', () => {
  it('offers a tenant of their own once the server says one can be created, and the button opens the dialog', async () => {
    const api = descriptorOf();
    const { fixture, http, element } = await place([], api);
    // The dialog itself is the dialog's spec's; here only that the card opens it.
    const opened = vi.spyOn(TestBed.inject(MatDialog), 'open').mockReturnValue({} as MatDialogRef<unknown>);
    // Nothing is offered on a guess: the card waits for the server's answer.
    expect(element.querySelector('.impulse-create-tenant-offer-card')).toBeNull();
    const asked = http.expectOne(offerUrl);
    expect(asked.request.method).toBe('GET');
    asked.flush({ offered: true });
    fixture.detectChanges();

    expect(element.querySelector('mat-card-title')?.textContent).toBe('You hold no tenant yet');
    expect(element.querySelector('mat-card-subtitle')?.textContent).toBe(
      'Create yours and you become its administrator.',
    );
    const offer = element.querySelector<HTMLButtonElement>('.impulse-create-tenant-offer-card button');
    expect(offer?.textContent).toContain('Create your tenant');
    offer?.click();
    expect(opened).toHaveBeenCalledWith(
      CreateTenantDialogComponent,
      expect.objectContaining({ width: '480px', data: api }),
    );
    http.verify();
  });

  it('offers no tenant of their own while the server would refuse to create one', async () => {
    // Every sign-in method is invite only: the server says no tenant can be created now.
    const { fixture, http, element } = await place([]);
    http.expectOne(offerUrl).flush({ offered: false });
    fixture.detectChanges();
    expect(element.querySelector('.impulse-create-tenant-offer-card')).toBeNull();
    http.verify();
  });

  it('offers no tenant of their own where the server does not answer', async () => {
    const { fixture, http, element } = await place([]);
    http.expectOne(offerUrl).flush({ message: 'unavailable' }, { status: 503, statusText: 'Service Unavailable' });
    fixture.detectChanges();
    expect(element.querySelector('.impulse-create-tenant-offer-card')).toBeNull();
    http.verify();
  });

  it('offers no tenant of their own to a session holding a tenant, and does not ask the server', async () => {
    const { http, element } = await place(['11111111-1111-4111-8111-111111111111']);
    http.expectNone(offerUrl);
    expect(element.querySelector('.impulse-create-tenant-offer-card')).toBeNull();
    http.verify();
  });

  it("says the description's word for a tenant", async () => {
    const { fixture, http, element } = await place([], descriptorOf({ one: 'Sector', many: 'Sectors' }));
    http.expectOne(offerUrl).flush({ offered: true });
    fixture.detectChanges();
    expect(element.querySelector('mat-card-title')?.textContent).toBe('You hold no sector yet');
    expect(element.querySelector('mat-card-subtitle')?.textContent).toBe(
      'Create yours and you become its administrator.',
    );
    expect(element.querySelector('.impulse-create-tenant-offer-card button')?.textContent?.trim()).toBe(
      'Create your sector',
    );
    http.verify();
  });
});
