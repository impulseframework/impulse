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

/** What the console outlet's methods route answers: the password and the fleet's directory, in the generator program's order. */
const CONSOLE_METHODS: LoginMethods = {
  methods: [
    {
      name: 'password',
      method: 'password',
      kind: 'password',
      label: 'Password',
      path: '/console/api/user/password/login',
    },
    { name: 'google', method: 'google', kind: 'redirect', label: 'Google', path: '/console/api/user/google/login' },
  ],
  pending: {
    status: '/console/api/user/pending',
    confirm: '/console/api/user/pending/confirm',
    cancel: '/console/api/user/pending/cancel',
  },
};

// Demonstrates: client.login-component.
//
// The page is the library's login component under the console's heading: the component
// reads the methods route through the application's client and renders the form and the
// Google button from it; the page ends no session, names nobody and fills in nothing, and
// on the component's signedIn navigates. The sign-in itself (the XSRF re-read, the post,
// the pending step) is the library's and is specified there.

describe('LoginComponent', () => {
  let fixture: ComponentFixture<LoginComponent>;
  let transport: ScriptedTransport;

  beforeEach(async () => {
    transport = scriptedTransport((request: TransportRequest) =>
      request.url.endsWith('/user/methods')
        ? { status: 200, body: CONSOLE_METHODS, headers: { 'x-api-version': 'v0.3.1' } }
        : { status: 200, body: undefined },
    );
    await TestBed.configureTestingModule({
      imports: [LoginComponent],
      // Every request goes through the resource client on the scripted transport, which answers
      // the methods route with the console's list and everything else with an empty 200, and
      // keeps the log. provideResourceTesting also provides the empty router the component
      // reads its refusal code from.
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

  it('renders the password form and the Google button from the list', () => {
    const element: HTMLElement = fixture.nativeElement;
    expect(element.querySelector('impulse-login-methods input[name="username"]')).not.toBeNull();
    expect(element.querySelector('impulse-login-methods input[name="password"]')).not.toBeNull();
    const redirects = Array.from(element.querySelectorAll('button.impulse-login-redirect')).map((button) =>
      button.textContent?.trim(),
    );
    expect(redirects).toEqual(['Sign in with Google']);
    expect(element.querySelector('.impulse-login-message')).toBeNull();
  });

  // The page names nobody: who signs in, and how, is the README's, and a person with no
  // password signs in through the Persona button's page. No card lists a person, no note
  // tells how one signs in, and the form holds nothing the page put there.
  it('names nobody and fills in nothing: the login component under the heading is the whole page', () => {
    const element: HTMLElement = fixture.nativeElement;
    expect(element.querySelector('.login-page')?.children).toHaveLength(1);
    expect(element.querySelector('.login-page > mat-card.login-card')).not.toBeNull();
    const box = (name: string): string => element.querySelector<HTMLInputElement>(`input[name="${name}"]`)?.value ?? '';
    expect([box('username'), box('password')]).toEqual(['', '']);
    expect(element.textContent).not.toContain('follow-the-lodestar-home');
  });

  it("on the component's signedIn moves to the page it is handed", () => {
    const navigated = vi.spyOn(TestBed.inject(Router), 'navigateByUrl').mockResolvedValue(true);
    fixture.componentInstance.go('/dashboard');
    expect(navigated).toHaveBeenCalledWith('/dashboard');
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
      request.url.endsWith('/user/methods') ? { status: 200, body: CONSOLE_METHODS } : { status: 200, body: undefined },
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
