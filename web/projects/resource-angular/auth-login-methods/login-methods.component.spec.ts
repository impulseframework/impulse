import { ApplicationRef, inject, provideEnvironmentInitializer } from '@angular/core';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ActivatedRoute, convertToParamMap, provideRouter, Router } from '@angular/router';
import { RouterTestingHarness } from '@angular/router/testing';
import {
  ApiDescriptor,
  createClient,
  LoginMethod,
  LoginMethods,
  MAILED_LINK_KINDS,
  TransportRequest,
  TransportResponse,
} from '@impulseframework/resource';
import { scriptedTransport, ScriptedTransport } from '@impulseframework/resource/testing';
import { IdleService } from '@impulseframework/resource-angular/auth-idle-service';
import { AuthService } from '@impulseframework/resource-angular/auth-service';
import { provideResourceTesting } from '@impulseframework/resource-angular/testing';
import { DEFAULT_LOGIN_MESSAGES, FRONTEND_LOGIN_PATH, IDLE_WATCH } from '@impulseframework/resource-angular/types';
import { NotificationService } from '@impulseframework/resource-angular/ui-notification-service';
import { of } from 'rxjs';

import packageJson from '../package.json';
import {
  LoginMethodsComponent,
  NO_PASSWORD_CONFIRMATION,
  PAGE_OLDER_THAN_SERVER,
  SIGN_IN_STEPS,
} from './login-methods.component';

// The component renders the login page's methods from the server's list, in every shape
// the list takes, drives the password form and the redirect buttons from it, renders a
// refusal from the URL's code or a step's answer, and renders the pending step entered with
// ?pending= or answered to a password sign-in: the confirmation form posting to the route
// the list names, with a cancel back to the list. A session that must change its password
// gets the change form in the list's place, posting to the change path the list names, and
// the page recorded at the sign-in is emitted once the change is accepted. The mailed links
// arrive here with their token in the address's fragment, which the component takes out of
// the address before its first request and posts in a request's body; a parameter of a
// link's name in the address's query is not a link, and the page reads none there: an invitation is opened and stands over the list until a
// sign-in, an acceptance or an account with a password accepts it, and one the browser is
// found carrying, with no token in the URL, stands the same way; a sign-up link opens the
// account form; a confirmation link is posted once a session stands. The component ends no
// session on arrival: with nothing in the URL it asks for the session, and one standing is
// offered Continue or Sign out in the list's place. On every arrival the component renders
// nothing until the reads have answered, so a person found signed in moves straight on and
// is never shown a form, and no progress bar stands in for the page meanwhile. Every POST is preceded by a read of the
// list, so it carries a live XSRF token.

const descriptor: ApiDescriptor = {
  resources: {},
  methods: {},
  permissionDigestRoute: 'permission-digest',
  userDomainsRoute: 'user-domains',
  features: { route: 'features' },
};

const password: LoginMethod = {
  name: 'password',
  method: 'password',
  kind: 'password',
  label: 'Password',
  path: '/console/api/user/password/login',
};
const google: LoginMethod = {
  name: 'google',
  method: 'google',
  kind: 'redirect',
  label: 'Google',
  path: '/console/api/user/google/login',
};
/** A second Google registration, a different directory's. */
const fleetGoogle: LoginMethod = {
  name: 'google-one',
  method: 'google',
  kind: 'redirect',
  label: 'Fleet Google',
  path: '/console/api/user/google-one/login',
};
const entra: LoginMethod = {
  name: 'lakeside-entra',
  method: 'azure',
  kind: 'redirect',
  label: 'Lakeside staff',
  path: '/console/api/user/lakeside-entra/login',
};
const pendingRoutes = {
  status: '/console/api/user/pending',
  confirm: '/console/api/user/pending/confirm',
  cancel: '/console/api/user/pending/cancel',
  sendCode: '/console/api/user/pending/code',
  verifyCode: '/console/api/user/pending/code/verify',
  enrollEmail: '/console/api/user/pending/email',
};
const changePath = '/console/api/user/password/change';
const strengthPath = '/console/api/user/password/strength';
const consoleList: LoginMethods = {
  methods: [password, google],
  pending: pendingRoutes,
  changePassword: changePath,
  passwordStrength: strengthPath,
};
const invitationRoutes = {
  open: '/console/api/user/invitation',
  accept: '/console/api/user/invitation/accept',
  signUp: '/console/api/user/invitation/sign-up',
};
const emailRoutes = { add: '/console/api/user/email', verify: '/console/api/user/email/verify' };
const signUpRoutes = {
  start: '/console/api/user/sign-up',
  open: '/console/api/user/sign-up/open',
  complete: '/console/api/user/sign-up/complete',
};
const resetRoutes = {
  request: '/console/api/user/password-reset',
  open: '/console/api/user/password-reset/open',
  complete: '/console/api/user/password-reset/complete',
};
const emailConfirmRoute = '/console/api/user/email/confirm';
/** The list of a server that sends mail: invitations, the address step and an open sign-up. */
const mailingList: LoginMethods = {
  ...consoleList,
  invitation: invitationRoutes,
  email: emailRoutes,
  signUp: signUpRoutes,
};
/**
 * What opening an invitation answers for a person nobody holds an account for, whom the
 * Google registration could admit.
 */
const invited = {
  email: 'ensign@fleet.example',
  name: '',
  tenantId: '5d1c8e2a-7b3f-4a9e-b6d0-2c4f8a1e9b37',
  tenantName: 'Anvil',
  expiresAt: '2026-10-30T12:00:00Z',
  signUp: true,
  usernameIsEmail: false,
  methods: ['google'],
  accountExists: false,
  hasPassword: false,
};
/** The same invitation for a person whose account holds the address and signs in with a password. */
const invitedHolder = { ...invited, accountExists: true, hasPassword: true };
const dead = { status: 404, body: { message: 'That link has expired or was already used. Ask for a new one' } };
const waiting = {
  reason: 'confirmation',
  email: 'nova@fleet.example',
  expiresAt: '2026-10-17T12:10:00Z',
  returnUrl: '/console/missions',
};
/** What the send and enrollment routes answer: the masked address the code went to, and when it stops being accepted. */
const codeMailed = { codeEmail: 'n•••@fleet.example', codeSent: true, codeExpiresAt: '2026-10-17T12:10:00Z' };
/**
 * The step a sign-in that accepts an invitation waits on where it does not prove the
 * invited address: the code goes to the invited address, which the status names masked,
 * and nobody types one.
 */
const invitedCodeStep = {
  reason: 'mfa',
  email: '',
  expiresAt: '2026-10-17T12:10:00Z',
  returnUrl: '',
  factors: ['email-code'],
  emailCode: { codeEmail: 'n•••@fleet.example', codeSent: false },
};

/** What the server answers each route with; a spec changes an entry to script a step. */
interface Server {
  methods: LoginMethods;
  login: TransportResponse;
  status: TransportResponse;
  confirm: TransportResponse;
  sendCode: TransportResponse;
  verifyCode: TransportResponse;
  enrollEmail: TransportResponse;
  /** What the change route answers; a server that accepts the change also clears the mark. */
  change: TransportResponse;
  /** What the strength route answers about every password: strong enough by default. */
  strength: TransportResponse;
  invitationOpen: TransportResponse;
  invitationAccept: TransportResponse;
  invitationSignUp: TransportResponse;
  emailVerify: TransportResponse;
  signUpStart: TransportResponse;
  signUpOpen: TransportResponse;
  signUpComplete: TransportResponse;
  resetRequest: TransportResponse;
  resetOpen: TransportResponse;
  resetComplete: TransportResponse;
  emailConfirm: TransportResponse;
  authenticated: boolean;
  /** An administrator required a new password, which the person chooses before anything else is served. */
  passwordChangeRequired: boolean;
  /** The browser arrives signed in: the session read answers authenticated before any sign-in. */
  arrivesSignedIn: boolean;
  /** The address the signed-in account holds, as the session read answers it; none by default. */
  sessionEmail?: string;
  /** The signed-in person's name, as the session read answers it; none by default. */
  sessionName?: string;
  /** The signed-in account has not confirmed the address it holds; an address is confirmed by default. */
  sessionEmailUnconfirmed?: boolean;
  /** The tenant an invitation accepted in the sign-in seated the person in, as the session read names it; none by default. */
  sessionInvitedTenant?: string;
}

function server(overrides: Partial<Server> = {}): Server {
  return {
    methods: consoleList,
    login: { status: 200, body: { mfaIsRequired: false } },
    status: { status: 404, body: { message: 'no pending sign-in' } },
    confirm: { status: 200, body: { mfaIsRequired: false } },
    sendCode: { status: 200, body: codeMailed },
    verifyCode: { status: 200, body: { mfaIsRequired: false } },
    enrollEmail: { status: 200, body: codeMailed },
    change: { status: 200, body: undefined },
    strength: { status: 200, body: { strongEnough: true, strength: 80, minimum: 50 } },
    invitationOpen: { status: 200, body: invited },
    invitationAccept: { status: 200, body: { accepted: true } },
    // The link proves nothing of who holds it: the sign-up makes nobody and waits for the code.
    invitationSignUp: { status: 200, body: { mfaIsRequired: true } },
    emailVerify: { status: 200, body: { email: 'pax@fleet.example' } },
    signUpStart: { status: 200, body: {} },
    resetRequest: { status: 200, body: {} },
    resetOpen: { status: 200, body: { username: 'mate' } },
    resetComplete: { status: 200, body: { username: 'mate' } },
    emailConfirm: { status: 200, body: { email: 'mate@harbor.example' } },
    signUpOpen: { status: 200, body: { email: 'rookie@fleet.example', usernameIsEmail: false } },
    signUpComplete: { status: 200, body: { mfaIsRequired: false } },
    authenticated: true,
    passwordChangeRequired: false,
    arrivesSignedIn: false,
    ...overrides,
  };
}

function transportOf(state: Server): ScriptedTransport {
  // The session stands once a sign-in step was answered, or from the start when the browser arrives signed in.
  let signedIn = state.arrivesSignedIn;
  const signsIn = (answer: TransportResponse): TransportResponse => {
    if (answer.status < 400) {
      signedIn = true;
    }
    return answer;
  };
  return scriptedTransport((request: TransportRequest) => {
    const path = request.url.replace(/\?.*$/, '');
    switch (`${request.method} ${path}`) {
      case 'GET /console/api/user/methods':
        return { status: 200, body: state.methods };
      case 'POST /console/api/user/password/login':
        return signsIn(state.login);
      case `POST ${invitationRoutes.open}`:
        return state.invitationOpen;
      case `POST ${invitationRoutes.accept}`:
        return state.invitationAccept;
      case `POST ${invitationRoutes.signUp}`:
        return signsIn(state.invitationSignUp);
      case `POST ${emailRoutes.verify}`:
        return state.emailVerify;
      case `POST ${signUpRoutes.start}`:
        return state.signUpStart;
      case `POST ${resetRoutes.request}`:
        return state.resetRequest;
      case `POST ${resetRoutes.open}`:
        return state.resetOpen;
      case `POST ${resetRoutes.complete}`:
        return state.resetComplete;
      case `POST ${emailConfirmRoute}`:
        return state.emailConfirm;
      case `POST ${signUpRoutes.open}`:
        return state.signUpOpen;
      case `POST ${signUpRoutes.complete}`:
        return signsIn(state.signUpComplete);
      case 'GET /console/api/user/pending':
        return state.status;
      case 'POST /console/api/user/pending/confirm':
        return signsIn(state.confirm);
      case 'POST /console/api/user/pending/cancel':
        return { status: 200, body: undefined };
      case 'POST /console/api/user/pending/code':
        return state.sendCode;
      case 'POST /console/api/user/pending/code/verify':
        return signsIn(state.verifyCode);
      case 'POST /console/api/user/pending/email':
        return state.enrollEmail;
      case `POST ${changePath}`:
        if (state.change.status < 400) {
          state.passwordChangeRequired = false;
        }
        return state.change;
      case `POST ${strengthPath}`:
        return state.strength;
      case 'GET /console/api/user/session':
        return {
          status: 200,
          body: {
            authenticated: state.authenticated && signedIn,
            username: 'overseer',
            passwordChangeRequired: state.passwordChangeRequired,
            ...(state.sessionEmail === undefined ? {} : { email: state.sessionEmail }),
            ...(state.sessionName === undefined ? {} : { name: state.sessionName }),
            ...(state.sessionInvitedTenant === undefined ? {} : { invitedTenant: state.sessionInvitedTenant }),
            emailVerified: state.sessionEmail !== undefined && state.sessionEmailUnconfirmed !== true,
          },
        };
      case 'DELETE /console/api/user/session':
        state.authenticated = false;
        signedIn = false;
        return { status: 204, body: undefined };
      case 'GET /console/api/permission-digest':
        return { status: 200, body: {} };
      case 'GET /console/api/user-domains':
        return { status: 200, body: [] };
      case 'GET /console/api/features':
        return { status: 200, body: { enabled: [] } };
      default:
        return { status: 404, body: { message: `unscripted ${request.method} ${request.url}` } };
    }
  });
}

interface Page {
  fixture: ComponentFixture<LoginMethodsComponent>;
  component: LoginMethodsComponent;
  transport: ScriptedTransport;
  /** Where the component sent the browser, in order. */
  left: string[];
  /** How many times the component took a mailed link out of the address. */
  dropped: number;
  signedIn: string[];
  canceled: number;
  settle(): Promise<void>;
  element: HTMLElement;
}

/**
 * The component over the transport, arrived at an address, before its first change
 * detection. `address` is what the address carries, by name. A mailed link's token, named
 * by its kind (invitation, signUp, reset, address, verify), is in the fragment, where the
 * server writes it; everything else is in the query. With `inQuery` the token is in the
 * query instead, under the link's name, where the server writes none.
 */
async function mount(
  transport: ScriptedTransport,
  address: Record<string, string> = {},
  inputs: Record<string, unknown> = {},
  inQuery = false,
): Promise<Page> {
  const kinds: readonly string[] = MAILED_LINK_KINDS;
  const linked = Object.entries(address).filter(([name]) => kinds.includes(name) && !inQuery);
  const query = Object.fromEntries(Object.entries(address).filter(([name]) => !kinds.includes(name) || inQuery));
  const fragment = linked.length === 0 ? null : new URLSearchParams(linked).toString();
  const params = convertToParamMap(query);
  await TestBed.configureTestingModule({
    imports: [LoginMethodsComponent],
    providers: [
      provideResourceTesting({
        transport,
        client: (t) => createClient(descriptor, { baseUrl: '/console/api', transport: t }),
      }),
      {
        provide: ActivatedRoute,
        useValue: { queryParamMap: of(params), snapshot: { queryParamMap: params, fragment } },
      },
    ],
  }).compileComponents();
  const fixture = TestBed.createComponent(LoginMethodsComponent);
  for (const [name, value] of Object.entries(inputs)) {
    fixture.componentRef.setInput(name, value);
  }
  const component = fixture.componentInstance;
  const left: string[] = [];
  vi.spyOn(component as unknown as { leaveFor(url: string): void }, 'leaveFor').mockImplementation((url: string) => {
    left.push(url);
  });
  const signedIn: string[] = [];
  component.signedIn.subscribe((page) => signedIn.push(page));
  const page: Page = {
    fixture,
    component,
    transport,
    left,
    dropped: 0,
    signedIn,
    canceled: 0,
    element: fixture.nativeElement as HTMLElement,
    settle: async () => {
      fixture.detectChanges();
      await TestBed.inject(ApplicationRef).whenStable();
      fixture.detectChanges();
    },
  };
  component.canceled.subscribe(() => page.canceled++);
  // The route is a stub the router cannot navigate on: the call is counted, with the
  // requests made by then, and the address itself is proved over a real router below.
  vi.spyOn(component as unknown as { dropLink(): Promise<void> }, 'dropLink').mockImplementation(() => {
    page.dropped++;
    droppedBefore.push(transport.requests.length);
    return Promise.resolve();
  });
  return page;
}

/** For each mailed link a spec's pages took out of the address, how many requests the page had made by then. */
const droppedBefore: number[] = [];

/** The component over the server, arrived at the address, settled. */
async function pageOver(
  state: Server,
  address: Record<string, string> = {},
  inputs: Record<string, unknown> = {},
  inQuery = false,
): Promise<Page> {
  const page = await mount(transportOf(state), address, inputs, inQuery);
  await page.settle();
  return page;
}

const sent = (transport: ScriptedTransport): string[] => transport.requests.map((r) => `${r.method} ${r.url}`);
/** The bodies of the questions about a new password's strength, in order. */
const strengthAsked = (transport: ScriptedTransport): unknown[] =>
  transport.requests.filter((r) => r.method === 'POST' && r.url === strengthPath).map((r) => r.body);

/**
 * Types into the page's box of that name, once the page has drawn what it was last told to,
 * as a person types: a field the page binds to a box follows what is typed there, and the new
 * password's question is asked about what is in its box, never about a field set in code.
 */
async function typeInto(page: Page, name: string, typed: string): Promise<void> {
  await page.settle();
  const box = page.element.querySelector<HTMLInputElement>(`input[name="${name}"]`);
  if (!box) {
    throw new Error(`no ${name} box`);
  }
  box.value = typed;
  box.dispatchEvent(new Event('input'));
}

/** Mounts the application under a path for one spec, the way a base href does, and unmounts it afterwards. */
function mountedAt(href: string): () => void {
  const base = document.createElement('base');
  base.href = href;
  document.head.prepend(base);
  return () => base.remove();
}
const buttonsOf = (page: Page): string[] =>
  Array.from(page.element.querySelectorAll<HTMLButtonElement>('button.impulse-login-redirect')).map(
    (b) => b.textContent?.trim() ?? '',
  );
const messageOf = (page: Page): string | null =>
  page.element.querySelector('.impulse-login-message')?.textContent?.trim() ?? null;
const noneOfferedOf = (page: Page): string | null =>
  page.element.querySelector('.impulse-login-none-offered')?.textContent?.trim() ?? null;
const buttonClasses = [
  'impulse-login-accept',
  'impulse-login-submit',
  'impulse-login-redirect',
  'impulse-login-different-account',
  'impulse-login-create-account',
  'impulse-login-existing-account',
  'impulse-login-sign-up',
];
/** The buttons on screen, top to bottom, each named by its class. */
const orderOf = (page: Page): (string | undefined)[] =>
  Array.from(page.element.querySelectorAll('button')).map((button) =>
    buttonClasses.find((name) => button.classList.contains(name)),
  );

describe('LoginMethodsComponent renders the list', () => {
  const shapes: { name: string; methods: LoginMethod[]; wantForm: boolean; wantButtons: string[] }[] = [
    {
      name: 'the password and a redirect method',
      methods: [password, google],
      wantForm: true,
      wantButtons: ['Sign in with Google'],
    },
    { name: 'the password alone', methods: [password], wantForm: true, wantButtons: [] },
    { name: 'a redirect method alone', methods: [google], wantForm: false, wantButtons: ['Sign in with Google'] },
    {
      name: 'two redirect methods, in the server order',
      methods: [entra, google],
      wantForm: false,
      wantButtons: ['Sign in with Lakeside staff', 'Sign in with Google'],
    },
    { name: 'no method', methods: [], wantForm: false, wantButtons: [] },
  ];
  for (const tt of shapes) {
    it(tt.name, async () => {
      const page = await pageOver(server({ methods: { methods: tt.methods, pending: pendingRoutes } }));
      expect(sent(page.transport)).toEqual(['GET /console/api/user/methods', 'GET /console/api/user/session']);
      expect(page.element.querySelector('input[name="username"]') !== null).toBe(tt.wantForm);
      expect(page.element.querySelector('input[name="password"]') !== null).toBe(tt.wantForm);
      expect(buttonsOf(page)).toEqual(tt.wantButtons);
      expect(messageOf(page)).toBeNull();
      expect(page.element.querySelector('.impulse-login-pending')).toBeNull();
    });
  }

  it('shows nothing before the list answers', async () => {
    const transport = scriptedTransport(() => new Promise<TransportResponse>(() => undefined));
    await TestBed.configureTestingModule({
      imports: [LoginMethodsComponent],
      providers: [
        provideResourceTesting({
          transport,
          client: (t) => createClient(descriptor, { baseUrl: '/console/api', transport: t }),
        }),
      ],
    }).compileComponents();
    const fixture = TestBed.createComponent(LoginMethodsComponent);
    fixture.detectChanges();
    const element = fixture.nativeElement as HTMLElement;
    expect(element.querySelector('form')).toBeNull();
    expect(element.querySelectorAll('button')).toHaveLength(0);
    expect(element.querySelector('mat-progress-bar')).toBeNull();
    expect(element.textContent?.trim()).toBe('');
    expect(element.querySelector('.impulse-login-none-offered')).toBeNull();
    expect(fixture.componentInstance.arriving()).toBe(true);
  });

  describe('when the list names no method', () => {
    it('says sign-in is not set up here, and draws neither a form nor a button', async () => {
      const page = await pageOver(server({ methods: { methods: [], pending: pendingRoutes } }));
      expect(noneOfferedOf(page)).toBe('Sign-in is not set up here yet.');
      expect(noneOfferedOf(page)).toBe(DEFAULT_LOGIN_MESSAGES['noneOffered']);
      expect(page.element.querySelector('.impulse-login-none-offered')?.getAttribute('role')).toBe('status');
      expect(page.element.querySelector('form')).toBeNull();
      expect(page.element.querySelectorAll('button')).toHaveLength(0);
    });

    it('says nothing of it where the list names a method', async () => {
      for (const methods of [[password], [google]]) {
        TestBed.resetTestingModule();
        const page = await pageOver(server({ methods: { methods, pending: pendingRoutes } }));
        expect(noneOfferedOf(page)).toBeNull();
      }
    });
  });

  describe('when the arrival reads fail', () => {
    const sentence = 'The server did not answer. Try again in a moment.';
    const retryButton = (page: Page): HTMLButtonElement | null =>
      page.element.querySelector<HTMLButtonElement>('button.impulse-login-retry');
    const unreachableNote = (page: Page): string | null =>
      page.element.querySelector('.impulse-login-unreachable-note')?.textContent?.trim() ?? null;

    it('says the server did not answer and offers Try again, never the raw status', async () => {
      const page = await mount(scriptedTransport(() => ({ status: 504, body: undefined })));
      await page.settle();
      expect(page.component.arriving()).toBe(false);
      expect(page.component.unreachable()).toBe(true);
      expect(unreachableNote(page)).toBe(sentence);
      expect(retryButton(page)?.textContent?.trim()).toBe('Try again');
      expect(page.element.textContent).not.toContain('HTTP');
      expect(page.element.querySelector('form')).toBeNull();
      expect(messageOf(page)).toBeNull();
      expect(noneOfferedOf(page)).toBeNull();
    });

    it('says the same when no answer came at all', async () => {
      const page = await mount(scriptedTransport(() => Promise.reject(new TypeError('Failed to fetch'))));
      await page.settle();
      expect(unreachableNote(page)).toBe(sentence);
      expect(page.element.textContent).not.toContain('Failed to fetch');
    });

    it('holds the URL refusal back, and Try again reads again with the card held, then renders the whole list with it', async () => {
      const answering = transportOf(server());
      let refusals = 1;
      const transport = scriptedTransport((request: TransportRequest) => {
        if (refusals > 0 && request.url.endsWith('/user/methods')) {
          refusals--;
          return { status: 502, body: undefined };
        }
        return answering(request);
      });
      const page = await mount(transport, { code: 'no_roles' });
      await page.settle();
      expect(messageOf(page)).toBeNull();
      expect(buttonsOf(page)).toEqual([]);
      retryButton(page)!.click();
      expect(page.component.arriving()).toBe(true);
      expect(page.component.unreachable()).toBe(false);
      await page.settle();
      expect(page.component.arriving()).toBe(false);
      expect(retryButton(page)).toBeNull();
      // The URL carries a refusal, so the button already asks for the chooser and says so.
      expect(buttonsOf(page)).toEqual(['Choose a Google account']);
      expect(messageOf(page)).toBe('This account has no role in this application. Please contact your administrator.');
      expect(sent(transport).filter((line) => line === 'GET /console/api/user/methods')).toHaveLength(2);
    });
  });

  it("takes the application's label for a method by its registration name, the server's otherwise", async () => {
    const page = await pageOver(server(), {}, { labels: { google: 'the fleet directory', password: 'Crew password' } });
    expect(buttonsOf(page)).toEqual(['Sign in with the fleet directory']);
    const labels = Array.from(page.element.querySelectorAll('mat-label')).map((label) => label.textContent?.trim());
    expect(labels).toEqual(['Username', 'Crew password']);
    expect(page.element.textContent).not.toContain('with Google');
  });

  it('renders the sentence held for a refusal code in the URL, and nothing for a code it does not know', async () => {
    const refused = await pageOver(server(), { code: 'no_roles' });
    expect(messageOf(refused)).toBe(DEFAULT_LOGIN_MESSAGES['no_roles']);
    TestBed.resetTestingModule();
    const directory = await pageOver(server(), { code: 'connection_not_in_tenant' });
    expect(messageOf(directory)).toBe(DEFAULT_LOGIN_MESSAGES['connection_not_in_tenant']);
    TestBed.resetTestingModule();
    const unknown = await pageOver(server(), { code: 'call 555-0100 for a password reset' });
    expect(messageOf(unknown)).toBeNull();
  });
});

