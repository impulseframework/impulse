import { HttpClient } from '@angular/common/http';
import { Component, computed, effect, inject, input, signal } from '@angular/core';
import { MatButtonModule } from '@angular/material/button';
import { MatCardModule } from '@angular/material/card';
import { MatDialog } from '@angular/material/dialog';
import { ApiDescriptor } from '@impulseframework/resource';
import { inSentence, TenantService } from '@impulseframework/resource-angular/auth-frame';
import { API_URL } from '@impulseframework/resource-angular/types';
import { openCreateTenantDialog } from './create-tenant';

/**
 * The offer of a tenant of one's own, for an application's first page: a session holding
 * no tenant is offered its own while the server would create it, and a person who signed
 * up creates one through the library's dialog (openCreateTenantDialog). The component asks
 * the server whether a tenant can be created now and shows the offer only where it says
 * yes, so while every sign-in method is invite only nobody is offered a dialog the server
 * would refuse. It draws nothing where the description carries no create-your-tenant route
 * (`tenantCreation`), and words the tenant as the description does, as the dialog does.
 */
@Component({
  selector: 'impulse-create-tenant-offer',
  imports: [MatButtonModule, MatCardModule],
  templateUrl: './create-tenant-offer.component.html',
  styleUrl: './create-tenant-offer.component.scss',
})
export class CreateTenantOfferComponent {
  private readonly tenants = inject(TenantService);
  private readonly http = inject(HttpClient);
  private readonly dialog = inject(MatDialog);
  private readonly apiUrl = inject(API_URL);

  /** The application's generated API description (`apiDescriptor`). */
  readonly api = input.required<ApiDescriptor>();

  /** What the application calls a tenant, inside a sentence. */
  readonly word = computed(() => inSentence(this.api().domainRoute?.word?.one ?? 'tenant'));

  /**
   * Whether the server would let the person create a tenant of their own now. The server
   * says so where it creates one (GET on the description's create-your-tenant route): yes
   * for a person who holds no tenant while an administrator has a sign-in method open to
   * sign-up, by the facts the creation itself refuses on. It is false until the server
   * answers and where it does not answer, so the card never shows on a guess.
   */
  readonly offered = signal(false);

  /**
   * True while the dialog is on its way: its code is loaded when it is first opened, and
   * the button is held until it is open, so a second click opens no second dialog. It is
   * held as Material's `disabledInteractive` holds a button, reading as disabled without
   * the `disabled` attribute: Chrome (seen in 158) takes keyboard focus off a focused
   * button that is given that attribute, and the dialog, which gives focus back to what
   * held it when it opened, would then leave a person who dismisses it at the top of the
   * page.
   */
  readonly opening = signal(false);

  constructor() {
    // A session that holds a tenant is never asked for: the server would say no. The
    // question is asked again when what the session holds changes.
    effect((onCleanup) => {
      this.offered.set(false);
      const route = this.api().tenantCreation?.route;
      if (!route || this.tenants.tenants().length > 0) {
        return;
      }
      const asked = this.http.get<{ offered: boolean }>(`${this.apiUrl}/${route}`).subscribe({
        next: (answer) => this.offered.set(answer.offered),
        error: () => this.offered.set(false),
      });
      onCleanup(() => asked.unsubscribe());
    });
  }

  /**
   * Opens the library's dialog a person creates their own tenant through: they name it and
   * become its administrator, and the dialog opens the new tenant. The button is held
   * until the dialog is open: a click on the held button, which still takes clicks, does
   * nothing.
   */
  async create(): Promise<void> {
    if (this.opening()) {
      return;
    }
    this.opening.set(true);
    try {
      await openCreateTenantDialog(this.dialog, this.api());
    } finally {
      this.opening.set(false);
    }
  }
}
