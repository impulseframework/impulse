import { ApplicationRef } from '@angular/core';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ActivatedRoute, Router, convertToParamMap } from '@angular/router';
import { createApi } from '@app/service/zz_gen_api';
import { provideResourceTesting } from '@impulseframework/resource-angular/testing';
import { LoginMethods, TransportRequest } from '@impulseframework/resource';
import { ScriptedTransport, scriptedTransport } from '@impulseframework/resource/testing';
import { environment } from '@env';
import { of } from 'rxjs';
import { LoginComponent } from './login.component';

/** What the portal outlet's methods route answers: the company directory alone. */
const PORTAL_METHODS: LoginMethods = {
  methods: [
    {
      name: 'directory',
      method: 'google',
      kind: 'redirect',
      label: 'Company directory',
      path: '/portal/api/user/directory/login',
    },
  ],
  pending: {
    status: '/portal/api/user/pending',
    confirm: '/portal/api/user/pending/confirm',
    cancel: '/portal/api/user/pending/cancel',
  },
};

// Demonstrates: client.login-component.
//
// The page composes the library's login component under the portal's heading: the component
// reads the methods route through the application's client and renders the directory button
// from it, in the page's own words for the directory; the page ends no session, names
// nobody, and on the component's signedIn navigates.

describe('LoginComponent', () => {
  let fixture: ComponentFixture<LoginComponent>;
  let transport: ScriptedTransport;

  beforeEach(async () => {
    transport = scriptedTransport((request: TransportRequest) =>
      request.url.endsWith('/user/methods')
        ? { status: 200, body: PORTAL_METHODS, headers: { 'x-api-version': 'v0.3.1' } }
        : { status: 200, body: undefined },
    );
    await TestBed.configureTestingModule({
      imports: [LoginComponent],
      // Every request goes through the resource client on the scripted transport, which answers
      // the methods route with the portal's list and everything else with an empty 200, and keeps
      // the log. provideResourceTesting also provides the empty router the component reads its
      // refusal code from.
      providers: [
        provideResourceTesting({ transport, client: (t) => createApi({ baseUrl: environment.apiUrl, transport: t }) }),
      ],
    }).compileComponents();

    fixture = TestBed.createComponent(LoginComponent);
    fixture.detectChanges();
    await TestBed.inject(ApplicationRef).whenStable();
    fixture.detectChanges();
  });

  it("shows the release the server named on the methods answer, in the card's footer", () => {
    const release: HTMLElement | null = fixture.nativeElement.querySelector('mat-card-footer.release impulse-release');
    expect(release?.textContent?.trim()).toBe('v0.3.1');
  });

  it('creates, ending no session, and the component asks the server what the outlet offers and whether a session stands', () => {
    expect(fixture.componentInstance).toBeTruthy();
    expect(transport.requests.map((request) => `${request.method} ${request.url}`)).toEqual([
      `GET ${environment.apiUrl}/user/methods`,
      `GET ${environment.apiUrl}/user/session`,
    ]);
  });

  it("offers the directory sign-in the server listed, in the page's words, and no password form", () => {
    const element: HTMLElement = fixture.nativeElement;
    const buttons = Array.from(element.querySelectorAll('button.impulse-login-redirect')).map((button) =>
      button.textContent?.trim(),
    );
    expect(buttons).toEqual(['Sign in with your company directory']);
    expect(element.querySelector('input[name="username"]')).toBeNull();
    expect(element.querySelector('.impulse-login-message')).toBeNull();
  });

  // The page names nobody: who signs in through the company directory is the README's. No
  // card lists a client beside the button.
  it("names nobody: the card holds the page's words and the login component", () => {
    const content = fixture.nativeElement.querySelector('mat-card-content') as HTMLElement;
    expect(Array.from(content.children).map((child) => child.tagName.toLowerCase())).toEqual([
      'p',
      'impulse-login-methods',
    ]);
  });

  it("on the component's signedIn moves to the page it is handed", () => {
    const navigated = vi.spyOn(TestBed.inject(Router), 'navigateByUrl').mockResolvedValue(true);
    fixture.componentInstance.go('/tracker');
    expect(navigated).toHaveBeenCalledWith('/tracker');
  });
});

describe('LoginComponent, arriving with a mailed link', () => {
  // The page ends no session on arrival, so a mailed link followed signed in keeps the session:
  // an invitation is accepted by the person signed in, an address confirmation is posted for
  // the session the page finds, and a sign-up creates an account of its own. Signing out is
  // the sign-out route's.
  async function arriveWith(query: Record<string, string>): Promise<ScriptedTransport> {
    const params = convertToParamMap(query);
    const transport = scriptedTransport((request: TransportRequest) =>
      request.url.endsWith('/user/methods') ? { status: 200, body: PORTAL_METHODS } : { status: 200, body: undefined },
    );
    TestBed.resetTestingModule();
    await TestBed.configureTestingModule({
      imports: [LoginComponent],
      providers: [
        provideResourceTesting({ transport, client: (t) => createApi({ baseUrl: environment.apiUrl, transport: t }) }),
        { provide: ActivatedRoute, useValue: { queryParamMap: of(params), snapshot: { queryParamMap: params } } },
      ],
    }).compileComponents();
    const fixture = TestBed.createComponent(LoginComponent);
    fixture.detectChanges();
    await TestBed.inject(ApplicationRef).whenStable();
    fixture.detectChanges();

    return transport;
  }

  it('keeps the session for every link: an invitation, an address confirmation, a sign-up', async () => {
    const links: Record<string, string>[] = [{ invitation: 'token' }, { verify: 'token' }, { signUp: 'token' }];
    for (const query of links) {
      const transport = await arriveWith(query);
      expect(transport.requests.filter((request) => request.method === 'DELETE')).toEqual([]);
    }
  });
});