describe('LoginMethodsComponent signs in with the password', () => {
  async function signIn(page: Page, username = 'overseer', secret = 'lodestar'): Promise<void> {
    page.component.username = username;
    page.component.password = secret;
    await page.component.login();
    await page.settle();
  }

  it('reads the list again, posts the credentials to the path the list names, checks the session and emits the page the guard recorded', async () => {
    const page = await pageOver(server());
    TestBed.inject(AuthService).redirectUrl.set('/missions/m-7');
    await signIn(page);
    const requests = sent(page.transport);
    // The arrival reads the list and asks for the session; the sign-in reads the list again and posts.
    expect(requests.slice(0, 4)).toEqual([
      'GET /console/api/user/methods',
      'GET /console/api/user/session',
      'GET /console/api/user/methods',
      'POST /console/api/user/password/login',
    ]);
    expect(page.transport.requests[3].body).toEqual({ username: 'overseer', password: 'lodestar' });
    expect(requests.slice(4)).toContain('GET /console/api/user/session');
    expect(page.signedIn).toEqual(['/missions/m-7']);
    expect(TestBed.inject(AuthService).authenticated()).toBe(true);
    expect(TestBed.inject(AuthService).redirectUrl()).toBe('');
    expect(page.component.busy()).toBe(false);
    expect(page.component.password).toBe('');
  });

  it('emits home when the guard recorded no page, or recorded the login page itself', async () => {
    const page = await pageOver(server(), {}, { home: '/dashboard' });
    await signIn(page);
    TestBed.inject(AuthService).redirectUrl.set('/login?code=no_roles');
    await signIn(page);
    expect(page.signedIn).toEqual(['/dashboard', '/dashboard']);
  });

  const refusals: { name: string; answer: TransportResponse; want: string }[] = [
    {
      name: 'a refusal with a code the application holds a sentence for shows that sentence',
      answer: { status: 401, body: { message: 'User disabled', code: 'user_disabled' } },
      want: DEFAULT_LOGIN_MESSAGES['user_disabled'],
    },
    {
      name: "a wrong password shows the server's words",
      answer: {
        status: 401,
        body: { message: 'The username or password is wrong. Check what you entered and try again' },
      },
      want: 'The username or password is wrong. Check what you entered and try again',
    },
    {
      name: "a refusal with a code the application holds no sentence for shows the server's words",
      answer: { status: 403, body: { message: 'Ask the flight desk', code: 'not_provisioned' } },
      want: 'Ask the flight desk',
    },
    {
      name: 'a password refused because every organization of the person is directory only shows the sentence for directory_only',
      answer: { status: 403, body: { message: 'Sign-in denied', code: 'directory_only' } },
      want: DEFAULT_LOGIN_MESSAGES['directory_only'],
    },
    {
      name: 'a stranger from a directory whose organization admits people by invitation only shows the sentence for invitation_only',
      answer: { status: 403, body: { message: 'Sign-in denied', code: 'invitation_only' } },
      want: DEFAULT_LOGIN_MESSAGES['invitation_only'],
    },
    {
      name: 'a locked name shows the sentence held for the code the 429 body carries, with the wait in minutes',
      answer: {
        status: 429,
        body: { message: 'Too many sign-in attempts', code: 'too_many_attempts', retryAfter: 840 },
        headers: { 'retry-after': '840' },
      },
      want: `${DEFAULT_LOGIN_MESSAGES['too_many_attempts']} Try again in 14 minutes.`,
    },
    {
      name: 'a locked name with under a minute to wait shows the wait in seconds',
      answer: {
        status: 429,
        body: { message: 'Too many sign-in attempts', code: 'too_many_attempts', retryAfter: 45 },
        headers: { 'retry-after': '45' },
      },
      want: `${DEFAULT_LOGIN_MESSAGES['too_many_attempts']} Try again in 45 seconds.`,
    },
    {
      name: 'a locked name whose answer names no wait shows the sentence alone',
      answer: { status: 429, body: { message: 'Too many sign-in attempts', code: 'too_many_attempts' } },
      want: DEFAULT_LOGIN_MESSAGES['too_many_attempts'],
    },
  ];
  it('tells a person a directory-only organization refused what is true of how they signed in', async () => {
    // After a password: the organization does not sign in with one here.
    const password = await pageOver(
      server({ login: { status: 401, body: { message: 'Sign-in denied', code: 'directory_only' } } }),
    );
    await signIn(password, 'overseer', 'right');
    expect(messageOf(password)).toBe(
      'Your organization does not sign in with a password here. Please sign in the way your organization has set up.',
    );
    TestBed.resetTestingModule();
    // After Google or Microsoft with a personal account: no password was used, so none is named.
    const personal = await pageOver(server(), { code: 'directory_only_personal_account' });
    expect(messageOf(personal)).toBe(
      "Your organization admits only people who sign in with the account it gave them. Sign in with your organization's account, not a personal one.",
    );
    expect(messageOf(personal)).not.toContain('password');
  });

  for (const tt of refusals) {
    it(tt.name, async () => {
      const page = await pageOver(server({ login: tt.answer }));
      await signIn(page, 'overseer', 'wrong');
      expect(messageOf(page)).toBe(tt.want);
      expect(page.signedIn).toEqual([]);
      // The arrival's session read alone: a refused sign-in checks no session.
      expect(sent(page.transport).filter((request) => request === 'GET /console/api/user/session')).toHaveLength(1);
      expect(page.element.querySelector('input[name="password"]')).not.toBeNull();
      // The form stays as typed, for the person to correct.
      expect([page.component.username, page.component.password]).toEqual(['overseer', 'wrong']);
      expect(page.component.busy()).toBe(false);
      // The refusal is rendered in place and raises no notice.
      expect(TestBed.inject(NotificationService).notifications()).toEqual([]);
    });
  }

  it("a refusal's sentence replaces the one the URL carried, and a later sign-in clears it", async () => {
    const page = await pageOver(
      server({
        login: {
          status: 401,
          body: { message: 'The username or password is wrong. Check what you entered and try again' },
        },
      }),
      {
        code: 'no_roles',
      },
    );
    expect(messageOf(page)).toBe(DEFAULT_LOGIN_MESSAGES['no_roles']);
    await signIn(page, 'overseer', 'wrong');
    expect(messageOf(page)).toBe('The username or password is wrong. Check what you entered and try again');
  });

  it("a server fault shows the server's words in place and leaves the form", async () => {
    const page = await pageOver(server({ login: { status: 500, body: { message: 'store unavailable' } } }));
    await signIn(page);
    expect(messageOf(page)).toBe('store unavailable');
    expect(page.component.busy()).toBe(false);
  });

  it('a sign-in the server holds moves to the confirmation step without a navigation', async () => {
    const page = await pageOver(
      server({ login: { status: 200, body: { mfaIsRequired: true } }, status: { status: 200, body: waiting } }),
    );
    await signIn(page);
    expect(sent(page.transport)).toEqual([
      'GET /console/api/user/methods',
      'GET /console/api/user/session',
      'GET /console/api/user/methods',
      'POST /console/api/user/password/login',
      'GET /console/api/user/pending',
    ]);
    expect(page.left).toEqual([]);
    expect(page.signedIn).toEqual([]);
    expect(page.component.pending()).toEqual(waiting);
    expect(page.element.querySelector('input[name="confirmation"]')).not.toBeNull();
    expect(page.element.querySelector('input[name="username"]')).toBeNull();
    expect(page.element.textContent).toContain('nova@fleet.example');
  });

  it('a sign-in the server holds and names a page for sends the browser there', async () => {
    const page = await pageOver(
      server({ login: { status: 200, body: { mfaIsRequired: true, redirectUrl: '/console/mfa' } } }),
    );
    await signIn(page);
    expect(page.left).toEqual(['/console/mfa']);
    expect(sent(page.transport)).not.toContain('GET /console/api/user/pending');
  });

  it("a session check that finds no session shows the library's sentence", async () => {
    const page = await pageOver(server({ authenticated: false }));
    await signIn(page);
    expect(messageOf(page)).toBe(DEFAULT_LOGIN_MESSAGES['internal_error']);
    expect(page.signedIn).toEqual([]);
  });

  it('does nothing while a step is in flight, or when the list offers no password method', async () => {
    const page = await pageOver(server({ methods: { methods: [google], pending: pendingRoutes } }));
    await page.component.login();
    expect(sent(page.transport)).toEqual(['GET /console/api/user/methods', 'GET /console/api/user/session']);
  });
});

describe('LoginMethodsComponent runs the idle watch where the application says so', () => {
  async function signIn(page: Page): Promise<void> {
    page.component.username = 'overseer';
    page.component.password = 'lodestar';
    await page.component.login();
    await page.settle();
  }

  it('where IDLE_WATCH is true, stops the watch the application started when it is made, and starts it before it emits signedIn', async () => {
    // The application's start as provideApplication makes it: the watch runs on every page.
    TestBed.configureTestingModule({
      providers: [
        { provide: IDLE_WATCH, useValue: true },
        provideEnvironmentInitializer(() => inject(IdleService).start()),
      ],
    });
    const page = await pageOver(server());
    const idle = TestBed.inject(IdleService);
    expect(idle.isActive()).toBe(false);
    const activeAtSignedIn: boolean[] = [];
    page.component.signedIn.subscribe(() => activeAtSignedIn.push(idle.isActive()));
    await signIn(page);
    expect(page.signedIn).toEqual(['/']);
    expect(activeAtSignedIn).toEqual([true]);
    idle.stop();
  });

  it('where nothing provides IDLE_WATCH, neither stops nor starts the watch', async () => {
    const stop = vi.spyOn(IdleService.prototype, 'stop');
    const start = vi.spyOn(IdleService.prototype, 'start');
    try {
      const page = await pageOver(server());
      await signIn(page);
      expect(page.signedIn).toEqual(['/']);
      expect(stop).not.toHaveBeenCalled();
      expect(start).not.toHaveBeenCalled();
    } finally {
      stop.mockRestore();
      start.mockRestore();
    }
  });
});

describe('LoginMethodsComponent sends the browser to a redirect method', () => {
  it('names the page the guard recorded as the one to return to, as a browser path under the application mount', async () => {
    const unmount = mountedAt('/console/');
    try {
      const page = await pageOver(server());
      TestBed.inject(AuthService).redirectUrl.set('/missions?sector=anvil');
      page.component.signInThrough(google);
      expect(page.left).toEqual([
        `/console/api/user/google/login?returnUrl=${encodeURIComponent('/console/missions?sector=anvil')}`,
      ]);
    } finally {
      unmount();
    }
  });

  it('names home when the guard recorded no page', async () => {
    const page = await pageOver(server(), {}, { home: '/dashboard' });
    page.component.signInThrough(google);
    expect(page.left).toEqual([`/console/api/user/google/login?returnUrl=${encodeURIComponent('/dashboard')}`]);
  });

  it('does nothing while a step is in flight', async () => {
    const page = await pageOver(server());
    page.component.busy.set(true);
    page.component.signInThrough(google);
    expect(page.left).toEqual([]);
  });

  it('after a refusal in the URL, asks the provider for its account chooser, says so on the button, and offers no "Use a different account"', async () => {
    const page = await pageOver(server(), { code: 'not_invited' }, { home: '/dashboard' });
    expect(page.element.querySelector('.impulse-login-different-account')).toBeNull();
    expect(page.element.querySelector('.impulse-login-chooser-note')).toBeNull();
    expect(buttonsOf(page)).toEqual(['Choose a Google account']);
    page.component.signInThrough(google);
    expect(page.left).toEqual([
      `/console/api/user/google/login?returnUrl=${encodeURIComponent('/dashboard')}&prompt=select_account`,
    ]);
  });

  it('offers one "Use a different account" under the redirect buttons on a stop without a refusal; pressed, every button becomes a chooser', async () => {
    const page = await pageOver(
      server({ methods: { methods: [password, google, entra], pending: pendingRoutes } }),
      {},
      { home: '/dashboard' },
    );
    const links = Array.from(page.element.querySelectorAll<HTMLButtonElement>('.impulse-login-different-account'));
    expect(links.map((link) => link.textContent?.trim())).toEqual(['Use a different account']);
    expect(buttonsOf(page)).toEqual(['Sign in with Google', 'Sign in with Lakeside staff']);
    expect(orderOf(page)).toEqual([
      'impulse-login-submit',
      'impulse-login-redirect',
      'impulse-login-redirect',
      'impulse-login-different-account',
    ]);
    links[0]?.click();
    page.fixture.detectChanges();
    // The press sends nobody anywhere: it changes what the buttons will ask for, and says so.
    expect(page.left).toEqual([]);
    expect(buttonsOf(page)).toEqual(['Choose a Google account', 'Choose a Lakeside staff account']);
    expect(page.element.querySelector('.impulse-login-different-account')).toBeNull();
    expect(page.element.querySelector('.impulse-login-chooser-note')?.textContent?.trim()).toBe(
      'The provider will ask you which account',
    );
    page.component.signInThrough(entra);
    expect(page.left).toEqual([
      `/console/api/user/lakeside-entra/login?returnUrl=${encodeURIComponent('/dashboard')}&prompt=select_account`,
    ]);
    // A label that opens with a vowel takes "an".
    expect(page.component.redirectCaption({ ...google, label: 'Okta' })).toBe('Choose an Okta account');
  });

  it('offers no "Use a different account" when the list has no redirect method', async () => {
    const page = await pageOver(server({ methods: { methods: [password], pending: pendingRoutes } }));
    expect(page.element.querySelector('.impulse-login-different-account')).toBeNull();
    expect(page.element.querySelector('.impulse-login-chooser')).toBeNull();
  });
});

describe('LoginMethodsComponent forwards a deep link to the only redirect method', () => {
  const googleOnly: LoginMethods = { methods: [google], pending: pendingRoutes };

  /** The component over the server, the guard having recorded the page, arrived and settled. */
  async function arrivedFrom(
    recorded: string | (() => string),
    state: Server,
    query: Record<string, string> = {},
  ): Promise<Page> {
    const page = await mount(transportOf(state), query);
    TestBed.inject(AuthService).redirectUrl.set(typeof recorded === 'string' ? recorded : recorded());
    await page.settle();
    return page;
  }

  it('forwards at once, naming the recorded page as the one to return to, and renders nothing meanwhile', async () => {
    const unmount = mountedAt('/console/');
    try {
      const page = await arrivedFrom('/missions?sector=anvil', server({ methods: googleOnly }));
      expect(page.left).toEqual([
        `/console/api/user/google/login?returnUrl=${encodeURIComponent('/console/missions?sector=anvil')}`,
      ]);
      expect(page.component.arriving()).toBe(true);
      expect(page.element.textContent?.trim()).toBe('');
      expect(sent(page.transport)).toEqual(['GET /console/api/user/methods', 'GET /console/api/user/session']);
    } finally {
      unmount();
    }
  });

  const stops: {
    name: string;
    recorded: string | (() => string);
    state: () => Server;
    query?: Record<string, string>;
  }[] = [
    { name: 'a direct visit, no page recorded', recorded: '', state: () => server({ methods: googleOnly }) },
    {
      name: 'the login page itself recorded, where a sign-out lands',
      recorded: () => TestBed.inject(FRONTEND_LOGIN_PATH),
      state: () => server({ methods: googleOnly }),
    },
    {
      name: 'a refusal code in the URL',
      recorded: '/missions',
      state: () => server({ methods: googleOnly }),
      query: { code: 'not_invited' },
    },
    {
      name: 'a step in the URL',
      recorded: '/missions',
      state: () => server({ methods: googleOnly, status: { status: 200, body: waiting } }),
      query: { pending: 'confirmation' },
    },
    { name: 'a password method beside the redirect', recorded: '/missions', state: () => server() },
    {
      name: 'two redirect methods',
      recorded: '/missions',
      state: () => server({ methods: { methods: [google, entra], pending: pendingRoutes } }),
    },
    {
      name: 'the password method alone',
      recorded: '/missions',
      state: () => server({ methods: { methods: [password], pending: pendingRoutes } }),
    },
    {
      name: 'a session found standing',
      recorded: '/missions',
      state: () => server({ methods: googleOnly, arrivesSignedIn: true }),
    },
  ];
  for (const tt of stops) {
    it(`stops on ${tt.name}`, async () => {
      const page = await arrivedFrom(tt.recorded, tt.state(), tt.query);
      expect(page.left).toEqual([]);
      expect(page.component.arriving()).toBe(false);
    });
  }
});

describe('LoginMethodsComponent returns the browser to the address the login URL names', () => {
  beforeEach(() => sessionStorage.clear());
  afterEach(() => sessionStorage.clear());

  /** The persona sign-in's picker: a page the server serves behind the session, which no route of the application draws. */
  const picker = '/persona/pick/req-1';
  const googleTo = (address: string): string =>
    `/console/api/user/google/login?returnUrl=${encodeURIComponent(address)}`;
  async function signIn(page: Page): Promise<void> {
    page.component.username = 'overseer';
    page.component.password = 'lodestar';
    await page.component.login();
    await page.settle();
  }

  it('a password sign-in sends the browser there with a full navigation and emits nothing', async () => {
    const page = await pageOver(server(), { returnUrl: picker }, { home: '/dashboard' });
    await signIn(page);
    expect(page.left).toEqual([picker]);
    expect(page.signedIn).toEqual([]);
    expect(TestBed.inject(AuthService).authenticated()).toBe(true);
  });

  it('the address outranks the page the guard recorded', async () => {
    const page = await pageOver(server(), { returnUrl: picker });
    TestBed.inject(AuthService).redirectUrl.set('/missions/m-7');
    await signIn(page);
    expect(page.left).toEqual([picker]);
    expect(page.signedIn).toEqual([]);
  });

  it('a redirect method is sent the address as named, not resolved against the application mount', async () => {
    const unmount = mountedAt('/console/');
    try {
      const page = await pageOver(server(), { returnUrl: picker });
      page.component.signInThrough(google);
      expect(page.left).toEqual([googleTo(picker)]);
    } finally {
      unmount();
    }
  });

  it('the only redirect method is forwarded to at once, the address named, rendering nothing', async () => {
    const page = await pageOver(server({ methods: { methods: [google], pending: pendingRoutes } }), {
      returnUrl: picker,
    });
    expect(page.left).toEqual([googleTo(picker)]);
    expect(page.component.arriving()).toBe(true);
    expect(page.element.querySelector('button')).toBeNull();
  });

  it('a session found standing is sent there on Continue', async () => {
    const page = await pageOver(server({ arrivesSignedIn: true }), { returnUrl: picker });
    await page.component.continueAs();
    await page.settle();
    expect(page.left).toEqual([picker]);
    expect(page.signedIn).toEqual([]);
  });

  it('the address survives the sign-in code step of a password sign-in, whose status names no address', async () => {
    const codeStep = { ...waiting, reason: 'mfa', returnUrl: '', factors: ['email-code'], emailCode: codeMailed };
    const page = await pageOver(
      server({
        login: { status: 200, body: { mfaIsRequired: true } },
        status: { status: 200, body: codeStep },
        verifyCode: { status: 200, body: { mfaIsRequired: false } },
      }),
      { returnUrl: picker },
    );
    await signIn(page);
    expect(page.element.querySelector('input[name="code"]')).not.toBeNull();
    page.component.signInCode = '123456';
    await page.component.verifyCode();
    await page.settle();
    expect(page.left).toEqual([picker]);
    expect(page.signedIn).toEqual([]);
  });

  it('a sign-in that routes in place carries nothing: the tenant an invitation seated the person in stays with the service', async () => {
    const page = await pageOver(server({ sessionInvitedTenant: 't-2' }), {}, { home: '/dashboard' });
    await signIn(page);
    expect(page.signedIn).toEqual(['/dashboard']);
    expect(page.left).toEqual([]);
    expect(sessionStorage.getItem('impulse-invited:/')).toBeNull();
    expect(TestBed.inject(AuthService).invitedTenant()).toBe('t-2');
  });

  for (const returnUrl of [
    'https://evil.example/pick',
    '//evil.example/pick',
    '/persona/../pick',
    '/persona/pick%5c',
    '/console/login?code=x',
    '/console/logout',
    'persona/pick/req-1',
  ]) {
    it(`drops an address the server would not keep, or one naming this page or the sign-out page, and lands as if the URL named nothing (${returnUrl})`, async () => {
      const unmount = mountedAt('/console/');
      try {
        const page = await pageOver(server(), { returnUrl }, { home: '/dashboard' });
        await signIn(page);
        expect(page.left).toEqual([]);
        expect(page.signedIn).toEqual(['/dashboard']);
      } finally {
        unmount();
      }
    });
  }
});

describe('LoginMethodsComponent renders the pending step', () => {
  beforeEach(() => sessionStorage.clear());
  afterEach(() => sessionStorage.clear());

  it('entered with ?pending=, reads the status after the list and shows the confirmation form', async () => {
    const page = await pageOver(server({ status: { status: 200, body: waiting } }), { pending: 'confirmation' });
    expect(sent(page.transport)).toEqual(['GET /console/api/user/methods', 'GET /console/api/user/pending']);
    expect(page.component.pending()).toEqual(waiting);
    expect(page.element.querySelector('.impulse-login-pending')).not.toBeNull();
    expect(page.element.querySelector('input[name="confirmation"]')).not.toBeNull();
    expect(page.element.querySelector('input[name="username"]')).toBeNull();
    expect(buttonsOf(page)).toEqual([]);
  });

  it('without ?pending= the status is not read', async () => {
    const page = await pageOver(server({ status: { status: 200, body: waiting } }));
    expect(sent(page.transport)).toEqual(['GET /console/api/user/methods', 'GET /console/api/user/session']);
    expect(page.component.pending()).toBeUndefined();
  });

  it('a step the server reports as expired shows the list with the sentence for pending_expired', async () => {
    const page = await pageOver(
      server({
        status: { status: 401, body: { message: 'the pending sign-in has expired', code: 'pending_expired' } },
      }),
      { pending: 'confirmation' },
    );
    expect(page.component.pending()).toBeUndefined();
    expect(page.element.querySelector('input[name="username"]')).not.toBeNull();
    expect(messageOf(page)).toBe(DEFAULT_LOGIN_MESSAGES['pending_expired']);
  });

  it('a step the server no longer holds shows the list alone', async () => {
    const page = await pageOver(server(), { pending: 'confirmation' });
    expect(page.component.pending()).toBeUndefined();
    expect(page.element.querySelector('input[name="username"]')).not.toBeNull();
    expect(messageOf(page)).toBeNull();
  });

  for (const body of [
    { ...waiting, reason: 'mfa', factors: ['totp'] },
    { ...waiting, reason: 'device-approval' },
  ]) {
    it(`a step this page does not render (${body.reason}) says the page is older than the server, with the cancel`, async () => {
      const page = await pageOver(server({ status: { status: 200, body } }), { pending: body.reason });
      expect(page.element.querySelector('input[name="confirmation"]')).toBeNull();
      expect(page.element.querySelector('input[name="code"]')).toBeNull();
      expect(page.element.querySelector('.impulse-login-pending-note')?.textContent?.trim()).toBe(
        PAGE_OLDER_THAN_SERVER,
      );
      expect(page.element.querySelector('button.impulse-login-cancel')).not.toBeNull();
    });
  }

  describe('on a server with no password sign-in, whose list names no confirmation route', () => {
    const directoryList: LoginMethods = {
      methods: [google],
      pending: {
        status: pendingRoutes.status,
        cancel: pendingRoutes.cancel,
        sendCode: pendingRoutes.sendCode,
        verifyCode: pendingRoutes.verifyCode,
        enrollEmail: pendingRoutes.enrollEmail,
      },
    };

    it('a sign-in that waits for the mailed code shows the code form', async () => {
      const body = { ...waiting, reason: 'mfa', factors: ['email-code'], emailCode: { ...codeMailed } };
      const page = await pageOver(server({ methods: directoryList, status: { status: 200, body } }), {
        pending: 'mfa',
      });
      expect(page.component.confirmOffered()).toBe(false);
      expect(page.element.querySelector('input[name="code"]')).not.toBeNull();
      expect(page.element.querySelector('input[name="confirmation"]')).toBeNull();
      expect(page.element.querySelector('button.impulse-login-cancel')).not.toBeNull();
    });

    it('a sign-in that waits for a password offers no password form, says why, and posts nothing but the cancel', async () => {
      const page = await pageOver(server({ methods: directoryList, status: { status: 200, body: waiting } }), {
        pending: 'confirmation',
      });
      expect(page.element.querySelector('input[name="confirmation"]')).toBeNull();
      expect(page.element.querySelector('.impulse-login-pending-note')?.textContent?.trim()).toBe(
        NO_PASSWORD_CONFIRMATION,
      );
      page.component.confirmation = 'lodestar';
      await page.component.confirm();
      expect(sent(page.transport)).toEqual(['GET /console/api/user/methods', 'GET /console/api/user/pending']);
      expect(page.element.querySelector('button.impulse-login-cancel')).not.toBeNull();
      await page.component.cancel();
      expect(sent(page.transport).slice(2)).toEqual([
        'GET /console/api/user/methods',
        'POST /console/api/user/pending/cancel',
      ]);
    });
  });

  it('a list that names the confirmation route offers the password form', async () => {
    const page = await pageOver(server({ status: { status: 200, body: waiting } }), { pending: 'confirmation' });
    expect(page.component.confirmOffered()).toBe(true);
    expect(page.element.querySelector('.impulse-login-pending-note')?.textContent?.trim()).not.toBe(
      NO_PASSWORD_CONFIRMATION,
    );
  });

  it('declares the steps it renders in the package as in the code', () => {
    expect(packageJson.impulseframework.signInSteps).toEqual([...SIGN_IN_STEPS]);
  });

  for (const step of SIGN_IN_STEPS) {
    it(`renders the ${step} step it declares`, async () => {
      const [reason, factor] = step.split(':');
      const body =
        factor === 'email-code'
          ? { ...waiting, reason, factors: [factor], emailCode: { ...codeMailed } }
          : { ...waiting, reason };
      const page = await pageOver(server({ status: { status: 200, body } }), { pending: reason });
      expect(page.element.querySelector('.impulse-login-pending-note')?.textContent?.trim()).not.toBe(
        PAGE_OLDER_THAN_SERVER,
      );
      expect(page.element.querySelector(factor ? 'input[name="code"]' : 'input[name="confirmation"]')).not.toBeNull();
    });
  }

  async function confirmWith(page: Page, secret: string): Promise<void> {
    page.component.confirmation = secret;
    await page.component.confirm();
    await page.settle();
  }

  it('confirms with the password after reading the list again, checks the session and sends the browser to the address the sign-in returns to', async () => {
    const page = await pageOver(server({ status: { status: 200, body: waiting } }), { pending: 'confirmation' });
    await confirmWith(page, 'lodestar');
    const requests = sent(page.transport);
    expect(requests.slice(2, 5)).toEqual([
      'GET /console/api/user/methods',
      'POST /console/api/user/pending/confirm',
      'GET /console/api/user/session',
    ]);
    expect(page.transport.requests[3].body).toEqual({ password: 'lodestar' });
    // The address the server reports is loaded by the browser, never routed to: the server named it.
    expect(page.left).toEqual(['/console/missions']);
    expect(page.signedIn).toEqual([]);
    expect(page.component.pending()).toBeUndefined();
  });

  for (const returnUrl of ['/console/missions/m-7', '/portal/tracker']) {
    it(`sends the browser to the address the server reports as it is, under the application mount or outside it (${returnUrl})`, async () => {
      const unmount = mountedAt('/console/');
      try {
        const page = await pageOver(server({ status: { status: 200, body: { ...waiting, returnUrl } } }), {
          pending: 'confirmation',
        });
        await confirmWith(page, 'lodestar');
        expect(page.left).toEqual([returnUrl]);
        expect(page.signedIn).toEqual([]);
      } finally {
        unmount();
      }
    });
  }

  // A provider's sign-in held for the code comes back to this page with the address it
  // returns to; the page reads the session, the read the server names an accepted
  // invitation's tenant on, and then loads the address, which starts the application again.
  const codeStepReturning = { ...waiting, reason: 'mfa', factors: ['email-code'], emailCode: codeMailed };
  for (const invitedTenant of ['t-2', undefined]) {
    it(`carries the tenant the session read named across the load that follows the code, and nothing where it named none (${invitedTenant ?? 'none'})`, async () => {
      const page = await pageOver(
        server({ status: { status: 200, body: codeStepReturning }, sessionInvitedTenant: invitedTenant }),
        { pending: 'mfa' },
      );
      page.component.signInCode = '123456';
      await page.component.verifyCode();
      await page.settle();
      expect(page.left).toEqual(['/console/missions']);
      expect(page.signedIn).toEqual([]);
      const record = sessionStorage.getItem('impulse-invited:/');
      expect(record === null ? null : JSON.parse(record)).toEqual(
        invitedTenant === undefined ? null : { username: 'overseer', tenant: invitedTenant },
      );
    });
  }

  for (const returnUrl of ['', '/']) {
    it(`emits home when the sign-in had no page to return to (the status says ${JSON.stringify(returnUrl)})`, async () => {
      const page = await pageOver(
        server({ status: { status: 200, body: { ...waiting, returnUrl } } }),
        { pending: 'confirmation' },
        {
          home: '/dashboard',
        },
      );
      await confirmWith(page, 'lodestar');
      expect(page.signedIn).toEqual(['/dashboard']);
      expect(page.left).toEqual([]);
    });
  }

  it("a wrong password shows the server's words and keeps the step", async () => {
    const page = await pageOver(
      server({
        status: { status: 200, body: waiting },
        confirm: {
          status: 401,
          body: { message: 'The username or password is wrong. Check what you entered and try again' },
        },
      }),
      { pending: 'confirmation' },
    );
    await confirmWith(page, 'wrong');
    expect(messageOf(page)).toBe('The username or password is wrong. Check what you entered and try again');
    expect(page.component.pending()).toEqual(waiting);
    expect(page.element.querySelector('input[name="confirmation"]')).not.toBeNull();
  });

  it('a locked name shows the sentence for the code the 429 body carries, with the wait, and keeps the step', async () => {
    const page = await pageOver(
      server({
        status: { status: 200, body: waiting },
        confirm: {
          status: 429,
          body: { message: 'Too many sign-in attempts', code: 'too_many_attempts', retryAfter: 840 },
          headers: { 'retry-after': '840' },
        },
      }),
      { pending: 'confirmation' },
    );
    await confirmWith(page, 'wrong');
    expect(messageOf(page)).toBe(`${DEFAULT_LOGIN_MESSAGES['too_many_attempts']} Try again in 14 minutes.`);
    expect(page.component.pending()).toEqual(waiting);
    expect(page.element.querySelector('input[name="confirmation"]')).not.toBeNull();
    expect(TestBed.inject(NotificationService).notifications()).toEqual([]);
  });

  const endings: { name: string; answer: TransportResponse; want: string }[] = [
    {
      name: 'an expired step returns to the list with its sentence',
      answer: { status: 401, body: { message: 'the pending sign-in has expired', code: 'pending_expired' } },
      want: DEFAULT_LOGIN_MESSAGES['pending_expired'],
    },
    {
      name: "a step the server no longer holds returns to the list with the server's words",
      answer: { status: 404, body: { message: 'no pending sign-in' } },
      want: 'no pending sign-in',
    },
    {
      name: "a step the sign-in does not wait for returns to the list with the server's words",
      answer: { status: 409, body: { message: 'the pending sign-in does not wait for a password confirmation' } },
      want: 'the pending sign-in does not wait for a password confirmation',
    },
  ];
  for (const tt of endings) {
    it(tt.name, async () => {
      const page = await pageOver(server({ status: { status: 200, body: waiting }, confirm: tt.answer }), {
        pending: 'confirmation',
      });
      await confirmWith(page, 'lodestar');
      expect(messageOf(page)).toBe(tt.want);
      expect(page.component.pending()).toBeUndefined();
      expect(page.element.querySelector('input[name="username"]')).not.toBeNull();
    });
  }

  it('a confirmation the policy holds again for MFA reads the status again', async () => {
    const state = server({
      status: { status: 200, body: waiting },
      confirm: { status: 200, body: { mfaIsRequired: true } },
    });
    const page = await pageOver(state, { pending: 'confirmation' });
    state.status = { status: 200, body: { ...waiting, reason: 'mfa' } };
    await confirmWith(page, 'lodestar');
    expect(page.component.pending()?.reason).toBe('mfa');
    expect(page.signedIn).toEqual([]);
  });

  it('cancels through the cancel route after reading the list again, returns to the list and says so', async () => {
    const page = await pageOver(server({ status: { status: 200, body: waiting } }), { pending: 'confirmation' });
    await page.component.cancel();
    await page.settle();
    expect(sent(page.transport).slice(2)).toEqual([
      'GET /console/api/user/methods',
      'POST /console/api/user/pending/cancel',
    ]);
    expect(page.component.pending()).toBeUndefined();
    expect(page.canceled).toBe(1);
    expect(page.element.querySelector('input[name="username"]')).not.toBeNull();
  });
});

describe('LoginMethodsComponent runs the sign-in code step', () => {
  /**
   * The sign-in waits for the code; none stands yet, and the account holds an address. The
   * application remembers browsers, so the step offers it.
   */
  const codeStep = {
    ...waiting,
    reason: 'mfa',
    factors: ['email-code'],
    emailCode: { codeEmail: 'n•••@fleet.example', codeSent: false, rememberOffered: true },
  };
  /** A code stands, as after a reload of the step. */
  const standing = { ...codeStep, emailCode: { ...codeMailed, rememberOffered: true } };
  /** A code stands where an administrator turned remembering off: the server leaves the field out. */
  const standingNotRemembered = { ...codeStep, emailCode: codeMailed };
  /** The account holds no address: one is asked for before a code can be sent. */
  const noAddress = { ...codeStep, emailCode: { enrollEmail: true, codeSent: false, rememberOffered: true } };
  const mailed = {
    codeEmail: 'n•••@fleet.example',
    enrollEmail: false,
    codeSent: true,
    codeExpiresAt: '2026-10-17T12:10:00Z',
    rememberOffered: true,
  };
  const noteOf = (page: Page): string | null =>
    page.element.querySelector('.impulse-login-pending-note')?.textContent?.trim() ?? null;
  const resendOf = (page: Page): string | null =>
    page.element.querySelector('button.impulse-login-resend')?.textContent?.trim() ?? null;

  it('entered with ?pending=mfa and no code standing, has the code mailed at once and shows the code form with where it went', async () => {
    const page = await pageOver(server({ status: { status: 200, body: codeStep } }), { pending: 'mfa' });
    expect(sent(page.transport)).toEqual([
      'GET /console/api/user/methods',
      'GET /console/api/user/pending',
      'GET /console/api/user/methods',
      'POST /console/api/user/pending/code',
    ]);
    expect(page.component.pending()?.emailCode).toEqual(mailed);
    expect(noteOf(page)).toBe('We sent a sign-in code to n•••@fleet.example. Enter it to finish signing in.');
    expect(page.element.querySelector('input[name="code"]')).not.toBeNull();
    expect(page.element.querySelector('input[name="confirmation"]')).toBeNull();
    expect(page.element.querySelector('input[name="username"]')).toBeNull();
    expect(resendOf(page)).toBe('Send a new code');
    expect(page.element.querySelector('button.impulse-login-cancel')).not.toBeNull();
  });

  it('a code already standing is not sent again: the form shows at once', async () => {
    const page = await pageOver(server({ status: { status: 200, body: standing } }), { pending: 'mfa' });
    expect(sent(page.transport)).toEqual(['GET /console/api/user/methods', 'GET /console/api/user/pending']);
    expect(page.element.querySelector('input[name="code"]')).not.toBeNull();
  });

  it('a password sign-in the policy holds for the code reads the status and has the code mailed', async () => {
    const page = await pageOver(
      server({ login: { status: 200, body: { mfaIsRequired: true } }, status: { status: 200, body: codeStep } }),
    );
    page.component.username = 'nova';
    page.component.password = 'lodestar';
    await page.component.login();
    await page.settle();
    expect(sent(page.transport).slice(2)).toEqual([
      'GET /console/api/user/methods',
      'POST /console/api/user/password/login',
      'GET /console/api/user/pending',
      'GET /console/api/user/methods',
      'POST /console/api/user/pending/code',
    ]);
    expect(page.element.querySelector('input[name="code"]')).not.toBeNull();
    expect(page.signedIn).toEqual([]);
  });

  it("a sending the server refuses shows its sentence with the wait, and the send button in the form's place", async () => {
    const page = await pageOver(
      server({
        status: { status: 200, body: codeStep },
        sendCode: { status: 429, body: { message: 'too many codes', code: 'too_many_emails', retryAfter: 600 } },
      }),
      { pending: 'mfa' },
    );
    expect(messageOf(page)).toBe(`${DEFAULT_LOGIN_MESSAGES['too_many_emails']} Try again in 10 minutes.`);
    expect(page.component.pending()?.emailCode?.codeSent).toBe(false);
    expect(noteOf(page)).toBe('A sign-in code can be sent to n•••@fleet.example.');
    expect(page.element.querySelector('input[name="code"]')).toBeNull();
    expect(resendOf(page)).toBe('Send code');
  });

  it('a code the server will not mail yet keeps Send code off until the wait has passed, then sends again', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    try {
      const script = server({
        status: { status: 200, body: codeStep },
        sendCode: { status: 429, body: { message: 'too many codes', code: 'too_many_emails', retryAfter: 600 } },
      });
      const page = await pageOver(script, { pending: 'mfa' });
      const button = (): HTMLButtonElement | null => page.element.querySelector('button.impulse-login-resend');
      expect(button()?.disabled).toBe(true);
      const asked = page.transport.requests.length;
      await page.component.sendCode();
      expect(page.transport.requests.length).toBe(asked);
      await vi.advanceTimersByTimeAsync(599_000);
      await page.settle();
      expect(button()?.disabled).toBe(true);
      await vi.advanceTimersByTimeAsync(1_000);
      await page.settle();
      expect(button()?.disabled).toBe(false);
      script.sendCode = { status: 200, body: codeMailed };
      await page.component.sendCode();
      await page.settle();
      expect(page.component.pending()?.emailCode?.codeSent).toBe(true);
      expect(page.element.querySelector('input[name="code"]')).not.toBeNull();
    } finally {
      vi.useRealTimers();
    }
  });

  it("an address the server will not mail yet keeps the enrollment's Send code off while the wait lasts", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    try {
      const page = await pageOver(
        server({
          status: { status: 200, body: noAddress },
          enrollEmail: { status: 429, body: { message: 'too many codes', code: 'too_many_emails', retryAfter: 60 } },
        }),
        { pending: 'mfa' },
      );
      page.component.codeEmail = 'nova@fleet.example';
      await page.component.enrollEmail();
      await page.settle();
      const button = (): HTMLButtonElement | null => page.element.querySelector('button.impulse-login-submit');
      expect(messageOf(page)).toBe(`${DEFAULT_LOGIN_MESSAGES['too_many_emails']} Try again in 1 minute.`);
      expect(button()?.disabled).toBe(true);
      await vi.advanceTimersByTimeAsync(60_000);
      await page.settle();
      expect(button()?.disabled).toBe(false);
    } finally {
      vi.useRealTimers();
    }
  });

  it('an account without an address asks for one, posts it to the enrollment route, then shows the code form', async () => {
    const page = await pageOver(server({ status: { status: 200, body: noAddress } }), { pending: 'mfa' });
    expect(sent(page.transport)).toEqual(['GET /console/api/user/methods', 'GET /console/api/user/pending']);
    expect(page.element.querySelector('input[name="codeEmail"]')).not.toBeNull();
    expect(page.element.querySelector('input[name="code"]')).toBeNull();
    expect(noteOf(page)).toBe(
      'Your account has no email address yet. Enter one and we will send a sign-in code to it.',
    );
    page.component.codeEmail = 'nova@fleet.example';
    await page.component.enrollEmail();
    await page.settle();
    expect(sent(page.transport).slice(2)).toEqual([
      'GET /console/api/user/methods',
      'POST /console/api/user/pending/email',
    ]);
    expect(page.transport.requests[3].body).toEqual({ email: 'nova@fleet.example' });
    expect(page.component.pending()?.emailCode).toEqual(mailed);
    expect(page.element.querySelector('input[name="codeEmail"]')).toBeNull();
    expect(page.element.querySelector('input[name="code"]')).not.toBeNull();
  });

  it('an address the server refuses shows its words and keeps the address form', async () => {
    const page = await pageOver(
      server({
        status: { status: 200, body: noAddress },
        enrollEmail: { status: 400, body: { message: 'not an email address' } },
      }),
      { pending: 'mfa' },
    );
    page.component.codeEmail = 'nova';
    await page.component.enrollEmail();
    await page.settle();
    expect(messageOf(page)).toBe('not an email address');
    expect(page.element.querySelector('input[name="codeEmail"]')).not.toBeNull();
  });

  async function enterCode(page: Page, code: string, remember = false): Promise<void> {
    page.component.signInCode = code;
    page.component.rememberDevice = remember;
    await page.component.verifyCode();
    await page.settle();
  }

  it('enters the code after reading the list again, with the box as checked, checks the session and sends the browser to the address the sign-in returns to', async () => {
    const page = await pageOver(server({ status: { status: 200, body: standing } }), { pending: 'mfa' });
    await enterCode(page, '123456', true);
    expect(sent(page.transport).slice(2, 5)).toEqual([
      'GET /console/api/user/methods',
      'POST /console/api/user/pending/code/verify',
      'GET /console/api/user/session',
    ]);
    expect(page.transport.requests[3].body).toEqual({ code: '123456', rememberDevice: true });
    // The address the status names is loaded by the browser, never routed to: the server named it.
    expect(page.left).toEqual(['/console/missions']);
    expect(page.signedIn).toEqual([]);
    expect(page.component.pending()).toBeUndefined();
    expect(page.component.signInCode).toBe('');
    expect(page.component.rememberDevice).toBe(false);
  });

  it('posts the box unchecked as false', async () => {
    const page = await pageOver(server({ status: { status: 200, body: standing } }), { pending: 'mfa' });
    await enterCode(page, '123456');
    expect(page.transport.requests[3].body).toEqual({ code: '123456', rememberDevice: false });
  });

  it('draws "Remember this browser" while the step offers it', async () => {
    const page = await pageOver(server({ status: { status: 200, body: standing } }), { pending: 'mfa' });
    expect(page.element.querySelector('.impulse-login-remember')?.textContent?.trim()).toBe('Remember this browser');
  });

  it('draws no "Remember this browser" where the step does not offer it, and posts false whatever the box held', async () => {
    const page = await pageOver(server({ status: { status: 200, body: standingNotRemembered } }), { pending: 'mfa' });
    expect(page.element.querySelector('input[name="code"]')).not.toBeNull();
    expect(page.element.querySelector('.impulse-login-remember')).toBeNull();
    await enterCode(page, '123456', true);
    expect(page.transport.requests[3].body).toEqual({ code: '123456', rememberDevice: false });
  });

  it('keeps the offer of the step it had when a new code is sent', async () => {
    const page = await pageOver(server({ status: { status: 200, body: standingNotRemembered } }), { pending: 'mfa' });
    await page.component.sendCode();
    await page.settle();
    expect(page.component.pending()?.emailCode?.rememberOffered).toBe(false);
    expect(page.element.querySelector('.impulse-login-remember')).toBeNull();
  });

  const wrongCodes: { name: string; answer: TransportResponse; want: string }[] = [
    {
      name: 'a wrong code shows its sentence and keeps the form',
      answer: { status: 401, body: { message: 'the code is not the one sent', code: 'invalid_code' } },
      want: DEFAULT_LOGIN_MESSAGES['invalid_code'],
    },
    {
      name: 'a code entered while none stands says to ask for a new one and keeps the form',
      answer: { status: 401, body: { message: 'no sign-in code stands', code: 'code_expired' } },
      want: DEFAULT_LOGIN_MESSAGES['code_expired'],
    },
    {
      name: 'a locked attempt shows the sentence with the wait and keeps the form',
      answer: {
        status: 429,
        body: { message: 'Too many sign-in attempts', code: 'too_many_attempts', retryAfter: 90 },
        headers: { 'retry-after': '90' },
      },
      want: `${DEFAULT_LOGIN_MESSAGES['too_many_attempts']} Try again in 2 minutes.`,
    },
  ];
  for (const tt of wrongCodes) {
    it(tt.name, async () => {
      const page = await pageOver(server({ status: { status: 200, body: standing }, verifyCode: tt.answer }), {
        pending: 'mfa',
      });
      await enterCode(page, '000000');
      expect(messageOf(page)).toBe(tt.want);
      expect(page.component.pending()?.emailCode).toEqual(mailed);
      expect(page.element.querySelector('input[name="code"]')).not.toBeNull();
      expect(page.signedIn).toEqual([]);
    });
  }

  const endings: { name: string; answer: TransportResponse; want: string }[] = [
    {
      name: 'an expired sign-in returns to the list with its sentence',
      answer: { status: 401, body: { message: 'the pending sign-in has expired', code: 'pending_expired' } },
      want: DEFAULT_LOGIN_MESSAGES['pending_expired'],
    },
    {
      name: "a sign-in that does not wait for the code returns to the list with the server's words",
      answer: {
        status: 409,
        body: { message: 'the pending sign-in waits for a password confirmation, not a second factor' },
      },
      want: 'the pending sign-in waits for a password confirmation, not a second factor',
    },
  ];
  for (const tt of endings) {
    it(tt.name, async () => {
      const page = await pageOver(server({ status: { status: 200, body: standing }, verifyCode: tt.answer }), {
        pending: 'mfa',
      });
      await enterCode(page, '123456');
      expect(messageOf(page)).toBe(tt.want);
      expect(page.component.pending()).toBeUndefined();
      expect(page.element.querySelector('input[name="username"]')).not.toBeNull();
    });
  }

  it('sends a new code on request, replacing the one standing, and clears the code typed', async () => {
    const page = await pageOver(server({ status: { status: 200, body: standing } }), { pending: 'mfa' });
    page.component.signInCode = '12';
    await page.component.sendCode();
    await page.settle();
    expect(sent(page.transport).slice(2)).toEqual([
      'GET /console/api/user/methods',
      'POST /console/api/user/pending/code',
    ]);
    expect(page.component.signInCode).toBe('');
    expect(page.component.pending()?.emailCode).toEqual(mailed);
    expect(page.element.querySelector('input[name="code"]')).not.toBeNull();
  });

  it('cancels the step through the cancel route, returns to the list and says so', async () => {
    const page = await pageOver(server({ status: { status: 200, body: standing } }), { pending: 'mfa' });
    page.component.signInCode = '12';
    page.component.rememberDevice = true;
    await page.component.cancel();
    await page.settle();
    expect(sent(page.transport).slice(2)).toEqual([
      'GET /console/api/user/methods',
      'POST /console/api/user/pending/cancel',
    ]);
    expect(page.component.pending()).toBeUndefined();
    expect(page.canceled).toBe(1);
    expect(page.component.signInCode).toBe('');
    expect(page.component.rememberDevice).toBe(false);
    expect(page.element.querySelector('input[name="username"]')).not.toBeNull();
  });

  /** What the sign-in form's boxes show: the username, then the password. */
  const formOf = (page: Page): (string | undefined)[] =>
    ['username', 'password'].map(
      (name) => page.element.querySelector<HTMLInputElement>(`input[name="${name}"]`)?.value,
    );

  /** Signs in with the password as far as the code step, which the server holds the sign-in for. */
  async function heldForCode(answers: Parameters<typeof server>[0] = {}): Promise<Page> {
    const page = await pageOver(
      server({
        login: { status: 200, body: { mfaIsRequired: true } },
        status: { status: 200, body: standing },
        ...answers,
      }),
    );
    page.component.username = 'nova';
    page.component.password = 'lodestar';
    await page.component.login();
    await page.settle();
    expect(page.element.querySelector('input[name="code"]')).not.toBeNull();

    return page;
  }

  it('holds the password no longer once the server took it and asked for the code', async () => {
    const page = await heldForCode();
    expect(page.component.password).toBe('');
  });

  it('canceled after a password sign-in, returns to an empty sign-in form', async () => {
    const page = await heldForCode();
    await page.component.cancel();
    await page.settle();
    expect(page.component.pending()).toBeUndefined();
    expect([page.component.username, page.component.password]).toEqual(['', '']);
    expect(formOf(page)).toEqual(['', '']);
  });

  for (const tt of endings) {
    it(`after a password sign-in, ${tt.name}, the sign-in form empty`, async () => {
      const page = await heldForCode({ verifyCode: tt.answer });
      await enterCode(page, '123456');
      expect(messageOf(page)).toBe(tt.want);
      expect(page.component.pending()).toBeUndefined();
      expect([page.component.username, page.component.password]).toEqual(['', '']);
      expect(formOf(page)).toEqual(['', '']);
    });
  }

  it('a code that cannot be sent because the sign-in ran out returns to an empty sign-in form', async () => {
    const page = await heldForCode({
      sendCode: { status: 401, body: { message: 'the pending sign-in has expired', code: 'pending_expired' } },
    });
    await page.component.sendCode();
    await page.settle();
    expect(messageOf(page)).toBe(DEFAULT_LOGIN_MESSAGES['pending_expired']);
    expect(page.component.pending()).toBeUndefined();
    expect([page.component.username, page.component.password]).toEqual(['', '']);
  });

  it('a step that is gone before the page can read it returns to the list with no username kept', async () => {
    const page = await pageOver(
      server({
        login: { status: 200, body: { mfaIsRequired: true } },
        status: { status: 401, body: { message: 'the pending sign-in has expired', code: 'pending_expired' } },
      }),
    );
    page.component.username = 'nova';
    page.component.password = 'lodestar';
    await page.component.login();
    await page.settle();
    expect(messageOf(page)).toBe(DEFAULT_LOGIN_MESSAGES['pending_expired']);
    expect([page.component.username, page.component.password]).toEqual(['', '']);
  });
});

describe('LoginMethodsComponent changes a password when an administrator required a new one', () => {
  async function signIn(page: Page): Promise<void> {
    page.component.username = 'overseer';
    page.component.password = 'lodestar';
    await page.component.login();
    await page.settle();
  }

  /** Types the two passwords, waits for the server's word on the new one, and posts the form. */
  async function change(page: Page, oldPassword: string, newPassword: string): Promise<void> {
    await typeInto(page, 'oldPassword', oldPassword);
    await typeInto(page, 'newPassword', newPassword);
    await page.settle();
    await page.component.changePassword();
    await page.settle();
  }

  const fieldsOf = (page: Page): string[] =>
    Array.from(page.element.querySelectorAll<HTMLInputElement>('input')).map((input) => input.name);

  it("a sign-in whose session must change its password renders the change form in the list's place, loads nothing and emits nothing", async () => {
    const page = await pageOver(server({ passwordChangeRequired: true }));
    TestBed.inject(AuthService).redirectUrl.set('/missions/m-7');
    await signIn(page);
    expect(page.signedIn).toEqual([]);
    expect(page.component.changing()).toBe(true);
    expect(fieldsOf(page)).toEqual(['oldPassword', 'newPassword']);
    expect(buttonsOf(page)).toEqual([]);
    // The sentence says what happened: an administrator asked for a new password, and
    // nobody but the person ever set one.
    expect(page.element.querySelector('.impulse-login-change-note')?.textContent?.trim()).toBe(
      'An administrator asked you to choose a new password. Choose one to continue.',
    );
    expect(sent(page.transport)).not.toContain('GET /console/api/permission-digest');
    expect(TestBed.inject(AuthService).authenticated()).toBe(true);
    expect(page.component.password).toBe('');
  });

  it('a change the server accepts reads the list again, posts to the change path, checks the session and emits the page recorded at the sign-in', async () => {
    const page = await pageOver(server({ passwordChangeRequired: true }));
    TestBed.inject(AuthService).redirectUrl.set('/missions/m-7');
    await signIn(page);
    const before = sent(page.transport).length;
    await change(page, 'lodestar', 'anvil-run-9');
    const requests = sent(page.transport).slice(before);
    expect(requests.slice(0, 3)).toEqual([
      `POST ${strengthPath}`,
      'GET /console/api/user/methods',
      `POST ${changePath}`,
    ]);
    expect(page.transport.requests[before + 2].body).toEqual({ oldPassword: 'lodestar', newPassword: 'anvil-run-9' });
    expect(requests.slice(3)).toContain('GET /console/api/user/session');
    expect(requests.slice(3)).toContain('GET /console/api/permission-digest');
    expect(page.signedIn).toEqual(['/missions/m-7']);
    expect(page.component.changing()).toBe(false);
    expect(page.component.oldPassword).toBe('');
    expect(page.component.newPassword).toBe('');
    expect(messageOf(page)).toBeNull();
  });

  const refusals: { name: string; answer: TransportResponse; want: string }[] = [
    {
      name: "a refusal without a code shows the server's words",
      answer: { status: 400, body: { message: 'The new password must differ from the current one' } },
      want: 'The new password must differ from the current one',
    },
    {
      name: 'a refusal with a code the application holds a sentence for shows that sentence',
      answer: { status: 401, body: { message: 'User disabled', code: 'user_disabled' } },
      want: DEFAULT_LOGIN_MESSAGES['user_disabled'],
    },
  ];
  for (const tt of refusals) {
    it(tt.name, async () => {
      const page = await pageOver(server({ passwordChangeRequired: true, change: tt.answer }));
      await signIn(page);
      await change(page, 'wrong', 'anvil-run-9');
      expect(messageOf(page)).toBe(tt.want);
      expect(page.component.changing()).toBe(true);
      expect(page.signedIn).toEqual([]);
    });
  }

  it('canceling the change ends the session, shows the list again and emits canceled', async () => {
    const page = await pageOver(server({ passwordChangeRequired: true }));
    await signIn(page);
    await page.component.cancelChange();
    await page.settle();
    expect(sent(page.transport)).toContain('DELETE /console/api/user/session');
    expect(page.component.changing()).toBe(false);
    expect(fieldsOf(page)).toEqual(['username', 'password']);
    expect(buttonsOf(page)).toEqual(['Sign in with Google']);
    expect(page.canceled).toBe(1);
    expect(TestBed.inject(AuthService).authenticated()).toBe(false);
  });
});

describe('LoginMethodsComponent renders the password form for a username that is the address', () => {
  it('asks for the email address, as an email field, and otherwise for a username', async () => {
    const page = await pageOver(server({ methods: { ...consoleList, usernameIsEmail: true } }));
    const field = page.element.querySelector<HTMLInputElement>('input[name="username"]');
    expect(field?.type).toBe('email');
    expect(Array.from(page.element.querySelectorAll('mat-label')).map((label) => label.textContent?.trim())).toEqual([
      'Email address',
      'Password',
    ]);
    TestBed.resetTestingModule();
    const plain = await pageOver(server());
    expect(plain.element.querySelector<HTMLInputElement>('input[name="username"]')?.type).toBe('text');
  });
});

describe('LoginMethodsComponent opens an invitation', () => {
  const noteOf = (page: Page): string | null =>
    page.element.querySelector('.impulse-login-invitation-note')?.textContent?.trim() ?? null;
  const titleOf = (page: Page): string | null =>
    page.element.querySelector('.impulse-login-invitation-title')?.textContent?.trim() ?? null;

  it('entered with #invitation=, posts the token after the list and keeps the invitation over the list, checking for a session', async () => {
    const page = await pageOver(server({ methods: mailingList }), { invitation: 'tok-1' });
    expect(sent(page.transport)).toEqual([
      'GET /console/api/user/methods',
      'GET /console/api/user/methods',
      `POST ${invitationRoutes.open}`,
      'GET /console/api/user/session',
    ]);
    expect(page.transport.requests[2].body).toEqual({ token: 'tok-1' });
    expect(page.component.invitation()).toEqual(invited);
    expect(titleOf(page)).toBe("You're invited to Anvil");
    expect(noteOf(page)).toBe('The invitation is for ensign@fleet.example.');
    // No account holds the address: the password form stays behind its button.
    expect(page.element.querySelector('input[name="username"]')).toBeNull();
    // The invitation names the account: the button continues as it, and no "Use a different account" is offered.
    expect(buttonsOf(page)).toEqual(['Continue with Google as ensign@fleet.example']);
    expect(page.element.querySelector('.impulse-login-different-account')).toBeNull();
    expect(page.element.querySelector('.impulse-login-create-account')).not.toBeNull();
    expect(page.element.querySelector('.impulse-login-accept')).toBeNull();
    // The open sign-up's own step steps aside while an invitation stands.
    expect(page.element.querySelector('.impulse-login-sign-up')).toBeNull();
  });

  it('offers the account last, under the password form and the redirect buttons, where the open sign-up stands without an invitation', async () => {
    const stranger = await pageOver(server({ methods: mailingList }), { invitation: 'tok-1' });
    expect(orderOf(stranger)).toEqual([
      'impulse-login-redirect',
      'impulse-login-create-account',
      'impulse-login-existing-account',
    ]);
    // The password form, once the person says they have an account, stands over both.
    stranger.component.signInWithExistingAccount();
    await stranger.settle();
    expect(orderOf(stranger)).toEqual([
      'impulse-login-submit',
      'impulse-login-redirect',
      'impulse-login-create-account',
    ]);
    TestBed.resetTestingModule();
    const signedIn = await pageOver(
      server({
        methods: mailingList,
        invitationOpen: { status: 200, body: invitedHolder },
        arrivesSignedIn: true,
        sessionEmail: 'ensign@fleet.example',
      }),
      { invitation: 'tok-1' },
    );
    expect(orderOf(signedIn)).toEqual(['impulse-login-accept', 'impulse-login-submit', 'impulse-login-redirect']);
    TestBed.resetTestingModule();
    const open = await pageOver(server({ methods: mailingList }));
    expect(orderOf(open)).toEqual([
      'impulse-login-submit',
      'impulse-login-redirect',
      'impulse-login-different-account',
      'impulse-login-sign-up',
    ]);
  });

  it('names the tenant by the name the server gives and never by its id: a tenant it names none for is no tenant on the screen', async () => {
    const page = await pageOver(
      server({ methods: mailingList, invitationOpen: { status: 200, body: { ...invited, tenantName: '' } } }),
      { invitation: 'tok-1' },
    );
    expect(titleOf(page)).toBe("You're invited");
    expect(page.element.textContent).not.toContain(invited.tenantId);
  });

  it('words a global invitation without a tenant, and one without a password method without the account', async () => {
    const page = await pageOver(
      server({
        methods: { ...mailingList, invitation: { open: invitationRoutes.open, accept: invitationRoutes.accept } },
        invitationOpen: { status: 200, body: { ...invited, tenantId: '', tenantName: '', signUp: false } },
      }),
      { invitation: 'tok-1' },
    );
    expect(titleOf(page)).toBe("You're invited");
    expect(noteOf(page)).toBe('The invitation is for ensign@fleet.example.');
    expect(page.element.querySelector('.impulse-login-create-account')).toBeNull();
  });

  it("a dead link shows the server's words and the list alone", async () => {
    const page = await pageOver(server({ methods: mailingList, invitationOpen: dead }), { invitation: 'tok-dead' });
    expect(page.component.invitation()).toBeUndefined();
    expect(messageOf(page)).toBe(dead.body.message);
    expect(page.element.querySelector('input[name="username"]')).not.toBeNull();
    expect(sent(page.transport)).not.toContain('GET /console/api/user/session');
  });

  it('a password sign-in accepts it: the session is checked, the page emitted, and the note gone', async () => {
    const page = await pageOver(server({ methods: mailingList }), { invitation: 'tok-1' }, { home: '/dashboard' });
    page.component.username = 'ensign';
    page.component.password = 'orbit-and-anchor';
    await page.component.login();
    await page.settle();
    expect(page.signedIn).toEqual(['/dashboard']);
    expect(page.component.invitation()).toBeUndefined();
  });

  it('a person found signed in as the account that holds the invited address is offered to accept it as they are; the acceptance posts, checks the session and emits the page', async () => {
    const page = await pageOver(
      server({ methods: mailingList, arrivesSignedIn: true, sessionEmail: invited.email }),
      { invitation: 'tok-1' },
      { home: '/dashboard' },
    );
    expect(page.component.signedInAs()).toBe('overseer');
    const accept = page.element.querySelector<HTMLButtonElement>('.impulse-login-accept');
    expect(accept?.textContent?.trim()).toBe('Accept as overseer');
    page.transport.requests.length = 0;
    await page.component.accept();
    await page.settle();
    expect(sent(page.transport).slice(0, 3)).toEqual([
      'GET /console/api/user/methods',
      `POST ${invitationRoutes.accept}`,
      'GET /console/api/user/session',
    ]);
    expect(page.signedIn).toEqual(['/dashboard']);
    expect(page.component.invitation()).toBeUndefined();
  });

  it('an acceptance the server refuses, the invitation gone, shows its words and drops the note', async () => {
    const page = await pageOver(
      server({
        methods: mailingList,
        arrivesSignedIn: true,
        sessionEmail: invited.email,
        invitationAccept: { status: 404, body: { message: 'the browser carries no live invitation' } },
      }),
      { invitation: 'tok-1' },
    );
    await page.component.accept();
    await page.settle();
    expect(messageOf(page)).toBe('the browser carries no live invitation');
    expect(page.component.invitation()).toBeUndefined();
    expect(page.signedIn).toEqual([]);
  });

  it('offers the acceptance to a signed-in account that holds the invited address confirmed, in any letter case, and to none that holds no address or has not confirmed it', async () => {
    const holder = await pageOver(
      server({ methods: mailingList, arrivesSignedIn: true, sessionEmail: 'Ensign@Fleet.example' }),
      { invitation: 'tok-1' },
    );
    expect(holder.component.acceptOffered()).toBe(true);
    expect(holder.element.querySelector('.impulse-login-accept')?.textContent?.trim()).toBe('Accept as overseer');
    expect(holder.element.querySelector('.impulse-login-signed-in-other')).toBeNull();
    TestBed.resetTestingModule();
    const addressless = await pageOver(server({ methods: mailingList, arrivesSignedIn: true }), {
      invitation: 'tok-1',
    });
    // The link proves nothing of who holds it: an account with no address accepts by the code, not by a click.
    expect(addressless.component.acceptOffered()).toBe(false);
    expect(addressless.element.querySelector('.impulse-login-accept')).toBeNull();
    addressless.transport.requests.length = 0;
    await addressless.component.accept();
    expect(addressless.transport.requests).toEqual([]);
    TestBed.resetTestingModule();
    const unconfirmed = await pageOver(
      server({
        methods: mailingList,
        arrivesSignedIn: true,
        sessionEmail: invited.email,
        sessionEmailUnconfirmed: true,
        invitationOpen: { status: 200, body: { ...invited, methods: [], accountExists: true, hasPassword: true } },
      }),
      { invitation: 'tok-1' },
    );
    expect(unconfirmed.component.acceptOffered()).toBe(false);
    expect(unconfirmed.component.signedInUnproven()).toBe('unconfirmed');
    expect(unconfirmed.element.querySelector('.impulse-login-accept')).toBeNull();
    expect(unconfirmed.element.querySelector('.impulse-login-signed-in-other')?.textContent?.trim()).toBe(
      'You are signed in as overseer, and that account has not confirmed ensign@fleet.example yet. To accept this invitation, sign in again. A code will be sent to that address to confirm it is yours.',
    );
    // The account that holds the address signs in with a password: its form stands under the note.
    expect(unconfirmed.element.querySelector('input[name="username"]')).not.toBeNull();
    unconfirmed.transport.requests.length = 0;
    await unconfirmed.component.accept();
    expect(unconfirmed.transport.requests).toEqual([]);
  });

  it('tells a signed-in account that holds no address to sign in again for the code, over the password form, where a stranger would get the account form', async () => {
    const state = server({
      methods: mailingList,
      arrivesSignedIn: true,
      invitationOpen: { status: 200, body: { ...invited, methods: [], accountExists: false, hasPassword: false } },
      login: { status: 200, body: { mfaIsRequired: true } },
    });
    const page = await pageOver(state, { invitation: 'tok-1' }, { home: '/dashboard' });
    expect(page.component.signedInUnproven()).toBe('none');
    expect(page.component.account()).toBeUndefined();
    expect(page.element.querySelector('.impulse-login-accept')).toBeNull();
    expect(page.element.querySelector('.impulse-login-signed-in-other')?.textContent?.trim()).toBe(
      'You are signed in as overseer, and that account has no email address yet. To accept this invitation, sign in again. A code will be sent to ensign@fleet.example to confirm the address is yours.',
    );
    expect(page.element.querySelector('.impulse-login-password-note')?.textContent?.trim()).toBe(
      'Sign in with your password to accept it.',
    );
    expect(page.element.querySelector('input[name="username"]')).not.toBeNull();
    expect(buttonsOf(page)).toEqual([]);
    expect(page.element.querySelector('.impulse-login-create-account')).toBeNull();
    expect(page.element.querySelector('.impulse-login-existing-account')).toBeNull();
    // The sign-in is held for the code, which the server mails to the invited address.
    state.status = { status: 200, body: invitedCodeStep };
    page.transport.requests.length = 0;
    page.component.username = 'overseer';
    page.component.password = 'lodestar';
    await page.component.login();
    await page.settle();
    expect(sent(page.transport)).toContain('POST /console/api/user/pending/code');
    expect(page.element.querySelector('input[name="code"]')).not.toBeNull();
    expect(page.signedIn).toEqual([]);
    page.component.signInCode = '482913';
    await page.component.verifyCode();
    await page.settle();
    expect(page.signedIn).toEqual(['/dashboard']);
    expect(page.component.invitation()).toBeUndefined();
  });

  it('tells a signed-in account that holds another address whose the invitation is, offering the ways to sign in as it and no acceptance', async () => {
    const page = await pageOver(
      server({ methods: mailingList, arrivesSignedIn: true, sessionEmail: 'overseer@fleet.example' }),
      { invitation: 'tok-1' },
    );
    expect(page.component.acceptOffered()).toBe(false);
    expect(page.element.querySelector('.impulse-login-accept')).toBeNull();
    expect(page.element.querySelector('.impulse-login-signed-in-other')?.textContent?.trim()).toBe(
      'You are signed in as overseer. To accept this invitation, sign in as ensign@fleet.example.',
    );
    expect(buttonsOf(page)).toEqual(['Continue with Google as ensign@fleet.example']);
    page.transport.requests.length = 0;
    await page.component.accept();
    expect(page.transport.requests).toEqual([]);
  });

  it('an acceptance the server refuses for another address shows its sentence and keeps the invitation standing', async () => {
    const page = await pageOver(
      server({
        methods: mailingList,
        arrivesSignedIn: true,
        sessionEmail: invited.email,
        invitationAccept: {
          status: 403,
          body: { message: 'This invitation is for ensign@fleet.example. Sign in with that account.' },
        },
      }),
      { invitation: 'tok-1' },
    );
    await page.component.accept();
    await page.settle();
    expect(messageOf(page)).toBe('This invitation is for ensign@fleet.example. Sign in with that account.');
    expect(page.component.invitation()).toEqual(invited);
    expect(page.signedIn).toEqual([]);
  });

  it("an acceptance the server refuses because the account has not confirmed the address after all shows the server's own sentence, which says what to do, the invitation and the password form still standing", async () => {
    const sentence =
      "To accept this invitation, sign in again from the invitation's link. A code will be sent to ensign@fleet.example to confirm the address is yours.";
    const opened = { ...invited, methods: [], accountExists: true, hasPassword: true };
    const page = await pageOver(
      server({
        methods: mailingList,
        arrivesSignedIn: true,
        sessionEmail: invited.email,
        invitationOpen: { status: 200, body: opened },
        invitationAccept: { status: 403, body: { message: sentence, code: 'invitation_address' } },
      }),
      { invitation: 'tok-1' },
    );
    await page.component.accept();
    await page.settle();
    expect(messageOf(page)).toBe(sentence);
    expect(page.component.invitation()).toEqual(opened);
    expect(page.element.querySelector('input[name="username"]')).not.toBeNull();
    expect(page.signedIn).toEqual([]);
  });

  it('the account form takes a username and the password once, posts them to the sign-up route, and the code mailed to the invited address finishes it', async () => {
    const page = await pageOver(
      server({ methods: mailingList, status: { status: 200, body: invitedCodeStep } }),
      { invitation: 'tok-1' },
      { home: '/dashboard' },
    );
    page.component.openAccountForm();
    await page.settle();
    expect(page.component.account()).toEqual({
      source: 'invitation',
      email: 'ensign@fleet.example',
      name: '',
      usernameIsEmail: false,
    });
    expect(page.element.querySelector('input[name="accountUsername"]')).not.toBeNull();
    expect(page.element.querySelector('input[name="username"]')).toBeNull();
    expect(page.element.querySelector('.impulse-login-account-note')?.textContent?.trim()).toBe(
      'Choose a username and a password for your account. ensign@fleet.example is its email address.',
    );
    page.transport.requests.length = 0;
    await typeInto(page, 'accountUsername', 'ensign');
    await typeInto(page, 'newPassword', 'orbit-and-anchor');
    await page.settle();
    await page.component.createAccount();
    await page.settle();
    // The link alone makes nobody: the server holds the sign-up, and the page has the code mailed.
    expect(sent(page.transport)).toEqual([
      `POST ${strengthPath}`,
      'GET /console/api/user/methods',
      `POST ${invitationRoutes.signUp}`,
      'GET /console/api/user/pending',
      'GET /console/api/user/methods',
      'POST /console/api/user/pending/code',
    ]);
    expect(page.transport.requests[2].body).toEqual({ password: 'orbit-and-anchor', username: 'ensign' });
    expect(page.signedIn).toEqual([]);
    // The server took the password: the page holds it no longer.
    expect(page.component.accountPassword).toBe('');
    expect(page.element.querySelector('impulse-new-password')).toBeNull();
    expect(page.element.querySelector('.impulse-login-pending-note')?.textContent?.trim()).toBe(
      'We sent a sign-in code to n•••@fleet.example. Enter it to finish signing in.',
    );
    expect(page.element.querySelector('input[name="code"]')).not.toBeNull();
    page.transport.requests.length = 0;
    page.component.signInCode = '482913';
    await page.component.verifyCode();
    await page.settle();
    expect(sent(page.transport).slice(0, 3)).toEqual([
      'GET /console/api/user/methods',
      'POST /console/api/user/pending/code/verify',
      'GET /console/api/user/session',
    ]);
    expect(page.signedIn).toEqual(['/dashboard']);
    expect(page.component.account()).toBeUndefined();
    expect(page.component.invitation()).toBeUndefined();
  });

  it('a sign-up canceled at the code step returns to the account form, its passwords emptied and the invitation standing', async () => {
    const page = await pageOver(server({ methods: mailingList, status: { status: 200, body: invitedCodeStep } }), {
      invitation: 'tok-1',
    });
    page.component.openAccountForm();
    await typeInto(page, 'accountUsername', 'ensign');
    await typeInto(page, 'newPassword', 'orbit-and-anchor');
    await page.settle();
    await page.component.createAccount();
    await page.settle();
    expect(page.element.querySelector('input[name="code"]')).not.toBeNull();
    await page.component.cancel();
    await page.settle();
    expect(page.component.pending()).toBeUndefined();
    expect(page.component.invitation()).toEqual(invited);
    expect(page.element.querySelector('impulse-new-password')).not.toBeNull();
    expect(page.component.accountPassword).toBe('');
    expect(page.signedIn).toEqual([]);
  });

  it('a sign-up the server answers with a session is followed as any sign-in', async () => {
    const page = await pageOver(
      server({ methods: mailingList, invitationSignUp: { status: 200, body: { mfaIsRequired: false } } }),
      { invitation: 'tok-1' },
      { home: '/dashboard' },
    );
    page.component.openAccountForm();
    await typeInto(page, 'accountUsername', 'ensign');
    await typeInto(page, 'newPassword', 'orbit-and-anchor');
    await page.settle();
    await page.component.createAccount();
    await page.settle();
    expect(page.signedIn).toEqual(['/dashboard']);
    expect(page.component.account()).toBeUndefined();
    expect(page.component.accountPassword).toBe('');
  });

  it('the account form asks for no username where the username is the address, and posts none', async () => {
    const page = await pageOver(
      server({ methods: mailingList, invitationOpen: { status: 200, body: { ...invited, usernameIsEmail: true } } }),
      { invitation: 'tok-1' },
    );
    page.component.openAccountForm();
    await page.settle();
    expect(page.element.querySelector('input[name="accountUsername"]')).toBeNull();
    expect(page.element.querySelector('.impulse-login-account-note')?.textContent?.trim()).toBe(
      'Choose a password for your account. You will sign in as ensign@fleet.example.',
    );
    page.transport.requests.length = 0;
    await typeInto(page, 'newPassword', 'orbit-and-anchor');
    await page.settle();
    await page.component.createAccount();
    expect(sent(page.transport).slice(0, 3)).toEqual([
      `POST ${strengthPath}`,
      'GET /console/api/user/methods',
      `POST ${invitationRoutes.signUp}`,
    ]);
    expect(page.transport.requests[2].body).toEqual({ password: 'orbit-and-anchor' });
  });

  it('a taken name is shown on the form, the password the server called strong enough still in it; a gone invitation returns to the list', async () => {
    const state = server({ methods: mailingList });
    const page = await pageOver(state, { invitation: 'tok-1' });
    page.component.openAccountForm();
    await typeInto(page, 'newPassword', 'orbit-and-anchor');
    await page.settle();
    expect(page.component.strongEnough()).toBe(true);

    state.invitationSignUp = { status: 409, body: { message: 'the username is taken' } };
    await page.component.createAccount();
    await page.settle();
    expect(messageOf(page)).toBe('the username is taken');
    expect(page.component.account()).not.toBeUndefined();

    state.invitationSignUp = { status: 404, body: { message: 'the browser carries no live invitation' } };
    await page.component.createAccount();
    await page.settle();
    expect(messageOf(page)).toBe('the browser carries no live invitation');
    expect(page.component.account()).toBeUndefined();
    expect(page.component.invitation()).toBeUndefined();
    expect(page.element.querySelector('input[name="username"]')).not.toBeNull();
  });

  it('canceling the account form shows the list with the invitation still standing, and emits canceled', async () => {
    const page = await pageOver(server({ methods: mailingList }), { invitation: 'tok-1' });
    page.component.openAccountForm();
    page.component.cancelAccount();
    await page.settle();
    expect(page.component.account()).toBeUndefined();
    expect(page.component.invitation()).toEqual(invited);
    expect(page.canceled).toBe(1);
  });

  it('where the server says no account holds the address and no directory admits it, opens the account form by itself, without a Cancel', async () => {
    const page = await pageOver(
      server({
        methods: mailingList,
        invitationOpen: { status: 200, body: { ...invited, methods: [], accountExists: false, hasPassword: false } },
        status: { status: 200, body: invitedCodeStep },
      }),
      { invitation: 'tok-1' },
      { home: '/dashboard' },
    );
    expect(page.component.invitation()).toEqual({ ...invited, methods: [], accountExists: false, hasPassword: false });
    expect(page.component.invitationPaths()).toEqual({
      redirects: [],
      password: false,
      create: true,
      existing: true,
    });
    expect(page.component.account()).toEqual({
      source: 'invitation',
      email: invited.email,
      name: '',
      usernameIsEmail: false,
    });
    expect(titleOf(page)).toBe("You're invited to Anvil");
    expect(page.element.querySelector('input[name="accountUsername"]')).not.toBeNull();
    expect(page.element.querySelector('.impulse-login-cancel')).toBeNull();
    page.transport.requests.length = 0;
    await typeInto(page, 'accountUsername', 'ensign');
    await typeInto(page, 'newPassword', 'orbit-and-anchor');
    await page.settle();
    await page.component.createAccount();
    await page.settle();
    page.component.signInCode = '482913';
    await page.component.verifyCode();
    await page.settle();
    expect(page.signedIn).toEqual(['/dashboard']);
    expect(page.component.accountOpenedItself()).toBe(false);
  });

  it('where people choose their username and no account holds the address, also offers the password form to a person who already has an account, behind a button, and that sign-in is held for the code', async () => {
    const state = server({
      methods: mailingList,
      invitationOpen: { status: 200, body: { ...invited, methods: [], accountExists: false, hasPassword: false } },
      login: { status: 200, body: { mfaIsRequired: true } },
      status: { status: 404, body: { message: 'no pending sign-in' } },
    });
    const page = await pageOver(state, { invitation: 'tok-1' }, { home: '/dashboard' });
    // The account form opened by itself, and the way to an account the person already has stands under it.
    expect(page.component.account()).not.toBeUndefined();
    const existing = page.element.querySelector<HTMLButtonElement>('.impulse-login-existing-account');
    expect(existing?.textContent?.trim()).toBe('Sign in with an account you already have');
    existing?.click();
    await page.settle();
    expect(page.component.account()).toBeUndefined();
    expect(page.component.invitationPaths()).toEqual({
      redirects: [],
      password: true,
      create: true,
      existing: false,
    });
    expect(page.element.querySelector('.impulse-login-password-note')?.textContent?.trim()).toBe(
      'Sign in with your password to accept it. A code will be sent to ensign@fleet.example to confirm the address is yours.',
    );
    expect(page.element.querySelector('input[name="username"]')).not.toBeNull();
    // The account form is still a button away, and choosing it puts the password form back behind its own.
    expect(orderOf(page)).toEqual(['impulse-login-submit', 'impulse-login-create-account']);
    state.status = { status: 200, body: invitedCodeStep };
    page.component.username = 'ensign';
    page.component.password = 'lodestar';
    await page.component.login();
    await page.settle();
    expect(sent(page.transport)).toContain('POST /console/api/user/pending/code');
    expect(page.element.querySelector('input[name="code"]')).not.toBeNull();
    page.component.signInCode = '482913';
    await page.component.verifyCode();
    await page.settle();
    expect(page.signedIn).toEqual(['/dashboard']);
  });

  it('choosing the account form again puts the password form back behind its button', async () => {
    const page = await pageOver(
      server({
        methods: mailingList,
        invitationOpen: { status: 200, body: { ...invited, methods: [], accountExists: false, hasPassword: false } },
      }),
      { invitation: 'tok-1' },
    );
    page.component.signInWithExistingAccount();
    await page.settle();
    expect(page.element.querySelector('input[name="username"]')).not.toBeNull();
    page.element.querySelector<HTMLButtonElement>('.impulse-login-create-account')?.click();
    await page.settle();
    expect(page.component.account()).not.toBeUndefined();
    expect(page.component.signingInExisting()).toBe(false);
    page.component.cancelAccount();
    await page.settle();
    expect(page.element.querySelector('input[name="username"]')).toBeNull();
    expect(orderOf(page)).toEqual(['impulse-login-create-account', 'impulse-login-existing-account']);
  });

  it('offers no account the person already has where the username is the address, or where an account holds the invited address', async () => {
    const addressed = await pageOver(
      server({
        methods: mailingList,
        invitationOpen: {
          status: 200,
          body: { ...invited, usernameIsEmail: true, methods: [], accountExists: false, hasPassword: false },
        },
      }),
      { invitation: 'tok-1' },
    );
    expect(addressed.component.invitationPaths()?.existing).toBe(false);
    expect(addressed.element.querySelector('.impulse-login-existing-account')).toBeNull();
    TestBed.resetTestingModule();
    const held = await pageOver(
      server({
        methods: mailingList,
        invitationOpen: { status: 200, body: { ...invited, methods: [], accountExists: true, hasPassword: true } },
      }),
      { invitation: 'tok-1' },
    );
    expect(held.component.invitationPaths()?.existing).toBe(false);
    expect(held.element.querySelector('.impulse-login-existing-account')).toBeNull();
  });

  it('where no account holds the address and a directory admits it, offers "Continue with … as …", naming the account to the provider, and under it the account with a password, which a new person may choose instead', async () => {
    const page = await pageOver(
      server({
        methods: { ...mailingList, methods: [password, google, fleetGoogle] },
        invitationOpen: {
          status: 200,
          body: { ...invited, methods: ['google-one'], accountExists: false, hasPassword: false },
        },
      }),
      { invitation: 'tok-1' },
      { home: '/dashboard' },
    );
    expect(buttonsOf(page)).toEqual(['Continue with Fleet Google as ensign@fleet.example']);
    // No account holds the address: no password is asked for until the person says they already have
    // an account, which people who choose their username may, under the account with a password.
    expect(page.element.querySelector('input[name="username"]')).toBeNull();
    expect(orderOf(page)).toEqual([
      'impulse-login-redirect',
      'impulse-login-create-account',
      'impulse-login-existing-account',
    ]);
    expect(page.element.querySelector('.impulse-login-create-account')?.textContent?.trim()).toBe(
      'Create an account with a password',
    );
    expect(page.element.querySelector('.impulse-login-different-account')).toBeNull();
    // The form does not open by itself while another way stands.
    expect(page.component.account()).toBeUndefined();
    page.component.signInThrough(fleetGoogle);
    expect(page.left).toEqual([
      `/console/api/user/google-one/login?returnUrl=${encodeURIComponent('/dashboard')}&login_hint=${encodeURIComponent('ensign@fleet.example')}`,
    ]);
  });

  it('the account with a password, chosen beside a directory, opens the account form with a Cancel and creates the account from the invitation', async () => {
    const page = await pageOver(
      server({
        methods: { ...mailingList, methods: [password, google, fleetGoogle] },
        invitationOpen: {
          status: 200,
          body: { ...invited, methods: ['google-one'], accountExists: false, hasPassword: false },
        },
        status: { status: 200, body: invitedCodeStep },
      }),
      { invitation: 'tok-1' },
      { home: '/dashboard' },
    );
    page.element.querySelector<HTMLButtonElement>('.impulse-login-create-account')?.click();
    await page.settle();
    expect(page.component.account()).toEqual({
      source: 'invitation',
      email: 'ensign@fleet.example',
      name: '',
      usernameIsEmail: false,
    });
    expect(page.component.accountOpenedItself()).toBe(false);
    expect(page.element.querySelector('.impulse-login-cancel')).not.toBeNull();
    page.transport.requests.length = 0;
    await typeInto(page, 'accountUsername', 'ensign');
    await typeInto(page, 'newPassword', 'orbit-and-anchor');
    await page.settle();
    await page.component.createAccount();
    await page.settle();
    const created = page.transport.requests.find((r) => r.url === invitationRoutes.signUp);
    expect(created?.body).toEqual({ username: 'ensign', password: 'orbit-and-anchor' });
    expect(page.signedIn).toEqual([]);
    page.component.signInCode = '482913';
    await page.component.verifyCode();
    await page.settle();
    expect(page.signedIn).toEqual(['/dashboard']);
  });

  it('a person found signed in as another account is not offered a new account: the invitation says whose it is', async () => {
    const page = await pageOver(
      server({
        methods: { ...mailingList, methods: [password, google, fleetGoogle] },
        arrivesSignedIn: true,
        sessionEmail: 'overseer@fleet.example',
        invitationOpen: {
          status: 200,
          body: { ...invited, methods: ['google-one'], accountExists: false, hasPassword: false },
        },
      }),
      { invitation: 'tok-1' },
    );
    expect(page.component.signedInAs()).toBe('overseer');
    expect(page.element.querySelector('.impulse-login-create-account')).toBeNull();
    expect(page.component.account()).toBeUndefined();
  });

  it('where an account with a password holds the address, offers the password form, saying so, beside the directory button', async () => {
    const page = await pageOver(
      server({
        methods: { ...mailingList, methods: [password, google, fleetGoogle] },
        invitationOpen: {
          status: 200,
          body: { ...invited, methods: ['google-one'], accountExists: true, hasPassword: true },
        },
      }),
      { invitation: 'tok-1' },
    );
    expect(page.element.querySelector('input[name="username"]')).not.toBeNull();
    expect(page.element.querySelector('.impulse-login-password-note')?.textContent?.trim()).toBe(
      'Sign in with your password to accept it.',
    );
    expect(buttonsOf(page)).toEqual(['Continue with Fleet Google as ensign@fleet.example']);
    expect(page.element.querySelector('.impulse-login-create-account')).toBeNull();
    expect(page.component.account()).toBeUndefined();
  });

  it('where the account that holds the address has no password, offers the directory button alone', async () => {
    const page = await pageOver(
      server({
        methods: { ...mailingList, methods: [password, google, fleetGoogle] },
        invitationOpen: {
          status: 200,
          body: { ...invited, methods: ['google-one'], accountExists: true, hasPassword: false },
        },
      }),
      { invitation: 'tok-1' },
    );
    expect(page.element.querySelector('input[name="username"]')).toBeNull();
    expect(page.element.querySelector('.impulse-login-password-note')).toBeNull();
    expect(buttonsOf(page)).toEqual(['Continue with Fleet Google as ensign@fleet.example']);
    expect(page.element.querySelector('.impulse-login-create-account')).toBeNull();
  });

  it('a person found signed in as the account that holds the address is offered the acceptance, and the password form of that account under it', async () => {
    const page = await pageOver(
      server({
        methods: mailingList,
        arrivesSignedIn: true,
        sessionEmail: invited.email,
        invitationOpen: { status: 200, body: { ...invited, methods: [], accountExists: true, hasPassword: true } },
      }),
      { invitation: 'tok-1' },
    );
    expect(page.component.account()).toBeUndefined();
    expect(page.element.querySelector('.impulse-login-accept')?.textContent?.trim()).toBe('Accept as overseer');
    expect(page.element.querySelector('input[name="username"]')).not.toBeNull();
    expect(buttonsOf(page)).toEqual([]);
    expect(page.element.querySelector('.impulse-login-create-account')).toBeNull();
    expect(page.element.querySelector('.impulse-login-existing-account')).toBeNull();
  });
});

describe('LoginMethodsComponent opens an invitation that makes a tenant', () => {
  const noteOf = (page: Page): string | null =>
    page.element.querySelector('.impulse-login-invitation-note')?.textContent?.trim() ?? null;
  const titleOf = (page: Page): string | null =>
    page.element.querySelector('.impulse-login-invitation-title')?.textContent?.trim() ?? null;
  /** What opening the invitation answers: no tenant exists yet, and the name is the one it will have. */
  const founding = {
    email: 'founder@dawn.example',
    name: '',
    tenantId: '',
    tenantName: 'Dawn',
    newTenant: true,
    directoryOnly: false,
    expiresAt: '2026-10-30T12:00:00Z',
    signUp: true,
    usernameIsEmail: false,
  };
  /** The same invitation, for a tenant entered through its directory only: the server offers no account with a password. */
  const closed = { ...founding, directoryOnly: true, signUp: false };
  const organizationSentence =
    "To accept it, sign in with your organization's account, not with a password or a personal account.";

  it("shows the tenant's name as what the person is invited to set up, and the invited address, before the sign-in", async () => {
    const page = await pageOver(
      server({
        methods: mailingList,
        invitationOpen: { status: 200, body: { ...founding, methods: [], accountExists: false, hasPassword: false } },
      }),
      { invitation: 'tok-1' },
    );
    expect(page.component.invitation()).toEqual({ ...founding, methods: [], accountExists: false, hasPassword: false });
    expect(titleOf(page)).toBe("You're invited to set up Dawn");
    // No account holds the address and no directory could admit it: the account form opened by itself, under the heading.
    expect(page.component.account()).toEqual({
      source: 'invitation',
      email: founding.email,
      name: '',
      usernameIsEmail: false,
    });
    page.component.cancelAccount();
    await page.settle();
    expect(noteOf(page)).toBe('The invitation is for founder@dawn.example.');
  });

  it('keeps the heading of an invitation into a tenant that exists', async () => {
    const page = await pageOver(server({ methods: mailingList }), { invitation: 'tok-1' });
    expect(titleOf(page)).toBe("You're invited to Anvil");
  });

  it("for a tenant entered through its directory only, says to sign in with the organization's account and offers the directory alone: no password form, no account", async () => {
    // An account with a password holds the address: its password form is still not offered.
    const holder = await pageOver(
      server({
        methods: mailingList,
        invitationOpen: {
          status: 200,
          body: { ...closed, methods: ['google'], accountExists: true, hasPassword: true },
        },
      }),
      { invitation: 'tok-1' },
    );
    expect(titleOf(holder)).toBe("You're invited to set up Dawn");
    expect(noteOf(holder)).toBe(`The invitation is for founder@dawn.example. ${organizationSentence}`);
    expect(holder.component.invitationPaths()).toEqual({
      redirects: [google],
      password: false,
      create: false,
      existing: false,
    });
    expect(holder.element.querySelector('input[name="username"]')).toBeNull();
    expect(holder.element.querySelector('.impulse-login-password-note')).toBeNull();
    expect(holder.element.querySelector('.impulse-login-create-account')).toBeNull();
    expect(buttonsOf(holder)).toEqual(['Continue with Google as founder@dawn.example']);
    TestBed.resetTestingModule();
    // Nobody holds the address and no directory could admit it: the account form does not open by itself.
    const stranger = await pageOver(
      server({
        methods: mailingList,
        invitationOpen: { status: 200, body: { ...closed, methods: [], accountExists: false, hasPassword: false } },
      }),
      { invitation: 'tok-1' },
    );
    expect(stranger.component.account()).toBeUndefined();
    expect(noteOf(stranger)).toBe(`The invitation is for founder@dawn.example. ${organizationSentence}`);
    expect(stranger.element.querySelector('input[name="username"]')).toBeNull();
    expect(buttonsOf(stranger)).toEqual([]);
    TestBed.resetTestingModule();
    // An answer that names the sign-up for such an invitation still offers no account with a password.
    const signUpNamed = await pageOver(
      server({
        methods: mailingList,
        invitationOpen: {
          status: 200,
          body: { ...closed, signUp: true, methods: ['google'], accountExists: false, hasPassword: false },
        },
      }),
      { invitation: 'tok-1' },
    );
    expect(signUpNamed.element.querySelector('input[name="username"]')).toBeNull();
    expect(signUpNamed.element.querySelector('.impulse-login-create-account')).toBeNull();
    signUpNamed.component.openAccountForm();
    await signUpNamed.settle();
    expect(signUpNamed.component.account()).toBeUndefined();
    expect(noteOf(signUpNamed)).toBe(`The invitation is for founder@dawn.example. ${organizationSentence}`);
  });

  it('found carried by the browser after a refused sign-in, stands again with the refusal under it and still offers no password', async () => {
    const standing = {
      email: closed.email,
      name: closed.name,
      tenantId: '',
      tenantName: 'Dawn',
      newTenant: true,
      directoryOnly: true,
      expiresAt: closed.expiresAt,
      usernameIsEmail: false,
      methods: ['google'],
      accountExists: false,
      hasPassword: false,
    };
    // The block still names the sign-up route, which serves every other invitation.
    const carrying: LoginMethods = { ...mailingList, invitation: { ...invitationRoutes, standing } };
    for (const code of ['organization_has_tenant', 'organization_account_required']) {
      const page = await pageOver(server({ methods: carrying }), { code });
      expect(page.component.invitation()).toEqual({
        ...closed,
        methods: ['google'],
        accountExists: false,
        hasPassword: false,
      });
      expect(titleOf(page)).toBe("You're invited to set up Dawn");
      expect(noteOf(page)).toBe(`The invitation is for founder@dawn.example. ${organizationSentence}`);
      expect(messageOf(page)).toBe(DEFAULT_LOGIN_MESSAGES[code]);
      expect(page.element.querySelector('input[name="username"]')).toBeNull();
      expect(page.component.account()).toBeUndefined();
      expect(buttonsOf(page)).toEqual(['Continue with Google as founder@dawn.example']);
      TestBed.resetTestingModule();
    }
  });

  it("an acceptance by hand the server refuses shows the server's sentence and keeps the invitation standing", async () => {
    const sentence =
      "This invitation is accepted with your organization's account, not with a password or a personal account. Sign in with your organization's account (Google Workspace or Microsoft Entra).";
    const page = await pageOver(
      server({
        methods: mailingList,
        arrivesSignedIn: true,
        sessionEmail: closed.email,
        invitationOpen: {
          status: 200,
          body: { ...closed, methods: ['google'], accountExists: true, hasPassword: true },
        },
        invitationAccept: { status: 403, body: { message: sentence } },
      }),
      { invitation: 'tok-1' },
    );
    expect(page.element.querySelector('.impulse-login-accept')?.textContent?.trim()).toBe('Accept as overseer');
    await page.component.accept();
    await page.settle();
    expect(messageOf(page)).toBe(sentence);
    expect(page.component.invitation()?.tenantName).toBe('Dawn');
    expect(titleOf(page)).toBe("You're invited to set up Dawn");
    expect(page.signedIn).toEqual([]);
  });

  it('an acceptance by hand refused because what the invitation carries cannot be made keeps the invitation standing too', async () => {
    const sentence = 'a sector with the name Dawn already exists: give the new one another';
    const page = await pageOver(
      server({
        methods: mailingList,
        arrivesSignedIn: true,
        sessionEmail: closed.email,
        invitationOpen: {
          status: 200,
          body: { ...closed, directoryOnly: false, methods: ['google'], accountExists: true, hasPassword: true },
        },
        invitationAccept: { status: 409, body: { message: sentence } },
      }),
      { invitation: 'tok-1' },
    );
    await page.component.accept();
    await page.settle();
    expect(messageOf(page)).toBe(sentence);
    expect(page.component.invitation()?.tenantName).toBe('Dawn');
    expect(titleOf(page)).toBe("You're invited to set up Dawn");
    expect(page.signedIn).toEqual([]);
  });

  it('an acceptance by hand of an invitation that is gone drops it from the page', async () => {
    const page = await pageOver(
      server({
        methods: mailingList,
        arrivesSignedIn: true,
        sessionEmail: closed.email,
        invitationOpen: {
          status: 200,
          body: { ...closed, directoryOnly: false, methods: ['google'], accountExists: true, hasPassword: true },
        },
        invitationAccept: { status: 404, body: { message: 'the browser carries no live invitation' } },
      }),
      { invitation: 'tok-1' },
    );
    await page.component.accept();
    await page.settle();
    expect(page.component.invitation()).toBeUndefined();
    expect(page.signedIn).toEqual([]);
  });
});

describe('LoginMethodsComponent finds the invitation the browser carries', () => {
  /** The invitation as the methods list names it under `invitation.standing`: what opening it answered, less `signUp`. */
  const standing = {
    email: invited.email,
    name: invited.name,
    tenantId: invited.tenantId,
    tenantName: invited.tenantName,
    expiresAt: invited.expiresAt,
    usernameIsEmail: false,
    methods: invited.methods,
    accountExists: false,
    hasPassword: false,
  };
  /** The list of a server whose browser carries the invitation. */
  const carryingList: LoginMethods = { ...mailingList, invitation: { ...invitationRoutes, standing } };
  const noteOf = (page: Page): string | null =>
    page.element.querySelector('.impulse-login-invitation-note')?.textContent?.trim() ?? null;

  it('with no token in the URL, keeps the note from the list, reads the session and offers the account, the refusal under the list', async () => {
    const page = await pageOver(server({ methods: carryingList }), { code: 'not_workspace_member' });
    expect(sent(page.transport)).toEqual(['GET /console/api/user/methods', 'GET /console/api/user/session']);
    expect(page.component.invitation()).toEqual(invited);
    expect(noteOf(page)).toBe('The invitation is for ensign@fleet.example.');
    expect(page.element.querySelector('input[name="username"]')).toBeNull();
    // The button continues as the invited account; after the refusal it also asks the provider for its chooser.
    expect(buttonsOf(page)).toEqual(['Continue with Google as ensign@fleet.example']);
    expect(orderOf(page)).toEqual([
      'impulse-login-redirect',
      'impulse-login-create-account',
      'impulse-login-existing-account',
    ]);
    expect(page.element.querySelector('.impulse-login-sign-up')).toBeNull();
    expect(page.element.querySelector('.impulse-login-accept')).toBeNull();
    expect(messageOf(page)).toBe(DEFAULT_LOGIN_MESSAGES['not_workspace_member']);
    page.component.openAccountForm();
    await page.settle();
    expect(page.component.account()).toEqual({
      source: 'invitation',
      email: invited.email,
      name: '',
      usernameIsEmail: false,
    });
  });

  it('offers no account where the block names no sign-up route, and the acceptance to a person found signed in', async () => {
    const page = await pageOver(
      server({
        methods: {
          ...mailingList,
          invitation: {
            open: invitationRoutes.open,
            accept: invitationRoutes.accept,
            standing: { ...standing, accountExists: true, hasPassword: true },
          },
        },
        arrivesSignedIn: true,
        sessionEmail: invited.email,
      }),
    );
    expect(page.component.invitation()).toEqual({ ...invitedHolder, signUp: false });
    expect(noteOf(page)).toBe('The invitation is for ensign@fleet.example.');
    expect(page.element.querySelector('.impulse-login-create-account')).toBeNull();
    expect(page.element.querySelector('.impulse-login-accept')?.textContent?.trim()).toBe('Accept as overseer');
    // The session found standing is offered the acceptance, not Continue and Sign out.
    expect(page.element.querySelector('.impulse-login-signed-in')).toBeNull();
    expect(page.component.signedInAlone()).toBeUndefined();
  });

  it('a token in the URL is opened instead, and the invitation shown is the one the server answered', async () => {
    const page = await pageOver(
      server({
        methods: carryingList,
        invitationOpen: { status: 200, body: { ...invited, email: 'cadet@fleet.example' } },
      }),
      { invitation: 'tok-1' },
    );
    expect(sent(page.transport)).toEqual([
      'GET /console/api/user/methods',
      'GET /console/api/user/methods',
      `POST ${invitationRoutes.open}`,
      'GET /console/api/user/session',
    ]);
    expect(page.component.invitation()).toEqual({ ...invited, email: 'cadet@fleet.example' });
    expect(noteOf(page)).toContain('The invitation is for cadet@fleet.example.');
  });

  it('refused as another account than the invited one, names the address and sends the provider the account with its chooser', async () => {
    const page = await pageOver(
      server({
        methods: {
          ...mailingList,
          invitation: {
            ...invitationRoutes,
            standing: { ...standing, methods: ['google'], accountExists: false, hasPassword: false },
          },
        },
      }),
      { code: 'invitation_address' },
      { home: '/dashboard' },
    );
    expect(page.component.invitation()).toEqual({
      ...invited,
      methods: ['google'],
      accountExists: false,
      hasPassword: false,
    });
    expect(messageOf(page)).toBe('This invitation is for ensign@fleet.example. Sign in with that account.');
    expect(buttonsOf(page)).toEqual(['Continue with Google as ensign@fleet.example']);
    expect(page.element.querySelector('input[name="username"]')).toBeNull();
    expect(page.component.account()).toBeUndefined();
    page.component.signInThrough(google);
    expect(page.left).toEqual([
      `/console/api/user/google/login?returnUrl=${encodeURIComponent('/dashboard')}&prompt=select_account&login_hint=${encodeURIComponent('ensign@fleet.example')}`,
    ]);
  });

  it('says the default sentence for invitation_address when no invitation stands any more', async () => {
    const page = await pageOver(server({ methods: mailingList }), { code: 'invitation_address' });
    expect(messageOf(page)).toBe(DEFAULT_LOGIN_MESSAGES['invitation_address']);
  });

  it('a list naming no standing invitation shows no note, the refusal alone over the list', async () => {
    const page = await pageOver(server({ methods: mailingList }), { code: 'not_workspace_member' });
    expect(page.component.invitation()).toBeUndefined();
    expect(noteOf(page)).toBeNull();
    expect(page.element.querySelector('.impulse-login-sign-up')).not.toBeNull();
    expect(messageOf(page)).toBe(DEFAULT_LOGIN_MESSAGES['not_workspace_member']);
  });
});

describe('LoginMethodsComponent shows the directory buttons that could admit the invitee', () => {
  const standing = {
    email: invited.email,
    name: invited.name,
    tenantId: invited.tenantId,
    tenantName: invited.tenantName,
    expiresAt: invited.expiresAt,
    usernameIsEmail: false,
    methods: invited.methods,
    accountExists: false,
    hasPassword: false,
  };
  /** The list of a server with two Google registrations, whose browser carries the invitation, named as `methods` says. */
  const listNaming = (methods: readonly string[]): LoginMethods => ({
    ...mailingList,
    methods: [password, google, fleetGoogle],
    invitation: { ...invitationRoutes, standing: { ...standing, methods } },
  });

  it('shows only the registrations the standing invitation names, the account staying', async () => {
    const page = await pageOver(server({ methods: listNaming(['google-one']) }));
    expect(page.component.invitation()).toEqual({ ...invited, methods: ['google-one'] });
    expect(buttonsOf(page)).toEqual(['Continue with Fleet Google as ensign@fleet.example']);
    expect(orderOf(page)).toEqual([
      'impulse-login-redirect',
      'impulse-login-create-account',
      'impulse-login-existing-account',
    ]);
  });

  it('shows no redirect button when the invitation names none: the account form opens by itself', async () => {
    const page = await pageOver(server({ methods: listNaming([]) }));
    expect(buttonsOf(page)).toEqual([]);
    expect(page.component.account()).toEqual({
      source: 'invitation',
      email: invited.email,
      name: '',
      usernameIsEmail: false,
    });
    expect(page.element.querySelector('input[name="accountUsername"]')).not.toBeNull();
    expect(page.element.querySelector('input[name="username"]')).toBeNull();
  });

  it('narrows the buttons the same way for an invitation opened from its token', async () => {
    const page = await pageOver(
      server({
        methods: { ...mailingList, methods: [password, google, fleetGoogle] },
        invitationOpen: { status: 200, body: { ...invited, methods: ['google-one'] } },
      }),
      { invitation: 'tok-1' },
    );
    expect(page.component.invitation()).toEqual({ ...invited, methods: ['google-one'] });
    expect(buttonsOf(page)).toEqual(['Continue with Fleet Google as ensign@fleet.example']);
    // The invitation accepted, every button is back for the next person, in its plain words.
    page.component.username = 'ensign';
    page.component.password = 'orbit-and-anchor';
    await page.component.login();
    await page.settle();
    expect(page.component.invitation()).toBeUndefined();
    expect(buttonsOf(page)).toEqual(['Sign in with Google', 'Sign in with Fleet Google']);
  });
});

describe('LoginMethodsComponent over an auth that registers no password method', () => {
  /**
   * What the methods route of such an auth answers: its two directory methods, and none
   * of the password method's routes (the change of a password, the reset of one, signing
   * up with one, an account with a password for an invitation), which the server names
   * only where the method is registered.
   */
  const directoryList: LoginMethods = {
    methods: [google, entra],
    pending: pendingRoutes,
    invitation: { open: invitationRoutes.open, accept: invitationRoutes.accept },
    email: emailRoutes,
  };

  it('offers the directory buttons alone: no password form, no "Forgot your password?" and no account to create', async () => {
    const page = await pageOver(server({ methods: directoryList }));
    expect(buttonsOf(page)).toEqual(['Sign in with Google', 'Sign in with Lakeside staff']);
    expect(page.element.querySelector('input[name="username"]')).toBeNull();
    expect(page.element.querySelector('input[type="password"]')).toBeNull();
    expect(page.element.querySelector('.impulse-login-forgot')).toBeNull();
    expect(page.element.querySelector('.impulse-login-sign-up')).toBeNull();
    expect(page.element.querySelector('.impulse-login-create-account')).toBeNull();
    expect(orderOf(page)).toEqual([
      'impulse-login-redirect',
      'impulse-login-redirect',
      'impulse-login-different-account',
    ]);
    // Nothing of the password method is asked for, whatever is called.
    page.transport.requests.length = 0;
    page.component.username = 'gale';
    page.component.password = 'orbit-and-anchor';
    await page.component.login();
    page.component.beginReset();
    page.component.beginSignUp();
    await page.settle();
    expect(sent(page.transport)).toEqual([]);
    expect(page.element.querySelector('input[type="password"]')).toBeNull();
  });

  it('an invitation is accepted through a directory button: no password form and no account with a password', async () => {
    const page = await pageOver(
      server({
        methods: directoryList,
        invitationOpen: {
          status: 200,
          body: {
            ...invited,
            signUp: false,
            methods: ['google', 'lakeside-entra'],
            accountExists: false,
            hasPassword: false,
          },
        },
      }),
      { invitation: 'tok-1' },
      { home: '/dashboard' },
    );
    expect(page.component.invitationPaths()).toEqual({
      redirects: [google, entra],
      password: false,
      create: false,
      existing: false,
    });
    expect(buttonsOf(page)).toEqual([
      'Continue with Google as ensign@fleet.example',
      'Continue with Lakeside staff as ensign@fleet.example',
    ]);
    expect(page.element.querySelector('.impulse-login-invitation-note')?.textContent?.trim()).toBe(
      'The invitation is for ensign@fleet.example.',
    );
    expect(page.element.querySelector('input[type="password"]')).toBeNull();
    expect(page.element.querySelector('.impulse-login-create-account')).toBeNull();
    expect(page.component.account()).toBeUndefined();
    page.component.signInThrough(entra);
    expect(page.left).toEqual([
      `/console/api/user/lakeside-entra/login?returnUrl=${encodeURIComponent('/dashboard')}&login_hint=${encodeURIComponent('ensign@fleet.example')}`,
    ]);
  });
});

describe('LoginMethodsComponent signs a person up', () => {
  it('offers the step when the list names sign-up routes, asks for the address, posts it and says the link is on its way', async () => {
    const page = await pageOver(server({ methods: mailingList }));
    expect(page.element.querySelector('.impulse-login-sign-up')).not.toBeNull();
    page.component.beginSignUp();
    await page.settle();
    expect(page.element.querySelector('input[name="signUpEmail"]')).not.toBeNull();
    expect(page.element.querySelector('input[name="username"]')).toBeNull();
    page.transport.requests.length = 0;
    page.component.signUpEmail = 'rookie@fleet.example';
    await page.component.sendSignUpLink();
    await page.settle();
    expect(sent(page.transport)).toEqual(['GET /console/api/user/methods', `POST ${signUpRoutes.start}`]);
    expect(page.transport.requests[1].body).toEqual({ email: 'rookie@fleet.example' });
    expect(page.component.started()).toBe('rookie@fleet.example');
    expect(page.element.querySelector('.impulse-login-started-note')?.textContent).toContain('rookie@fleet.example');
    page.component.backToSignIn();
    await page.settle();
    expect(page.component.started()).toBeUndefined();
    expect(page.element.querySelector('input[name="username"]')).not.toBeNull();
    expect(page.canceled).toBe(1);
  });

  it('is not offered when the list names no sign-up routes', async () => {
    const page = await pageOver(server());
    expect(page.element.querySelector('.impulse-login-sign-up')).toBeNull();
    page.component.beginSignUp();
    await page.settle();
    expect(page.component.starting()).toBe(false);
  });

  it('a mailbox sent too many links is refused with the sentence and the wait, the address field staying', async () => {
    const page = await pageOver(
      server({
        methods: mailingList,
        signUpStart: { status: 429, body: { message: 'Too many links', code: 'too_many_emails', retryAfter: 600 } },
      }),
    );
    page.component.beginSignUp();
    page.component.signUpEmail = 'rookie@fleet.example';
    await page.component.sendSignUpLink();
    await page.settle();
    expect(messageOf(page)).toBe(`${DEFAULT_LOGIN_MESSAGES['too_many_emails']} Try again in 10 minutes.`);
    expect(page.component.starting()).toBe(true);
    expect(page.element.querySelector<HTMLButtonElement>('button.impulse-login-submit')?.disabled).toBe(true);
  });

  it('entered with #signUp=, opens the link after the list and renders the account form, which completes the sign-up with the token', async () => {
    const page = await pageOver(server({ methods: mailingList }), { signUp: 'tok-s' }, { home: '/dashboard' });
    // The form's box asks the server about the empty password once, to learn where its mark sits.
    expect(sent(page.transport)).toEqual([
      'GET /console/api/user/methods',
      'GET /console/api/user/methods',
      `POST ${signUpRoutes.open}`,
      `POST ${strengthPath}`,
    ]);
    expect(page.component.account()).toEqual({
      source: 'signUp',
      token: 'tok-s',
      email: 'rookie@fleet.example',
      name: '',
      usernameIsEmail: false,
    });
    expect(page.element.querySelector('input[name="accountUsername"]')).not.toBeNull();
    page.transport.requests.length = 0;
    await typeInto(page, 'accountUsername', 'rookie');
    await typeInto(page, 'newPassword', 'orbit-and-anchor');
    await page.settle();
    await page.component.createAccount();
    await page.settle();
    expect(sent(page.transport).slice(0, 4)).toEqual([
      `POST ${strengthPath}`,
      'GET /console/api/user/methods',
      `POST ${signUpRoutes.complete}`,
      'GET /console/api/user/session',
    ]);
    expect(page.transport.requests[2].body).toEqual({
      token: 'tok-s',
      password: 'orbit-and-anchor',
      username: 'rookie',
    });
    expect(page.signedIn).toEqual(['/dashboard']);
  });

  it("a dead sign-up link shows the server's words and the list", async () => {
    const page = await pageOver(server({ methods: mailingList, signUpOpen: dead }), { signUp: 'tok-dead' });
    expect(page.component.account()).toBeUndefined();
    expect(messageOf(page)).toBe(dead.body.message);
    expect(page.element.querySelector('input[name="username"]')).not.toBeNull();
  });
});

describe('LoginMethodsComponent resets a password', () => {
  /** A server whose administrator lets people reset their own password: the list names where a link is asked for. */
  const selfService: LoginMethods = { ...mailingList, passwordReset: resetRoutes };
  /** The same server with that turned off: a mailed link is still opened and completed, and none is asked for here. */
  const administratorOnly: LoginMethods = {
    ...mailingList,
    passwordReset: { open: resetRoutes.open, complete: resetRoutes.complete },
  };

  it('offers "Forgot your password?" while the list names where a link is asked for', async () => {
    const on = await pageOver(server({ methods: selfService }));
    expect(on.element.querySelector('.impulse-login-forgot')?.textContent).toContain('Forgot your password?');
  });

  it('offers no "Forgot your password?" while the list names no place to ask, and asks for none', async () => {
    const off = await pageOver(server({ methods: administratorOnly }));
    expect(off.element.querySelector('.impulse-login-forgot')).toBeNull();
    off.component.beginReset();
    await off.settle();
    expect(off.component.forgetting()).toBe(false);
    expect(off.element.querySelector('input[name="resetEmail"]')).toBeNull();
  });

  it('offers no "Forgot your password?" where the list names no password reset at all', async () => {
    const none = await pageOver(server({ methods: mailingList }));
    expect(none.element.querySelector('.impulse-login-forgot')).toBeNull();
  });

  it("asks for a link with the address, and promises one only if the address is an account's", async () => {
    const page = await pageOver(server({ methods: selfService }));
    page.component.beginReset();
    await page.settle();
    expect(page.element.querySelector('input[name="resetEmail"]')).not.toBeNull();
    expect(page.element.querySelector('input[name="username"]')).toBeNull();
    page.transport.requests.length = 0;
    page.component.resetEmail = 'mate@harbor.example';
    await page.component.sendResetLink();
    await page.settle();
    expect(sent(page.transport)).toEqual(['GET /console/api/user/methods', `POST ${resetRoutes.request}`]);
    expect(page.transport.requests[1].body).toEqual({ email: 'mate@harbor.example' });
    const note = page.element.querySelector('.impulse-login-reset-note')?.textContent ?? '';
    expect(note).toContain('If mate@harbor.example is the email address of an account with a password');
    page.component.leaveLink();
    await page.settle();
    expect(page.component.resetAsked()).toBeUndefined();
    expect(page.element.querySelector('input[name="username"]')).not.toBeNull();
  });

  it('a mailbox sent too many reset links is refused with the sentence, the address field staying', async () => {
    const page = await pageOver(
      server({
        methods: selfService,
        resetRequest: { status: 429, body: { message: 'Too many links', code: 'too_many_emails', retryAfter: 600 } },
      }),
    );
    page.component.beginReset();
    page.component.resetEmail = 'mate@harbor.example';
    await page.component.sendResetLink();
    await page.settle();
    expect(page.component.resetAsked()).toBeUndefined();
    expect(page.element.querySelector('input[name="resetEmail"]')).not.toBeNull();
    expect(messageOf(page)).not.toBeNull();
    // The server counts reset links apart from codes: the hold is the reset form's alone.
    expect(page.component.resetHeld()).toBe(true);
    expect(page.component.mailHeld()).toBe(false);
    const send = page.element.querySelector<HTMLButtonElement>('.impulse-login-forgetting .impulse-login-submit');
    expect(send?.disabled).toBe(true);
  });

  it('says to ask an administrator when resetting was turned off after the page was drawn, and posts no address', async () => {
    const state = server({ methods: selfService });
    const page = await pageOver(state);
    page.component.beginReset();
    await page.settle();
    state.methods = administratorOnly;
    page.transport.requests.length = 0;
    page.component.resetEmail = 'mate@harbor.example';
    await page.component.sendResetLink();
    await page.settle();
    expect(sent(page.transport)).toEqual(['GET /console/api/user/methods']);
    expect(messageOf(page)).toBe(
      'Resetting your own password is turned off here. Ask an administrator to send you a reset link',
    );
    expect(page.component.resetAsked()).toBeUndefined();
  });

  it("a password that changed while the reader was choosing shows the server's words, the form staying", async () => {
    const changed = 'Your password was changed while you were choosing a new one, so this link did not change it.';
    const page = await pageOver(
      server({ methods: administratorOnly, resetComplete: { status: 409, body: { message: changed } } }),
      { reset: 'tok-reset' },
    );
    await typeInto(page, 'newPassword', 'a new password');
    await page.settle();
    await page.component.completeReset();
    await page.settle();
    expect(messageOf(page)).toBe(changed);
    expect(page.component.resetDone()).toBe(false);
    expect(page.component.resetting()).toBeDefined();
  });

  it('a reset link opens the new password form, and completing it sends the person back to sign in', async () => {
    const page = await pageOver(server({ methods: administratorOnly }), { reset: 'tok-reset' });
    expect(
      page.transport.requests.some(
        (r) => r.url === resetRoutes.open && (r.body as { token: string }).token === 'tok-reset',
      ),
    ).toBe(true);
    expect(page.element.querySelector('.impulse-login-reset-note')?.textContent).toContain('mate');
    expect(page.element.querySelector('input[name="username"]')).toBeNull();

    await typeInto(page, 'newPassword', 'a new password');
    await page.settle();
    await page.component.completeReset();
    await page.settle();
    const completed = page.transport.requests.find((r) => r.url === resetRoutes.complete);
    expect(completed?.body).toEqual({ token: 'tok-reset', password: 'a new password' });
    expect(page.element.querySelector('.impulse-login-reset-note')?.textContent).toContain(
      'you are signed out everywhere',
    );
    expect(page.signedIn).toEqual([]);

    page.component.leaveLink();
    await page.settle();
    expect(page.component.username).toBe('mate');
    expect(page.element.querySelector('input[name="password"]')).not.toBeNull();
  });

  it("a dead reset link shows the server's words and the list", async () => {
    const page = await pageOver(server({ methods: administratorOnly, resetOpen: dead }), { reset: 'tok-dead' });
    expect(page.component.resetting()).toBeUndefined();
    expect(messageOf(page)).toBe(dead.body.message);
    expect(page.element.querySelector('input[name="username"]')).not.toBeNull();
  });
});

describe('LoginMethodsComponent confirms an address an administrator set', () => {
  const confirming: LoginMethods = { ...mailingList, email: { ...emailRoutes, confirm: emailConfirmRoute } };

  it('posts nothing on arrival, confirms when the reader says so, and names the address the account now holds', async () => {
    const page = await pageOver(server({ methods: confirming }), { address: 'tok-address' });
    expect(page.transport.requests.some((r) => r.url === emailConfirmRoute)).toBe(false);
    expect(page.element.querySelector('.impulse-login-address-note')?.textContent).toContain('Confirm it');
    expect(page.element.querySelector('input[name="username"]')).toBeNull();

    await page.component.confirmAddress();
    await page.settle();
    const posted = page.transport.requests.find((r) => r.url === emailConfirmRoute);
    expect(posted?.body).toEqual({ token: 'tok-address' });
    expect(page.element.querySelector('.impulse-login-address-note')?.textContent).toContain(
      'mate@harbor.example is now the email address of your account.',
    );

    page.component.leaveLink();
    await page.settle();
    expect(page.element.querySelector('input[name="username"]')).not.toBeNull();
  });

  it("a dead link shows the server's words and stays on the question", async () => {
    const page = await pageOver(server({ methods: confirming, emailConfirm: dead }), { address: 'tok-dead' });
    await page.component.confirmAddress();
    await page.settle();
    expect(page.component.addressConfirmed()).toBeUndefined();
    expect(messageOf(page)).toBe(dead.body.message);
  });
});

describe('LoginMethodsComponent confirms an email address', () => {
  /** The requests of the journey itself, without the digest, domains and flags the first authenticated session read loads. */
  const stepsOf = (page: Page): string[] =>
    sent(page.transport).filter((request) => !/permission-digest|user-domains|features/.test(request));

  it('entered with #verify= signed out, waits for the sign-in, then posts the token, shows the address and emits the page on Continue', async () => {
    const page = await pageOver(server({ methods: mailingList }), { verify: 'tok-v' }, { home: '/dashboard' });
    expect(sent(page.transport)).toEqual(['GET /console/api/user/methods', 'GET /console/api/user/session']);
    expect(page.component.landed()).toBeUndefined();
    page.transport.requests.length = 0;
    page.component.username = 'pax';
    page.component.password = 'lodestar';
    await page.component.login();
    await page.settle();
    // The first authenticated session read also loads the digest, the domains and the flags.
    expect(stepsOf(page)).toEqual([
      'GET /console/api/user/methods',
      'POST /console/api/user/password/login',
      'GET /console/api/user/session',
      'GET /console/api/user/methods',
      `POST ${emailRoutes.verify}`,
      'GET /console/api/user/session',
    ]);
    expect(page.transport.requests.find((r) => r.url === emailRoutes.verify)?.body).toEqual({ token: 'tok-v' });
    expect(page.signedIn).toEqual([]);
    expect(page.component.verified()).toBe('pax@fleet.example');
    expect(page.element.querySelector('.impulse-login-landed-note')?.textContent?.trim()).toBe(
      'pax@fleet.example is confirmed as your email address.',
    );
    expect(page.element.querySelector('input[name="username"]')).toBeNull();
    page.component.proceed();
    await page.settle();
    expect(page.signedIn).toEqual(['/dashboard']);
    expect(page.component.landed()).toBeUndefined();
  });

  it('entered with #verify= signed out, says that signing in confirms the address, and the sentence goes once the address is confirmed', async () => {
    const page = await pageOver(server({ methods: mailingList }), { verify: 'tok-v' });
    expect(page.element.querySelector('.impulse-login-verify-note')?.textContent?.trim()).toBe(
      'Sign in to confirm your email address.',
    );
    expect(page.element.querySelector('input[name="username"]')).not.toBeNull();
    page.component.username = 'pax';
    page.component.password = 'lodestar';
    await page.component.login();
    await page.settle();
    expect(page.element.querySelector('.impulse-login-verify-note')).toBeNull();
    expect(page.element.querySelector('.impulse-login-landed-note')?.textContent?.trim()).toBe(
      'pax@fleet.example is confirmed as your email address.',
    );
  });

  it('entered with #verify= signed out by a person who must change their password, the sentence goes while the change form shows', async () => {
    const page = await pageOver(server({ methods: mailingList, passwordChangeRequired: true }), { verify: 'tok-v' });
    expect(page.element.querySelector('.impulse-login-verify-note')?.textContent?.trim()).toBe(
      'Sign in to confirm your email address.',
    );
    page.component.username = 'pax';
    page.component.password = 'lodestar';
    await page.component.login();
    await page.settle();
    expect(page.component.changing()).toBe(true);
    expect(page.element.querySelector('.impulse-login-change-note')).not.toBeNull();
    expect(page.element.querySelector('.impulse-login-verify-note')).toBeNull();
  });

  it('entered with #verify= signed in, posts the token at once', async () => {
    const page = await pageOver(server({ methods: mailingList, arrivesSignedIn: true }), { verify: 'tok-v' });
    expect(stepsOf(page)).toEqual([
      'GET /console/api/user/methods',
      'GET /console/api/user/session',
      'GET /console/api/user/session',
      'GET /console/api/user/methods',
      `POST ${emailRoutes.verify}`,
      'GET /console/api/user/session',
    ]);
    expect(page.component.verified()).toBe('pax@fleet.example');
    expect(page.component.landed()).toEqual({ url: '/', load: false });
    expect(page.element.querySelector('.impulse-login-verify-note')).toBeNull();
  });

  it("a dead or another account's link shows the server's words with Continue, the session standing", async () => {
    const page = await pageOver(server({ methods: mailingList, arrivesSignedIn: true, emailVerify: dead }), {
      verify: 'tok-v',
    });
    expect(page.component.verified()).toBeUndefined();
    expect(page.element.querySelector('.impulse-login-verify-note')).toBeNull();
    expect(messageOf(page)).toBe(dead.body.message);
    expect(page.element.querySelector('.impulse-login-continue')).not.toBeNull();
    page.component.proceed();
    expect(page.signedIn).toEqual(['/']);
  });

  it('a redirect method returns to this page without the token, which waits in the browser: the confirmation follows the round trip and the token is in no address', async () => {
    const page = await pageOver(server({ methods: mailingList }), { verify: 'tok-v' });
    page.component.signInThrough(google);
    expect(page.left).toEqual([`/console/api/user/google/login?returnUrl=${encodeURIComponent('/login')}`]);
    expect(page.left.join(' ')).not.toContain('tok-v');
    expect(sessionStorage.getItem('impulse.login.verify')).toBe('tok-v');

    // The provider sends the browser back to the page, signed in, with nothing in the address.
    TestBed.resetTestingModule();
    const back = await pageOver(server({ methods: mailingList, arrivesSignedIn: true }));
    expect(back.transport.requests.find((r) => r.url === emailRoutes.verify)?.body).toEqual({ token: 'tok-v' });
    expect(back.component.verified()).toBe('pax@fleet.example');
    // The token is taken once: nothing is left for a later page of the tab.
    expect(sessionStorage.getItem('impulse.login.verify')).toBeNull();
  });

  it('a token kept for a round trip that never came back is dropped when this page posts it: no copy waits for a later page of the tab', async () => {
    const page = await pageOver(server({ methods: mailingList }), { verify: 'tok-v' });
    page.component.signInThrough(google);
    expect(sessionStorage.getItem('impulse.login.verify')).toBe('tok-v');
    // The person comes back to this same page (the browser restores it) and signs in with a password.
    page.component.username = 'pax';
    page.component.password = 'lodestar';
    await page.component.login();
    await page.settle();
    expect(page.transport.requests.find((r) => r.url === emailRoutes.verify)?.body).toEqual({ token: 'tok-v' });
    expect(sessionStorage.getItem('impulse.login.verify')).toBeNull();
  });

  it('a kept token is taken back on arrival even where the page was opened with a link of its own, so the older one is never posted later', async () => {
    sessionStorage.setItem('impulse.login.verify', 'tok-old');
    const page = await pageOver(server({ methods: mailingList, arrivesSignedIn: true }), { verify: 'tok-new' });
    expect(page.transport.requests.filter((r) => r.url === emailRoutes.verify).map((r) => r.body)).toEqual([
      { token: 'tok-new' },
    ]);
    expect(sessionStorage.getItem('impulse.login.verify')).toBeNull();
  });

  it('a kept token is taken back on arrival with a link of its own before anything is posted, so a page the person leaves holds none for later', async () => {
    sessionStorage.setItem('impulse.login.verify', 'tok-old');
    const page = await pageOver(server({ methods: mailingList }), { verify: 'tok-new' });
    expect(page.transport.requests.filter((r) => r.url === emailRoutes.verify)).toEqual([]);
    expect(sessionStorage.getItem('impulse.login.verify')).toBeNull();
  });

  it('a browser that refuses the storage keeps nothing, and the method still returns to this page without the token', async () => {
    const page = await pageOver(server({ methods: mailingList }), { verify: 'tok-v' });
    const refuse = vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
      throw new DOMException('denied', 'SecurityError');
    });
    try {
      page.component.signInThrough(google);
    } finally {
      refuse.mockRestore();
    }
    expect(page.left).toEqual([`/console/api/user/google/login?returnUrl=${encodeURIComponent('/login')}`]);
    expect(sessionStorage.getItem('impulse.login.verify')).toBeNull();
  });
});

describe('LoginMethodsComponent takes a mailed link out of the address', () => {
  /** A server that opens and completes a mailed reset link and offers no "Forgot your password?". */
  const administratorOnly: LoginMethods = {
    ...mailingList,
    passwordReset: { open: resetRoutes.open, complete: resetRoutes.complete },
  };

  it('reads each kind of link from the fragment, clears the address before its first request, and posts the token in a body, never in a request line', async () => {
    const opens: Record<string, { server: Parameters<typeof server>[0]; posted: string | undefined }> = {
      invitation: { server: { methods: mailingList }, posted: invitationRoutes.open },
      signUp: { server: { methods: mailingList }, posted: signUpRoutes.open },
      reset: { server: { methods: administratorOnly }, posted: resetRoutes.open },
      // Nothing is posted on arrival for an address an administrator set: the page asks first.
      address: { server: { methods: administratorOnly }, posted: undefined },
      verify: { server: { methods: mailingList, arrivesSignedIn: true }, posted: emailRoutes.verify },
    };
    expect(Object.keys(opens)).toEqual([...MAILED_LINK_KINDS]);
    for (const [kind, opened] of Object.entries(opens)) {
      TestBed.resetTestingModule();
      droppedBefore.length = 0;
      const page = await pageOver(server(opened.server), { [kind]: 'tok-9' });
      expect([kind, page.dropped, droppedBefore]).toEqual([kind, 1, [0]]);
      for (const request of page.transport.requests) {
        expect([kind, request.url.includes('tok-9')]).toEqual([kind, false]);
      }
      if (opened.posted !== undefined) {
        expect([kind, page.transport.requests.find((r) => r.url === opened.posted)?.body]).toEqual([
          kind,
          { token: 'tok-9' },
        ]);
      }
    }
  });

  it('an address that carries no link is left alone', async () => {
    const page = await pageOver(server(), { code: 'identity_rejected', returnUrl: '/missions' });
    expect(page.dropped).toBe(0);
    expect(page.element.querySelector('.impulse-login-verify-note')).toBeNull();
  });

  it("reads no link from the query: a parameter of a link's name there is sent nowhere, the address is left as it came, and the card is the list with no refusal", async () => {
    for (const kind of MAILED_LINK_KINDS) {
      TestBed.resetTestingModule();
      const page = await pageOver(server({ methods: mailingList }), { [kind]: 'tok-query' }, {}, true);
      expect([kind, page.dropped]).toEqual([kind, 0]);
      expect([kind, sent(page.transport)]).toEqual([
        kind,
        ['GET /console/api/user/methods', 'GET /console/api/user/session'],
      ]);
      for (const request of page.transport.requests) {
        expect(JSON.stringify([request.url, request.body ?? null])).not.toContain('tok-query');
      }
      expect([kind, messageOf(page)]).toEqual([kind, null]);
      expect(page.component.invitation()).toBeUndefined();
      expect(page.component.confirming()).toBeUndefined();
      expect(page.element.querySelector('input[name="username"]')).not.toBeNull();
    }
  });

  /** The page as the router opens it at url, over a route of its own: the address is the router's, and nothing of the page is stubbed. */
  async function opened(
    url: string,
    state: Server = server({ methods: administratorOnly }),
  ): Promise<{ router: Router; transport: ScriptedTransport }> {
    const transport = transportOf(state);
    await TestBed.configureTestingModule({
      providers: [
        provideResourceTesting({
          transport,
          client: (t) => createClient(descriptor, { baseUrl: '/console/api', transport: t }),
        }),
        provideRouter([{ path: 'login', component: LoginMethodsComponent }]),
      ],
    }).compileComponents();
    const harness = await RouterTestingHarness.create(url);
    harness.detectChanges();
    await TestBed.inject(ApplicationRef).whenStable();
    harness.detectChanges();
    return { router: TestBed.inject(Router), transport };
  }

  it('over a real router, leaves the address with no token and no fragment, keeps the rest of it, and posts the token in a body', async () => {
    const page = await opened('/login?returnUrl=%2Fhome#reset=tok-9');
    expect(page.router.url).toBe('/login?returnUrl=%2Fhome');
    expect(page.transport.requests.find((r) => r.url === resetRoutes.open)?.body).toEqual({ token: 'tok-9' });
    for (const request of page.transport.requests) {
      expect(request.url).not.toContain('tok-9');
    }
  });

  it("over a real router, a parameter of a link's name in the query is no link: the address stays as it came and the value is sent nowhere", async () => {
    const page = await opened('/login?reset=tok-query&returnUrl=%2Fhome');
    expect(page.router.url).toBe('/login?reset=tok-query&returnUrl=%2Fhome');
    for (const request of page.transport.requests) {
      expect(JSON.stringify([request.url, request.body ?? null])).not.toContain('tok-query');
    }
  });

  it('over a real router, keeps a query parameter that shares a name with a kind of link when it takes the fragment out', async () => {
    const page = await opened('/login?verify=later&returnUrl=%2Fhome#reset=tok-9');
    expect(page.router.url).toBe('/login?verify=later&returnUrl=%2Fhome');
    expect(page.transport.requests.find((r) => r.url === resetRoutes.open)?.body).toEqual({ token: 'tok-9' });
  });

  /** Stands in for the page loading itself again, and counts the times it was asked to. */
  function loadsAgain(): ReturnType<typeof vi.spyOn> {
    return vi
      .spyOn(LoginMethodsComponent.prototype as unknown as { loadAgain(): void }, 'loadAgain')
      .mockImplementation(() => undefined);
  }

  it('loads the page again for a mailed link opened in the tab that already shows it, and leaves the link in the address for the page that comes', async () => {
    const loads = loadsAgain();
    const page = await opened('/login?returnUrl=%2Fhome');
    await page.router.navigateByUrl('/login?returnUrl=%2Fhome#invitation=tok-2');
    expect(loads).toHaveBeenCalledTimes(1);
    expect(page.router.url).toBe('/login?returnUrl=%2Fhome#invitation=tok-2');
    for (const request of page.transport.requests) {
      expect(JSON.stringify([request.url, request.body ?? null])).not.toContain('tok-2');
    }
    loads.mockRestore();
  });

  it('carries the tenant its session read named across the load it makes for a mailed link, as across a landing', async () => {
    sessionStorage.clear();
    const loads = loadsAgain();
    try {
      // The page found her signed in, on the read the server named an accepted invitation's tenant on.
      const page = await opened(
        '/login',
        server({ methods: administratorOnly, arrivesSignedIn: true, sessionInvitedTenant: 't-2' }),
      );
      expect(sessionStorage.length).toBe(0);
      await page.router.navigateByUrl('/login#invitation=tok-2');
      expect(loads).toHaveBeenCalledTimes(1);
      expect(sessionStorage.getItem('impulse-invited:/')).toBe(JSON.stringify({ username: 'overseer', tenant: 't-2' }));
    } finally {
      loads.mockRestore();
      sessionStorage.clear();
    }
  });

  it('loads the page again for a second link, after it has used the one it was opened with', async () => {
    const loads = loadsAgain();
    const page = await opened('/login#reset=tok-9');
    expect(loads).not.toHaveBeenCalled();
    expect(page.router.url).toBe('/login');
    await page.router.navigateByUrl('/login#invitation=tok-2');
    expect(loads).toHaveBeenCalledTimes(1);
    loads.mockRestore();
  });

  it('does not load the page again for a fragment that is no link', async () => {
    const loads = loadsAgain();
    const page = await opened('/login');
    await page.router.navigateByUrl('/login#help');
    expect(loads).not.toHaveBeenCalled();
    expect(page.router.url).toBe('/login#help');
    loads.mockRestore();
  });

  it('Try again, after reads that failed, opens the link read on arrival: the address no longer carries it', async () => {
    let down = true;
    const answering = transportOf(server({ methods: mailingList }));
    const transport = scriptedTransport((request: TransportRequest) =>
      down ? { status: 502, body: undefined } : answering(request),
    );
    const page = await mount(transport, { invitation: 'tok-1' });
    await page.settle();
    expect(page.component.unreachable()).toBe(true);
    expect(page.dropped).toBe(1);
    down = false;
    page.component.retry();
    await page.settle();
    expect(page.dropped).toBe(1);
    expect(page.transport.requests.find((r) => r.url === invitationRoutes.open)?.body).toEqual({ token: 'tok-1' });
    expect(page.component.invitation()?.email).toBe('ensign@fleet.example');
  });
});

describe('LoginMethodsComponent finds a session standing', () => {
  const noteOf = (page: Page): string | null =>
    page.element.querySelector('.impulse-login-signed-in-note')?.textContent?.trim() ?? null;
  /** The requests of the journey itself, without the digest, domains and flags the first authenticated session read loads. */
  const stepsOf = (page: Page): string[] =>
    sent(page.transport).filter((request) => !/permission-digest|user-domains|features/.test(request));

  it("arriving with nothing in the URL, asks for the session after the list; one standing takes the list's place with Continue and Sign out", async () => {
    const page = await pageOver(server({ arrivesSignedIn: true }));
    expect(stepsOf(page)).toEqual(['GET /console/api/user/methods', 'GET /console/api/user/session']);
    expect(page.component.signedInAlone()).toBe('overseer');
    expect(noteOf(page)).toBe('You are signed in as overseer.');
    expect(page.element.querySelector('input[name="username"]')).toBeNull();
    expect(buttonsOf(page)).toEqual([]);
    expect(page.element.querySelector('.impulse-login-continue')).not.toBeNull();
    expect(page.element.querySelector('.impulse-login-sign-out')).not.toBeNull();
    expect(page.signedIn).toEqual([]);
  });

  it('arriving signed out, shows the list alone', async () => {
    const page = await pageOver(server());
    expect(sent(page.transport)).toEqual(['GET /console/api/user/methods', 'GET /console/api/user/session']);
    expect(page.component.signedInAlone()).toBeUndefined();
    expect(noteOf(page)).toBeNull();
    expect(page.element.querySelector('input[name="username"]')).not.toBeNull();
  });

  it('Continue checks the session again and emits the page the guard recorded, else home', async () => {
    const page = await pageOver(server({ arrivesSignedIn: true }), {}, { home: '/dashboard' });
    page.transport.requests.length = 0;
    await page.component.continueAs();
    await page.settle();
    expect(sent(page.transport)).toEqual(['GET /console/api/user/session']);
    expect(page.signedIn).toEqual(['/dashboard']);
    expect(page.component.signedInAlone()).toBeUndefined();
  });

  it('Continue goes to the page the guard recorded', async () => {
    const page = await pageOver(server({ arrivesSignedIn: true }), {}, { home: '/dashboard' });
    TestBed.inject(AuthService).redirectUrl.set('/missions/m-7');
    await page.component.continueAs();
    expect(page.signedIn).toEqual(['/missions/m-7']);
  });

  it('a recorded page that is the sign-out page itself counts as none', async () => {
    const page = await pageOver(server({ arrivesSignedIn: true }), {}, { home: '/dashboard' });
    TestBed.inject(AuthService).redirectUrl.set('/logout');
    await page.component.continueAs();
    expect(page.signedIn).toEqual(['/dashboard']);
  });

  it('Sign out ends the session and shows the list, so the form posts on no session', async () => {
    const page = await pageOver(server({ arrivesSignedIn: true }));
    page.transport.requests.length = 0;
    await page.component.signOut();
    await page.settle();
    expect(sent(page.transport)).toEqual(['DELETE /console/api/user/session']);
    expect(page.component.signedInAlone()).toBeUndefined();
    expect(noteOf(page)).toBeNull();
    expect(page.element.querySelector('input[name="username"]')).not.toBeNull();
    expect(page.signedIn).toEqual([]);
    expect(TestBed.inject(AuthService).authenticated()).toBe(false);
  });

  it('a session marked for a password change gets the change form on arrival, and the change emits home', async () => {
    const page = await pageOver(
      server({ arrivesSignedIn: true, passwordChangeRequired: true }),
      {},
      { home: '/dashboard' },
    );
    expect(page.component.changing()).toBe(true);
    expect(page.component.signedInAlone()).toBeUndefined();
    expect(page.element.querySelector('input[name="oldPassword"]')).not.toBeNull();
    await typeInto(page, 'oldPassword', 'set-by-operator');
    await typeInto(page, 'newPassword', 'mine');
    await page.settle();
    await page.component.changePassword();
    await page.settle();
    expect(page.signedIn).toEqual(['/dashboard']);
  });

  it('with a step or a link in the URL, the session is read for that alone', async () => {
    const page = await pageOver(server({ arrivesSignedIn: true, status: { status: 200, body: waiting } }), {
      pending: '1',
    });
    expect(sent(page.transport)).toEqual(['GET /console/api/user/methods', 'GET /console/api/user/pending']);
    expect(page.component.signedInAlone()).toBeUndefined();
  });

  it('does nothing while a step is in flight, or when no session stands', async () => {
    const page = await pageOver(server());
    page.transport.requests.length = 0;
    await page.component.continueAs();
    await page.component.signOut();
    expect(sent(page.transport)).toEqual([]);
  });
});

describe("LoginMethodsComponent holds the list back while the arrival's reads answer", () => {
  /** A promise and the call that settles it. */
  function gate(): { opened: Promise<void>; open(): void } {
    let open = (): void => undefined;
    const opened = new Promise<void>((resolve) => {
      open = resolve;
    });
    return { opened, open };
  }

  /** The server's transport with its first session read held: `asked` settles when that read is sent, and `answer()` lets it through. */
  function holdingSession(state: Server): { transport: ScriptedTransport; asked: Promise<void>; answer(): void } {
    const inner = transportOf(state);
    const asked = gate();
    const answered = gate();
    let held = false;
    const transport = scriptedTransport(async (request: TransportRequest) => {
      if (!held && request.method === 'GET' && request.url === '/console/api/user/session') {
        held = true;
        asked.open();
        await answered.opened;
      }
      return inner(request);
    });
    return { transport, asked: asked.opened, answer: answered.open };
  }

  /** Counts every form added to the page from now on; the call returned stops counting and answers the count. */
  function formsAdded(page: Page): () => number {
    let count = 0;
    const countIn = (records: MutationRecord[]): void => {
      for (const record of records) {
        record.addedNodes.forEach((node) => {
          if (node instanceof Element && (node.matches('form') || node.querySelector('form') !== null)) {
            count++;
          }
        });
      }
    };
    const watcher = new MutationObserver(countIn);
    watcher.observe(page.element, { childList: true, subtree: true });
    return () => {
      countIn(watcher.takeRecords());
      watcher.disconnect();
      return count;
    };
  }

  /** The page arrived and the list answered, the first session read in flight: nothing on screen. */
  async function arrivedAt(held: ReturnType<typeof holdingSession>, page: Page): Promise<void> {
    page.fixture.detectChanges();
    await held.asked;
    page.fixture.detectChanges();
    expect(page.component.arriving()).toBe(true);
    expect(heldBack(page)).toBe(true);
    expect(page.element.querySelector('form')).toBeNull();
    expect(page.element.querySelectorAll('button')).toHaveLength(0);
  }

  /** Nothing of the component is on screen: no bar, no text, while the arrival's reads are in flight. */
  const heldBack = (page: Page): boolean =>
    page.element.querySelector('mat-progress-bar') === null && (page.element.textContent?.trim() ?? '') === '';

  it('with #verify=, the password form is not in the DOM before the session read answers; nothing renders', async () => {
    const held = holdingSession(server({ methods: mailingList }));
    const page = await mount(held.transport, { verify: 'tok-v' });
    page.fixture.detectChanges();
    // Before the list answers: nothing on screen, held from the component's first render.
    expect(page.component.arriving()).toBe(true);
    expect(heldBack(page)).toBe(true);
    expect(page.element.querySelector('form')).toBeNull();
    await held.asked;
    page.fixture.detectChanges();
    // The list has answered and the session read is in flight: still nothing on screen.
    expect(sent(page.transport)).toEqual(['GET /console/api/user/methods', 'GET /console/api/user/session']);
    expect(heldBack(page)).toBe(true);
    expect(page.element.querySelector('input[name="password"]')).toBeNull();
    expect(page.element.querySelector('input[name="username"]')).toBeNull();
    expect(page.element.querySelector('form')).toBeNull();
    expect(page.element.querySelector('.impulse-login-verify-note')).toBeNull();
    expect(buttonsOf(page)).toEqual([]);
    held.answer();
    await page.settle();
    expect(page.component.arriving()).toBe(false);
  });

  it('with #verify=, a session read that finds nobody signed in ends the hold and shows the form, which still waits for the sign-in', async () => {
    const held = holdingSession(server({ methods: mailingList }));
    const page = await mount(held.transport, { verify: 'tok-v' }, { home: '/dashboard' });
    await arrivedAt(held, page);
    held.answer();
    await page.settle();
    expect(page.component.arriving()).toBe(false);
    expect(page.component.arriving()).toBe(false);
    expect(page.element.querySelector('input[name="username"]')).not.toBeNull();
    expect(page.element.querySelector('input[name="password"]')).not.toBeNull();
    expect(buttonsOf(page)).toEqual(['Sign in with Google']);
    expect(page.component.landed()).toBeUndefined();
    expect(page.signedIn).toEqual([]);
    page.component.username = 'pax';
    page.component.password = 'lodestar';
    await page.component.login();
    await page.settle();
    expect(page.component.verified()).toBe('pax@fleet.example');
    expect(page.component.landed()).toEqual({ url: '/dashboard', load: false });
  });

  it('with #verify=, a session read that finds the person signed in moves straight on to the confirmation, with no form in between', async () => {
    const held = holdingSession(server({ methods: mailingList, arrivesSignedIn: true }));
    const page = await mount(held.transport, { verify: 'tok-v' }, { home: '/dashboard' });
    const forms = formsAdded(page);
    await arrivedAt(held, page);
    held.answer();
    await page.settle();
    expect(page.component.arriving()).toBe(false);
    expect(page.component.arriving()).toBe(false);
    expect(forms()).toBe(0);
    expect(page.element.querySelector('form')).toBeNull();
    expect(page.element.querySelector('input[name="username"]')).toBeNull();
    expect(page.component.verified()).toBe('pax@fleet.example');
    expect(page.component.landed()).toEqual({ url: '/dashboard', load: false });
    expect(page.element.querySelector('.impulse-login-landed-note')?.textContent?.trim()).toBe(
      'pax@fleet.example is confirmed as your email address.',
    );
    expect(page.element.querySelector('.impulse-login-continue')).not.toBeNull();
    expect(sent(page.transport)).toContain(`POST ${emailRoutes.verify}`);
  });

  it('with #invitation=, nothing renders until the invitation and the session are read, then the note and the form show', async () => {
    const held = holdingSession(server({ methods: mailingList, invitationOpen: { status: 200, body: invitedHolder } }));
    const page = await mount(held.transport, { invitation: 'tok-1' });
    await arrivedAt(held, page);
    expect(page.element.querySelector('.impulse-login-invitation-note')).toBeNull();
    held.answer();
    await page.settle();
    expect(page.component.arriving()).toBe(false);
    expect(page.element.querySelector('.impulse-login-invitation-note')).not.toBeNull();
    expect(page.element.querySelector('input[name="username"]')).not.toBeNull();
  });

  it('with #invitation=, a person found signed in is offered the acceptance once the reads answer, with no form shown before', async () => {
    const held = holdingSession(
      server({
        methods: mailingList,
        invitationOpen: { status: 200, body: invitedHolder },
        arrivesSignedIn: true,
        sessionEmail: invited.email,
      }),
    );
    const page = await mount(held.transport, { invitation: 'tok-1' });
    const forms = formsAdded(page);
    await arrivedAt(held, page);
    held.answer();
    await page.settle();
    expect(page.component.arriving()).toBe(false);
    expect(page.element.querySelector('.impulse-login-accept')?.textContent?.trim()).toBe('Accept as overseer');
    // The form arrives with the acceptance, in one render, never before it.
    expect(forms()).toBe(1);
  });

  it('a plain arrival holds the list back until the session read answers, then shows the form to a person found signed out', async () => {
    const held = holdingSession(server());
    const page = await mount(held.transport);
    await arrivedAt(held, page);
    expect(sent(page.transport)).toEqual(['GET /console/api/user/methods', 'GET /console/api/user/session']);
    held.answer();
    await page.settle();
    expect(page.component.arriving()).toBe(false);
    expect(page.component.arriving()).toBe(false);
    expect(page.element.querySelector('input[name="username"]')).not.toBeNull();
    expect(page.element.querySelector('input[name="password"]')).not.toBeNull();
  });

  it('a plain arrival by a person found signed in offers Continue and Sign out once the reads answer, with no form shown before', async () => {
    const held = holdingSession(server({ arrivesSignedIn: true }));
    const page = await mount(held.transport);
    const forms = formsAdded(page);
    await arrivedAt(held, page);
    held.answer();
    await page.settle();
    expect(page.component.arriving()).toBe(false);
    expect(page.component.arriving()).toBe(false);
    expect(forms()).toBe(0);
    expect(page.element.querySelector('form')).toBeNull();
    expect(page.element.querySelector('.impulse-login-signed-in-note')?.textContent?.trim()).toBe(
      'You are signed in as overseer.',
    );
    expect(page.element.querySelector('.impulse-login-continue')?.textContent?.trim()).toBe('Continue');
    expect(page.element.querySelector('.impulse-login-sign-out')?.textContent?.trim()).toBe('Sign out');
  });

  it("a dead link ends the hold and shows the server's words with the list", async () => {
    const page = await pageOver(server({ methods: mailingList, signUpOpen: dead }), { signUp: 'tok-dead' });
    expect(page.component.arriving()).toBe(false);
    expect(page.component.arriving()).toBe(false);
    expect(messageOf(page)).toBe(dead.body.message);
    expect(page.element.querySelector('input[name="username"]')).not.toBeNull();
  });
});

describe('LoginMethodsComponent asks for a new password once, and posts it only once the server calls it strong enough', () => {
  const weak: TransportResponse = {
    status: 200,
    body: { strongEnough: false, strength: 20, minimum: 50, reason: 'This password is too easy to guess.' },
  };
  const strong: TransportResponse = { status: 200, body: { strongEnough: true, strength: 80, minimum: 50 } };
  const resetList: LoginMethods = { ...mailingList, passwordReset: resetRoutes };
  const submitOf = (page: Page): HTMLButtonElement | null => page.element.querySelector('button.impulse-login-submit');
  const boxesOf = (page: Page): string[] =>
    Array.from(page.element.querySelectorAll<HTMLInputElement>('input')).map((input) => input.name);
  const labelOf = (page: Page): string | undefined =>
    page.element.querySelector('impulse-new-password mat-label')?.textContent?.trim();

  /** One of the three forms that set a password: how to reach it, type its new password, and post it. */
  interface Form {
    name: string;
    state: (overrides: Partial<Server>) => Server;
    open: (state: Server) => Promise<Page>;
    type: (page: Page, typed: string) => Promise<void>;
    submit: (page: Page) => Promise<void>;
    /** The path that sets the password. */
    posts: string;
  }
  const forms: Form[] = [
    {
      name: 'the change form',
      state: (overrides) => server({ arrivesSignedIn: true, passwordChangeRequired: true, ...overrides }),
      open: async (state) => {
        const page = await pageOver(state);
        await typeInto(page, 'oldPassword', 'lodestar');
        return page;
      },
      type: async (page, typed) => {
        await typeInto(page, 'newPassword', typed);
      },
      submit: (page) => page.component.changePassword(),
      posts: changePath,
    },
    {
      name: "an invitation's account form",
      state: (overrides) => server({ methods: mailingList, ...overrides }),
      open: async (state) => {
        const page = await pageOver(state, { invitation: 'tok-1' });
        page.component.openAccountForm();
        await typeInto(page, 'accountUsername', 'ensign');
        await page.settle();
        return page;
      },
      type: async (page, typed) => {
        await typeInto(page, 'newPassword', typed);
      },
      submit: (page) => page.component.createAccount(),
      posts: invitationRoutes.signUp,
    },
    {
      name: 'the reset form',
      state: (overrides) => server({ methods: resetList, ...overrides }),
      open: (state) => pageOver(state, { reset: 'tok-reset' }),
      type: async (page, typed) => {
        await typeInto(page, 'newPassword', typed);
      },
      submit: (page) => page.component.completeReset(),
      posts: resetRoutes.complete,
    },
  ];

  it('each form draws one box for the new password and no second one', async () => {
    const changing = await forms[0].open(forms[0].state({}));
    expect(boxesOf(changing)).toEqual(['oldPassword', 'newPassword']);
    expect(labelOf(changing)).toBe('New password');
    TestBed.resetTestingModule();
    const account = await forms[1].open(forms[1].state({}));
    expect(boxesOf(account)).toEqual(['accountUsername', 'newPassword']);
    expect(labelOf(account)).toBe('Password');
    TestBed.resetTestingModule();
    const reset = await forms[2].open(forms[2].state({}));
    expect(boxesOf(reset)).toEqual(['newPassword']);
    expect(labelOf(reset)).toBe('New password');
  });

  for (const form of forms) {
    it(`${form.name} keeps its button disabled and posts nothing until the server calls the new password strong enough`, async () => {
      const state = form.state({ strength: weak });
      const page = await form.open(state);
      expect(submitOf(page)?.disabled).toBe(true);
      await form.type(page, 'kestrel');
      await page.settle();
      expect(page.component.strongEnough()).toBe(false);
      expect(submitOf(page)?.disabled).toBe(true);
      await form.submit(page);
      await page.settle();
      expect(sent(page.transport)).not.toContain(`POST ${form.posts}`);
      expect(messageOf(page)).toBeNull();

      state.strength = strong;
      await form.type(page, 'kestrel-vaughn-orbit');
      await page.settle();
      expect(page.component.strongEnough()).toBe(true);
      expect(submitOf(page)?.disabled).toBe(false);
      await form.submit(page);
      await page.settle();
      expect(sent(page.transport)).toContain(`POST ${form.posts}`);
    });
  }

  it("the change form's button also stays disabled, and the form posts nothing, until the current password is given", async () => {
    const page = await pageOver(server({ arrivesSignedIn: true, passwordChangeRequired: true }));
    await typeInto(page, 'newPassword', 'anvil-run-9');
    await page.settle();
    expect(page.component.strongEnough()).toBe(true);
    expect(submitOf(page)?.disabled).toBe(true);
    await page.component.changePassword();
    await page.settle();
    expect(sent(page.transport)).not.toContain(`POST ${changePath}`);
    await typeInto(page, 'oldPassword', 'lodestar');
    await page.settle();
    expect(submitOf(page)?.disabled).toBe(false);
  });

  it("the change form asks with the session's username, name and address", async () => {
    const page = await pageOver(
      server({
        arrivesSignedIn: true,
        passwordChangeRequired: true,
        sessionName: 'Overseer Hale',
        sessionEmail: 'overseer@fleet.example',
      }),
    );
    await typeInto(page, 'newPassword', 'anvil-run-9');
    await page.settle();
    expect(strengthAsked(page.transport).at(-1)).toEqual({
      password: 'anvil-run-9',
      username: 'overseer',
      name: 'Overseer Hale',
      email: 'overseer@fleet.example',
    });
  });

  it("an invitation's account form asks with the username typed, the name the inviter gave and the invited address", async () => {
    const page = await pageOver(
      server({ methods: mailingList, invitationOpen: { status: 200, body: { ...invited, name: 'Ensign Vale' } } }),
      { invitation: 'tok-1' },
    );
    page.component.openAccountForm();
    expect(page.component.account()?.name).toBe('Ensign Vale');
    await typeInto(page, 'accountUsername', 'ensign');
    await typeInto(page, 'newPassword', 'orbit-and-anchor');
    await page.settle();
    expect(strengthAsked(page.transport).at(-1)).toEqual({
      password: 'orbit-and-anchor',
      username: 'ensign',
      name: 'Ensign Vale',
      email: 'ensign@fleet.example',
    });
  });

  it('an account form whose username is the address asks with the address as the username', async () => {
    const page = await pageOver(
      server({
        methods: mailingList,
        invitationOpen: { status: 200, body: { ...invited, name: 'Ensign Vale', usernameIsEmail: true } },
      }),
      { invitation: 'tok-1' },
    );
    page.component.openAccountForm();
    await typeInto(page, 'newPassword', 'orbit-and-anchor');
    await page.settle();
    expect(strengthAsked(page.transport).at(-1)).toEqual({
      password: 'orbit-and-anchor',
      username: 'ensign@fleet.example',
      name: 'Ensign Vale',
      email: 'ensign@fleet.example',
    });
  });

  it("a sign-up's account form asks with the username typed and the address, and no name", async () => {
    const page = await pageOver(server({ methods: mailingList }), { signUp: 'tok-s' });
    await typeInto(page, 'accountUsername', 'rookie');
    await typeInto(page, 'newPassword', 'orbit-and-anchor');
    await page.settle();
    expect(strengthAsked(page.transport).at(-1)).toEqual({
      password: 'orbit-and-anchor',
      username: 'rookie',
      email: 'rookie@fleet.example',
    });
  });

  it("the reset form asks with the link's username, name and address", async () => {
    const page = await pageOver(
      server({
        methods: resetList,
        resetOpen: { status: 200, body: { username: 'mate', name: 'Mate Corran', email: 'mate@harbor.example' } },
      }),
      { reset: 'tok-reset' },
    );
    await typeInto(page, 'newPassword', 'a new password');
    await page.settle();
    expect(strengthAsked(page.transport).at(-1)).toEqual({
      password: 'a new password',
      username: 'mate',
      name: 'Mate Corran',
      email: 'mate@harbor.example',
    });
  });
});
