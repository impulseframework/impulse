import { signal } from '@angular/core';
import { TestBed } from '@angular/core/testing';
import {
  ApiDescriptor,
  ChangeFeed,
  createClient,
  LiveIdentity,
  LiveRoutes,
  noFeaturesRouteWarning,
  subscribeHeader,
  Warn,
} from '@impulseframework/resource';
import { scriptedTransport, ScriptedTransport } from '@impulseframework/resource/testing';
import { RESOURCE_CLIENT } from '@impulseframework/resource-angular/resource-client';
import {
  BASE_URL,
  CHANGE_FEED,
  Domain,
  ListAcrossTenantsPermission,
  ListPermission,
  LOGIN_REDIRECT_URL,
  PermissionDigest,
  PermissionScope,
  Resource,
  RESOURCE_DOMAIN,
} from '@impulseframework/resource-angular/types';
import { firstValueFrom } from 'rxjs';

import { AuthService } from './auth.service';

const descriptor: ApiDescriptor = {
  resources: {},
  methods: {},
  permissionDigestRoute: 'permission-digest',
  userDomainsRoute: 'user-domains',
  features: { route: 'features' },
};

const identity: LiveIdentity = {
  uid: 'u-7',
  token: 'custom.jwt',
  project: 'prod',
  database: '(default)',
  apiKey: 'web-key',
  emulator: '',
};

class FakeFeed implements ChangeFeed {
  started: LiveIdentity[] = [];
  stopped = 0;

  async start(identity: LiveIdentity): Promise<void> {
    this.started.push(identity);
  }

  async stop(): Promise<void> {
    this.stopped++;
  }

  onChange(): () => void {
    return () => undefined;
  }

  onResync(): () => void {
    return () => undefined;
  }
}

/** The flags the features route says are on; a spec changes it between checks. */
let enabledFeatures: string[] = ['debriefs'];
/** An administrator required a new password of the session's person; a spec sets it before a check and clears it after the change. */
let passwordChangeRequired = false;

/** The session, digest, domains, features, and live routes, each answering; `authenticated` is what the session says. */
function serverWith(authenticated: boolean): ScriptedTransport {
  return scriptedTransport((request) => {
    switch (request.url) {
      case '/api/user/session':
        return {
          status: request.method === 'DELETE' ? 204 : 200,
          body: request.method === 'DELETE' ? undefined : { authenticated, passwordChangeRequired },
        };
      case '/api/permission-digest':
        return { status: 200, body: {} };
      case '/api/user-domains':
        return { status: 200, body: [] };
      case '/api/features':
        return { status: 200, body: { enabled: enabledFeatures } };
      case '/api/live/token':
        return { status: 200, body: identity };
      case '/api/live/unsubscribe':
        return { status: 204, body: undefined };
      default:
        return { status: 404, body: { message: `unscripted ${request.url}` } };
    }
  });
}

/** The live block a browser descriptor carries when the outlet serves live subscriptions. */
const liveRoutes: LiveRoutes = {
  renewRoute: 'live/renew',
  unsubscribeRoute: 'live/unsubscribe',
  tokenRoute: 'live/token',
};

function authOver(
  transport: ScriptedTransport,
  options: { live?: LiveRoutes; feed?: ChangeFeed; api?: ApiDescriptor; warn?: Warn } = {},
): AuthService {
  TestBed.configureTestingModule({
    providers: [
      {
        provide: RESOURCE_CLIENT,
        useValue: createClient(
          { ...(options.api ?? descriptor), live: options.live },
          {
            baseUrl: '/api',
            transport,
            warn: options.warn,
            // The zone header has its own suite in the resource package; these pin the live headers alone.
            timeZone: '',
            live: {
              renewInterval: 60 * 60 * 1000,
              page: { addEventListener: () => undefined, removeEventListener: () => undefined },
            },
          },
        ),
      },
      ...(options.feed ? [{ provide: CHANGE_FEED, useValue: options.feed }] : []),
    ],
  });
  return TestBed.inject(AuthService);
}

describe('AuthService', () => {
  it('fails at startup without RESOURCE_CLIENT, naming the way in', () => {
    TestBed.configureTestingModule({});
    expect(() => TestBed.inject(AuthService)).toThrowError(/RESOURCE_CLIENT[\s\S]*provideResourceClient/);
  });

  it('redirectUrl is the LOGIN_REDIRECT_URL signal the client hook writes', () => {
    TestBed.configureTestingModule({
      providers: [{ provide: RESOURCE_CLIENT, useValue: createClient(descriptor, { baseUrl: '/api' }) }],
    });
    const auth = TestBed.inject(AuthService);
    TestBed.inject(LOGIN_REDIRECT_URL).set('/deck');
    expect(auth.redirectUrl()).toBe('/deck');
    auth.redirectUrl.set('');
    expect(TestBed.inject(LOGIN_REDIRECT_URL)()).toBe('');
  });
});

describe('AuthService and a list across tenants', () => {
  const anvil = 'a1111111-1111-4111-8111-111111111111' as Domain;
  const missions = 'Missions' as Resource;
  const across: PermissionScope = { resource: missions, permission: ListAcrossTenantsPermission };
  const api: ApiDescriptor = {
    ...descriptor,
    domainRoute: { segment: 'sectors', param: 'sectorID' },
    resources: {
      Missions: {
        resource: missions,
        property: 'missions',
        route: 'missions',
        scope: 'domain',
        consolidated: false,
        keys: ['id'],
        operations: ['list', 'read'],
        acrossTenants: true,
      },
    },
  };
  /** The global digest says who the list across tenants is for; Anvil's digest says who lists Anvil's missions. */
  const serving = (global: PermissionDigest): { transport: ScriptedTransport; asked: string[] } => {
    const asked: string[] = [];
    const transport = scriptedTransport((request) => {
      asked.push(request.url);
      if (request.url === '/api/permission-digest') return { status: 200, body: global };
      if (request.url === `/api/permission-digest?domain=${anvil}`)
        return { status: 200, body: { Missions: { List: 'granted' } } };
      return { status: 404, body: { message: `unscripted ${request.url}` } };
    });
    return { transport, asked };
  };
  const selecting = (domain: Domain | undefined) => {
    TestBed.overrideProvider(RESOURCE_DOMAIN, { useValue: signal(domain) });
  };

  it('asks the global digest, with a tenant selected or named, and loads it when it has not loaded', async () => {
    selecting(anvil);
    const { transport, asked } = serving({ Missions: { ListAcrossTenants: 'granted' } });
    const auth = authOver(transport, { api });

    // Fail closed until the digest has loaded; the guard's question loads it.
    expect(auth.hasPermission(across)).toBe(false);
    await expect(firstValueFrom(auth.ensurePermission(across))).resolves.toBe(true);
    expect(asked).toEqual(['/api/permission-digest']);

    expect(auth.hasPermission(across)).toBe(true);
    expect(auth.hasPermission({ ...across, domain: anvil })).toBe(true);
    expect(auth.hasDigestFor(across)).toBe(true);
  });

  it('answers a person the server named no tenant for that the list is not theirs', async () => {
    selecting(anvil);
    const { transport } = serving({});
    const auth = authOver(transport, { api });

    await expect(firstValueFrom(auth.ensurePermission(across))).resolves.toBe(false);
    // Listing the resource in the selected tenant is that tenant's digest's to answer, as ever.
    await expect(
      firstValueFrom(auth.ensurePermission({ resource: missions, permission: ListPermission })),
    ).resolves.toBe(true);
    expect(auth.hasPermission(across)).toBe(false);
  });
});

describe('AuthService live session', () => {
  it('starts the feed with the identity the API minted once the session first authenticates, and not again on a keepalive', async () => {
    const transport = serverWith(true);
    const feed = new FakeFeed();
    const auth = authOver(transport, { live: liveRoutes, feed });
    await firstValueFrom(auth.checkUserSession());
    expect(transport.requests.map((r) => [r.method, r.url])).toEqual([
      ['GET', '/api/user/session'],
      ['GET', '/api/permission-digest'],
      ['GET', '/api/user-domains'],
      ['GET', '/api/features'],
      ['GET', '/api/live/token'],
    ]);
    expect(feed.started).toEqual([identity]);
    expect(TestBed.inject(RESOURCE_CLIENT).live.active).toBe(true);

    await firstValueFrom(auth.checkUserSession());
    expect(transport.requests.filter((r) => r.url === '/api/live/token')).toHaveLength(1);
    expect(feed.started).toHaveLength(1);
    await TestBed.inject(RESOURCE_CLIENT).live.stop();
  });

  it('logout ends the live session first, every subscription and the identity, then logs the session out', async () => {
    const transport = serverWith(true);
    const feed = new FakeFeed();
    const auth = authOver(transport, { live: liveRoutes, feed });
    await firstValueFrom(auth.checkUserSession());
    const client = TestBed.inject(RESOURCE_CLIENT);
    const tab = client.live.tab;
    transport.requests.length = 0;

    expect(await firstValueFrom(auth.logout())).toBe(true);
    expect(transport.requests.map((r) => [r.method, r.url, r.body])).toEqual([
      ['POST', '/api/live/unsubscribe', { tab, all: true }],
      ['DELETE', '/api/user/session', undefined],
    ]);
    expect(transport.requests[0].headers).toEqual({ [subscribeHeader]: tab });
    expect(feed.stopped).toBe(1);
    expect(client.live.started).toBe(false);
    expect(auth.authenticated()).toBe(false);
  });

  it('an unauthenticated answer ends a running live session without the unsubscribe no session could speak for', async () => {
    let authenticated = true;
    const transport = scriptedTransport((request) =>
      request.url === '/api/user/session' ? { status: 200, body: { authenticated } } : serverWith(true)(request),
    );
    const feed = new FakeFeed();
    const auth = authOver(transport, { live: liveRoutes, feed });
    await firstValueFrom(auth.checkUserSession());
    expect(feed.started).toHaveLength(1);

    authenticated = false;
    await firstValueFrom(auth.checkUserSession());
    expect(feed.stopped).toBe(1);
    expect(transport.requests.filter((r) => r.url === '/api/live/unsubscribe')).toEqual([]);
    expect(TestBed.inject(RESOURCE_CLIENT).live.started).toBe(false);
  });

  const quiet: { name: string; live: LiveRoutes | undefined; feed: FakeFeed | undefined }[] = [
    { name: 'no feed provided: nothing live is asked, whatever the API serves', live: liveRoutes, feed: undefined },
    {
      name: 'a feed provided to an API that serves no live: nothing live is asked, and nothing fails',
      live: undefined,
      feed: new FakeFeed(),
    },
  ];

  for (const tt of quiet) {
    it(tt.name, async () => {
      const transport = serverWith(true);
      const auth = authOver(transport, { live: tt.live, feed: tt.feed });
      await firstValueFrom(auth.checkUserSession());
      expect(transport.requests.map((r) => r.url)).toEqual([
        '/api/user/session',
        '/api/permission-digest',
        '/api/user-domains',
        '/api/features',
      ]);
      expect(tt.feed?.started ?? []).toEqual([]);
      transport.requests.length = 0;
      await firstValueFrom(auth.logout());
      expect(transport.requests.map((r) => [r.method, r.url])).toEqual([['DELETE', '/api/user/session']]);
    });
  }

  it('a feed that fails to start leaves the session authenticated and the pages plain', async () => {
    const transport = serverWith(true);
    const feed = new (class extends FakeFeed {
      override async start(): Promise<void> {
        throw new Error('auth/invalid-custom-token');
      }
    })();
    const consoleError = vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const auth = authOver(transport, { live: liveRoutes, feed });
    const session = await firstValueFrom(auth.checkUserSession());
    expect(session.authenticated).toBe(true);
    expect(auth.authenticated()).toBe(true);
    expect(TestBed.inject(RESOURCE_CLIENT).live.active).toBe(false);
    expect(consoleError).toHaveBeenCalledTimes(1);
    consoleError.mockRestore();
  });
});

describe('AuthService under a forced password change', () => {
  afterEach(() => {
    passwordChangeRequired = false;
  });

  it('an authenticated answer carrying the mark loads nothing, and the first check after the change loads the digest, the domains and the set', async () => {
    passwordChangeRequired = true;
    const transport = serverWith(true);
    const auth = authOver(transport);
    const marked = await firstValueFrom(auth.checkUserSession());
    expect(marked.passwordChangeRequired).toBe(true);
    expect(auth.authenticated()).toBe(true);
    expect(auth.sessionInfo().passwordChangeRequired).toBe(true);
    expect(transport.requests.map((r) => r.url)).toEqual(['/api/user/session']);

    passwordChangeRequired = false;
    const changed = await firstValueFrom(auth.checkUserSession());
    expect(changed.passwordChangeRequired).toBe(false);
    expect(transport.requests.map((r) => r.url).slice(1)).toEqual([
      '/api/user/session',
      '/api/permission-digest',
      '/api/user-domains',
      '/api/features',
    ]);
    expect(auth.featureEnabled('debriefs')).toBe(true);
  });
});

describe("AuthService, an accepted invitation's tenant", () => {
  // The server names the tenant an accepted invitation seated the person in on the first
  // session read after the acceptance and on no later one; the service keeps it until the
  // person has landed, or the session ends.
  const sessionOf = (answer: () => Record<string, unknown>): ScriptedTransport =>
    scriptedTransport((request) =>
      request.url === '/api/user/session' && request.method === 'GET'
        ? { status: 200, body: answer() }
        : serverWith(true)(request),
    );

  it('keeps the tenant the first session read named through a later read that names none, until the person has landed', async () => {
    let answer: Record<string, unknown> = { authenticated: true, invitedTenant: 't-2' };
    const auth = authOver(sessionOf(() => answer));
    expect(auth.invitedTenant()).toBe('');
    await firstValueFrom(auth.checkUserSession());
    expect(auth.invitedTenant()).toBe('t-2');

    answer = { authenticated: true };
    await firstValueFrom(auth.checkUserSession());
    expect(auth.invitedTenant()).toBe('t-2');

    auth.invitationLanded();
    expect(auth.invitedTenant()).toBe('');
  });

  it('forgets the tenant when the session ends: an unauthenticated answer, and a logout', async () => {
    let answer: Record<string, unknown> = { authenticated: true, invitedTenant: 't-2' };
    const auth = authOver(sessionOf(() => answer));
    await firstValueFrom(auth.checkUserSession());
    answer = { authenticated: false };
    await firstValueFrom(auth.checkUserSession());
    expect(auth.invitedTenant()).toBe('');

    answer = { authenticated: true, invitedTenant: 't-2' };
    await firstValueFrom(auth.checkUserSession());
    expect(auth.invitedTenant()).toBe('t-2');
    await firstValueFrom(auth.logout());
    expect(auth.invitedTenant()).toBe('');
  });

  // The sign-in page loads the address a provider's sign-in returns to after the session
  // read that named the tenant, which starts the application again: the page carries the
  // tenant across the load in the tab's session storage, and the next page's service takes
  // it at its first read. "The next page" is another service over the same tab's storage.
  describe('across a page load', () => {
    beforeEach(() => sessionStorage.clear());
    afterEach(() => sessionStorage.clear());

    const carriedKey = 'impulse-invited:/';
    const record = (): unknown => {
      const kept = sessionStorage.getItem(carriedKey);
      return kept === null ? null : JSON.parse(kept);
    };
    /** The service of the page the load starts, whose session read answers as given. */
    const nextPage = (answer: () => Record<string, unknown>): AuthService => {
      TestBed.resetTestingModule();
      return authOver(sessionOf(answer));
    };
    /** A page whose first session read named the tenant for gale, and which carried it across its load. */
    const carriedBy = async (tenant: string): Promise<void> => {
      const auth = authOver(sessionOf(() => ({ authenticated: true, username: 'gale', invitedTenant: tenant })));
      await firstValueFrom(auth.checkUserSession());
      auth.carryInvitedTenant();
    };

    it("is taken by the next page's first read of the same person's session, which leaves nothing in the tab", async () => {
      let answer: Record<string, unknown> = { authenticated: true, username: 'gale', invitedTenant: 't-2' };
      const auth = authOver(sessionOf(() => answer));
      await firstValueFrom(auth.checkUserSession());
      auth.carryInvitedTenant();
      expect(record()).toEqual({ username: 'gale', tenant: 't-2' });
      // A read of the page that carried it, made before the browser leaves, leaves it: that
      // page looked once, at its own first read.
      answer = { authenticated: true, username: 'gale' };
      await firstValueFrom(auth.checkUserSession());
      expect(record()).toEqual({ username: 'gale', tenant: 't-2' });

      const next = nextPage(() => ({ authenticated: true, username: 'gale' }));
      expect(next.invitedTenant()).toBe('');
      await firstValueFrom(next.checkUserSession());
      expect(next.invitedTenant()).toBe('t-2');
      expect(record()).toBeNull();
    });

    it('is used once: the person lands, and a third page finds nothing', async () => {
      await carriedBy('t-2');
      const next = nextPage(() => ({ authenticated: true, username: 'gale' }));
      await firstValueFrom(next.checkUserSession());
      expect(next.invitedTenant()).toBe('t-2');
      next.invitationLanded();
      expect(next.invitedTenant()).toBe('');

      const third = nextPage(() => ({ authenticated: true, username: 'gale' }));
      await firstValueFrom(third.checkUserSession());
      expect(third.invitedTenant()).toBe('');
    });

    it("is dropped for another person's session", async () => {
      await carriedBy('t-2');
      const next = nextPage(() => ({ authenticated: true, username: 'reyes' }));
      await firstValueFrom(next.checkUserSession());
      expect(next.invitedTenant()).toBe('');
      expect(record()).toBeNull();
    });

    it('is dropped when the first read finds no session, and a later read does not look again', async () => {
      await carriedBy('t-2');
      // The answer names her, so that it is the missing session alone that drops the record.
      let answer: Record<string, unknown> = { authenticated: false, username: 'gale' };
      const next = nextPage(() => answer);
      await firstValueFrom(next.checkUserSession());
      expect(next.invitedTenant()).toBe('');
      expect(record()).toBeNull();

      // A record that is in the tab at a later read is not looked for: the service looked once.
      sessionStorage.setItem(carriedKey, JSON.stringify({ username: 'gale', tenant: 't-2' }));
      answer = { authenticated: true, username: 'gale' };
      await firstValueFrom(next.checkUserSession());
      expect(next.invitedTenant()).toBe('');
      expect(record()).toEqual({ username: 'gale', tenant: 't-2' });
    });

    it('waits for the first read that answers: one that fails leaves the record for the next', async () => {
      await carriedBy('t-2');
      TestBed.resetTestingModule();
      let down = true;
      const answering = sessionOf(() => ({ authenticated: true, username: 'gale' }));
      const next = authOver(
        scriptedTransport((request) => (down ? { status: 502, body: undefined } : answering(request))),
      );
      await expect(firstValueFrom(next.checkUserSession())).rejects.toBeDefined();
      expect(next.invitedTenant()).toBe('');
      expect(record()).toEqual({ username: 'gale', tenant: 't-2' });

      down = false;
      await firstValueFrom(next.checkUserSession());
      expect(next.invitedTenant()).toBe('t-2');
      expect(record()).toBeNull();
    });

    it("is dropped, and not carried, once another person's session stands on the page that read it", async () => {
      let answer: Record<string, unknown> = { authenticated: true, username: 'gale', invitedTenant: 't-2' };
      const auth = authOver(sessionOf(() => answer));
      await firstValueFrom(auth.checkUserSession());
      expect(auth.invitedTenant()).toBe('t-2');

      // Somebody else signs in over her session on the same page: no read between them
      // says that hers ended.
      answer = { authenticated: true, username: 'reyes' };
      await firstValueFrom(auth.checkUserSession());
      expect(auth.invitedTenant()).toBe('');
      auth.carryInvitedTenant();
      expect(sessionStorage.length).toBe(0);
    });

    it("is kept under the application's own key: another application on the origin neither takes nor removes it", async () => {
      const portal = (answer: () => Record<string, unknown>): AuthService => {
        TestBed.resetTestingModule();
        TestBed.configureTestingModule({ providers: [{ provide: BASE_URL, useValue: '/portal/' }] });
        return authOver(sessionOf(answer));
      };
      const carrying = portal(() => ({ authenticated: true, username: 'gale', invitedTenant: 't-2' }));
      await firstValueFrom(carrying.checkUserSession());
      carrying.carryInvitedTenant();
      expect(sessionStorage.getItem('impulse-invited:/portal/')).toBe(
        JSON.stringify({ username: 'gale', tenant: 't-2' }),
      );
      expect(record()).toBeNull();

      // The application at the root reads her session first, in the same tab.
      const other = nextPage(() => ({ authenticated: true, username: 'gale' }));
      await firstValueFrom(other.checkUserSession());
      expect(other.invitedTenant()).toBe('');
      expect(sessionStorage.getItem('impulse-invited:/portal/')).not.toBeNull();

      const next = portal(() => ({ authenticated: true, username: 'gale' }));
      await firstValueFrom(next.checkUserSession());
      expect(next.invitedTenant()).toBe('t-2');
      expect(sessionStorage.length).toBe(0);
    });

    it('is dropped for an impersonated session', async () => {
      await carriedBy('t-2');
      const next = nextPage(() => ({
        authenticated: true,
        username: 'gale',
        impersonation: { actor: 'admin', principalKind: 'user', principal: 'gale' },
      }));
      await firstValueFrom(next.checkUserSession());
      expect(next.invitedTenant()).toBe('');
      expect(record()).toBeNull();
    });

    it('gives way to a tenant the read names itself: the newer acceptance', async () => {
      await carriedBy('t-2');
      const next = nextPage(() => ({ authenticated: true, username: 'gale', invitedTenant: 't-3' }));
      await firstValueFrom(next.checkUserSession());
      expect(next.invitedTenant()).toBe('t-3');
      expect(record()).toBeNull();
    });

    it('carries nothing where no tenant is held, and a browser that refuses the storage carries nothing and throws nothing', async () => {
      const auth = authOver(sessionOf(() => ({ authenticated: true, username: 'gale' })));
      await firstValueFrom(auth.checkUserSession());
      auth.carryInvitedTenant();
      expect(sessionStorage.length).toBe(0);

      const refuse = (): never => {
        throw new DOMException('The storage is blocked.', 'SecurityError');
      };
      const write = vi.spyOn(Storage.prototype, 'setItem').mockImplementation(refuse);
      const read = vi.spyOn(Storage.prototype, 'getItem').mockImplementation(refuse);
      try {
        const refusing = nextPage(() => ({ authenticated: true, username: 'gale', invitedTenant: 't-2' }));
        await firstValueFrom(refusing.checkUserSession());
        expect(refusing.invitedTenant()).toBe('t-2');
        expect(() => refusing.carryInvitedTenant()).not.toThrow();

        const next = nextPage(() => ({ authenticated: true, username: 'gale' }));
        await firstValueFrom(next.checkUserSession());
        expect(next.invitedTenant()).toBe('');
      } finally {
        write.mockRestore();
        read.mockRestore();
      }
    });

    it('removes a record that does not parse, and ignores it', async () => {
      sessionStorage.setItem(carriedKey, '{"username": "gale", "tenant"');
      const next = authOver(sessionOf(() => ({ authenticated: true, username: 'gale' })));
      await firstValueFrom(next.checkUserSession());
      expect(next.invitedTenant()).toBe('');
      expect(sessionStorage.getItem(carriedKey)).toBeNull();
    });
  });
});

describe('AuthService feature flags', () => {
  beforeEach(() => {
    enabledFeatures = ['debriefs'];
  });

  it('loads the enabled set beside the digest and the domains once the session first authenticates, and answers from it', async () => {
    const transport = serverWith(true);
    const auth = authOver(transport);
    expect(auth.featureEnabled('debriefs')).toBe(false);
    expect(auth.enabledFeatures().size).toBe(0);

    await firstValueFrom(auth.checkUserSession());
    TestBed.tick();
    expect(transport.requests.map((r) => r.url)).toEqual([
      '/api/user/session',
      '/api/permission-digest',
      '/api/user-domains',
      '/api/features',
    ]);
    expect(auth.featureEnabled('debriefs')).toBe(true);
    expect(auth.featureEnabled('manifests')).toBe(false);
    expect(auth.featureEnabled(undefined)).toBe(true);
    expect([...auth.enabledFeatures()]).toEqual(['debriefs']);

    // A keepalive leaves the set alone.
    await firstValueFrom(auth.checkUserSession());
    expect(transport.requests.filter((r) => r.url === '/api/features')).toHaveLength(1);
  });

  it('logout forgets the enabled set', async () => {
    const auth = authOver(serverWith(true));
    await firstValueFrom(auth.checkUserSession());
    TestBed.tick();
    expect(auth.featureEnabled('debriefs')).toBe(true);
    await firstValueFrom(auth.logout());
    TestBed.tick();
    expect(auth.featureEnabled('debriefs')).toBe(false);
    expect(TestBed.inject(RESOURCE_CLIENT).features.loaded).toBe(false);
  });

  it('an unauthenticated answer forgets the enabled set', async () => {
    let authenticated = true;
    const transport = scriptedTransport((request) =>
      request.url === '/api/user/session' ? { status: 200, body: { authenticated } } : serverWith(true)(request),
    );
    const auth = authOver(transport);
    await firstValueFrom(auth.checkUserSession());
    TestBed.tick();
    expect(auth.featureEnabled('debriefs')).toBe(true);

    authenticated = false;
    await firstValueFrom(auth.checkUserSession());
    TestBed.tick();
    expect(auth.featureEnabled('debriefs')).toBe(false);
  });

  it('refreshFeatures reloads the set, and a flip elsewhere is seen only then', async () => {
    const transport = serverWith(true);
    const auth = authOver(transport);
    await firstValueFrom(auth.checkUserSession());
    TestBed.tick();
    enabledFeatures = ['debriefs', 'manifests'];
    expect(auth.featureEnabled('manifests')).toBe(false);

    expect(await firstValueFrom(auth.refreshFeatures())).toEqual(['debriefs', 'manifests']);
    TestBed.tick();
    expect(auth.featureEnabled('manifests')).toBe(true);
  });

  it('ensureFeature loads the set first when it has not loaded, and answers false without a name requirement only when a name is given', async () => {
    const transport = serverWith(true);
    const auth = authOver(transport);
    expect(await firstValueFrom(auth.ensureFeature('debriefs'))).toBe(true);
    expect(await firstValueFrom(auth.ensureFeature('manifests'))).toBe(false);
    expect(await firstValueFrom(auth.ensureFeature(undefined))).toBe(true);
    expect(transport.requests.map((r) => r.url)).toEqual(['/api/features']);
  });

  it('an API that serves no feature flags loads the digest and the domains alone, and every flag answers off', async () => {
    const transport = serverWith(true);
    const warnings: string[] = [];
    const auth = authOver(transport, {
      api: { ...descriptor, features: undefined },
      warn: (message) => warnings.push(message),
    });
    const session = await firstValueFrom(auth.checkUserSession());
    TestBed.tick();
    expect(session.authenticated).toBe(true);
    expect(transport.requests.map((r) => r.url)).toEqual([
      '/api/user/session',
      '/api/permission-digest',
      '/api/user-domains',
    ]);
    expect(auth.featureEnabled('debriefs')).toBe(false);
    expect(auth.enabledFeatures().size).toBe(0);
    expect(await firstValueFrom(auth.ensureFeature('debriefs'))).toBe(false);
    expect(await firstValueFrom(auth.refreshFeatures())).toEqual([]);
    expect(transport.requests.filter((r) => r.url === '/api/features')).toHaveLength(0);
    expect(TestBed.inject(RESOURCE_CLIENT).features.loaded).toBe(false);
    // The two asks of debriefs announced it once between them; the refresh announced every flag.
    expect(warnings).toEqual([noFeaturesRouteWarning('debriefs'), noFeaturesRouteWarning()]);
  });

  it('the gates announce an API that serves no feature flags once per flag, through the client warn hook', async () => {
    const warnings: string[] = [];
    const auth = authOver(serverWith(true), {
      api: { ...descriptor, features: undefined },
      warn: (message) => warnings.push(message),
    });
    await firstValueFrom(auth.checkUserSession());
    TestBed.tick();
    // Sign-in skipped the load and said nothing: no page has asked yet.
    expect(warnings).toEqual([]);

    expect(auth.featureEnabled('debriefs')).toBe(false);
    expect(auth.featureEnabled('debriefs')).toBe(false);
    expect(await firstValueFrom(auth.ensureFeature('debriefs'))).toBe(false);
    expect(warnings).toEqual([noFeaturesRouteWarning('debriefs')]);
    expect(warnings[0]).toBe(
      'feature flag debriefs was asked of an API that serves no feature flags (the generated descriptor carries no features route): ' +
        'it answers off; regenerate the client API with a resource generator that emits the features route',
    );
  });

  it('the gates never announce anything on an API that serves feature flags', async () => {
    const warnings: string[] = [];
    const auth = authOver(serverWith(true), { warn: (message) => warnings.push(message) });
    expect(auth.featureEnabled('debriefs')).toBe(false);
    await firstValueFrom(auth.checkUserSession());
    TestBed.tick();
    expect(auth.featureEnabled('debriefs')).toBe(true);
    expect(auth.featureEnabled('manifests')).toBe(false);
    expect(await firstValueFrom(auth.ensureFeature('manifests'))).toBe(false);
    expect(await firstValueFrom(auth.refreshFeatures())).toEqual(['debriefs']);
    expect(warnings).toEqual([]);
  });

  it('a features route that fails leaves the session authenticated and every flag off', async () => {
    const transport = scriptedTransport((request) =>
      request.url === '/api/features' ? { status: 503, body: { message: 'unavailable' } } : serverWith(true)(request),
    );
    const auth = authOver(transport);
    const session = await firstValueFrom(auth.checkUserSession());
    TestBed.tick();
    expect(session.authenticated).toBe(true);
    expect(auth.authenticated()).toBe(true);
    expect(auth.featureEnabled('debriefs')).toBe(false);
    expect(await firstValueFrom(auth.refreshFeatures())).toEqual([]);
  });
});

describe('AuthService and a digest that could not be read', () => {
  // A read that fails is no answer: nothing is cached for the scope, the reader is told,
  // and the scope is unread until a read answers. It is never taken for a person who
  // holds nothing, which is what an empty digest says.
  const anvil = 'a1111111-1111-4111-8111-111111111111' as Domain;
  const missions = 'Missions' as Resource;
  const lists: PermissionScope = { resource: missions, permission: ListPermission };
  const holds: PermissionDigest = { Missions: { List: 'granted' } };
  /** The status each digest answers with, global and Anvil's; a spec changes it between reads. */
  const serving = (status: { global: number; anvil: number }): { transport: ScriptedTransport; asked: string[] } => {
    const asked: string[] = [];
    const answer = (code: number): { status: number; body: unknown } =>
      code === 200 ? { status: 200, body: holds } : { status: code, body: { message: 'no answer' } };
    const transport = scriptedTransport((request) => {
      asked.push(request.url);
      switch (request.url) {
        case '/api/user/session':
          return { status: 200, body: { authenticated: true } };
        case '/api/permission-digest':
          return answer(status.global);
        case `/api/permission-digest?domain=${anvil}`:
          return answer(status.anvil);
        case '/api/user-domains':
          return { status: 200, body: [{ domain: anvil, name: 'Anvil' }] };
        case '/api/features':
          return { status: 200, body: { enabled: [] } };
        default:
          return { status: 404, body: { message: `unscripted ${request.url}` } };
      }
    });
    return { transport, asked };
  };
  const globalReads = (asked: string[]): number => asked.filter((url) => url === '/api/permission-digest').length;

  it('loadDigest errors where the read fails, and the scope is unread until a read answers', async () => {
    const status = { global: 200, anvil: 500 };
    const auth = authOver(serving(status).transport);

    await expect(firstValueFrom(auth.loadDigest(anvil))).rejects.toBeDefined();
    expect(auth.hasDigest(anvil)).toBe(false);
    expect(auth.digestUnread(anvil)).toBe(true);
    // The scope outside every tenant was not asked: nothing says it is unread.
    expect(auth.digestUnread()).toBe(false);

    status.anvil = 200;
    await expect(firstValueFrom(auth.loadDigest(anvil))).resolves.toEqual(holds);
    expect(auth.digestUnread(anvil)).toBe(false);
    expect(auth.hasPermission({ ...lists, domain: anvil })).toBe(true);
  });

  it('loadDigest errors for a tenant the server refuses, which is an answer and not an unread scope', async () => {
    const auth = authOver(serving({ global: 200, anvil: 404 }).transport);

    await expect(firstValueFrom(auth.loadDigest(anvil))).rejects.toBeDefined();
    expect(auth.hasDigest(anvil)).toBe(false);
    expect(auth.digestUnread(anvil)).toBe(false);
  });

  it('ensurePermission errors where the read fails, and answers false for a tenant the server refuses', async () => {
    const status = { global: 500, anvil: 404 };
    const auth = authOver(serving(status).transport);

    await expect(firstValueFrom(auth.ensurePermission(lists))).rejects.toBeDefined();
    expect(auth.digestUnread()).toBe(true);
    status.global = 200;
    await expect(firstValueFrom(auth.ensurePermission(lists))).resolves.toBe(true);
    expect(auth.digestUnread()).toBe(false);

    // A tenant the server refuses is not there for this session: the answer is no.
    await expect(firstValueFrom(auth.ensurePermission({ ...lists, domain: anvil }))).resolves.toBe(false);
  });

  it('leaves the scope outside every tenant unread where the read at sign-in fails, and the next check reads again', async () => {
    const status = { global: 500, anvil: 200 };
    const { transport, asked } = serving(status);
    const auth = authOver(transport);

    await expect(firstValueFrom(auth.checkUserSession())).resolves.toMatchObject({ authenticated: true });
    expect(auth.authenticated()).toBe(true);
    expect(auth.hasDigest()).toBe(false);
    expect(auth.digestUnread()).toBe(true);

    status.global = 200;
    await firstValueFrom(auth.checkUserSession());
    expect(globalReads(asked)).toBe(2);
    expect(auth.digestUnread()).toBe(false);
    expect(auth.hasPermission(lists)).toBe(true);

    // A check of a session whose digest is held reads nothing again.
    await firstValueFrom(auth.checkUserSession());
    expect(globalReads(asked)).toBe(2);
  });

  it('forgets what was unread when the session ends', async () => {
    const status = { global: 500, anvil: 200 };
    const auth = authOver(serving(status).transport);

    await firstValueFrom(auth.checkUserSession());
    expect(auth.digestUnread()).toBe(true);
    await firstValueFrom(auth.logout());
    expect(auth.digestUnread()).toBe(false);
  });
});

describe('AuthService and a tenant list that could not be read', () => {
  // A read of the person's list of tenants that fails is no answer: the reader is told,
  // and the list is unread until a read answers. It is never taken for a person who is
  // in no tenant, which is what an empty list says.
  const anvil = 'a1111111-1111-4111-8111-111111111111' as Domain;
  /** The status the list answers with; a spec changes it between reads. */
  const serving = (status: { list: number }): { transport: ScriptedTransport; asked: string[] } => {
    const asked: string[] = [];
    const transport = scriptedTransport((request) => {
      asked.push(request.url);
      switch (request.url) {
        case '/api/user/session':
          return { status: 200, body: { authenticated: true } };
        case '/api/permission-digest':
          return { status: 200, body: {} };
        case '/api/user-domains':
          return status.list === 200
            ? { status: 200, body: [{ domain: anvil, name: 'Anvil' }] }
            : { status: status.list, body: { message: 'no answer' } };
        case '/api/features':
          return { status: 200, body: { enabled: [] } };
        default:
          return { status: 404, body: { message: `unscripted ${request.url}` } };
      }
    });
    return { transport, asked };
  };
  const listReads = (asked: string[]): number => asked.filter((url) => url === '/api/user-domains').length;

  it('says nothing of a list that has not been read: not known, and not unread', () => {
    const auth = authOver(serving({ list: 200 }).transport);

    expect(auth.hasDomains()).toBe(false);
    expect(auth.domainsUnread()).toBe(false);
  });

  it('loadDomains errors where the read fails, with no empty list in its stead, and the list is unread until a read answers', async () => {
    const status = { list: 500 };
    const auth = authOver(serving(status).transport);

    await expect(firstValueFrom(auth.loadDomains())).rejects.toBeDefined();
    expect(auth.hasDomains()).toBe(false);
    expect(auth.domainsUnread()).toBe(true);

    status.list = 200;
    await expect(firstValueFrom(auth.loadDomains())).resolves.toEqual([anvil]);
    expect(auth.hasDomains()).toBe(true);
    expect(auth.domainsUnread()).toBe(false);
    expect(auth.domains()).toEqual([anvil]);
  });

  it('keeps the list it read before where a later read fails, and is not unread', async () => {
    const status = { list: 200 };
    const auth = authOver(serving(status).transport);

    await firstValueFrom(auth.loadDomains());
    status.list = 500;
    await expect(firstValueFrom(auth.loadDomains())).rejects.toBeDefined();
    expect(auth.domains()).toEqual([anvil]);
    expect(auth.domainsUnread()).toBe(false);

    // Reading everything again swallows the failure and keeps the list too.
    await firstValueFrom(auth.refreshPermissions());
    expect(auth.domains()).toEqual([anvil]);
  });

  it('leaves the list unread where the read at sign-in fails, and the next check reads again', async () => {
    const status = { list: 500 };
    const { transport, asked } = serving(status);
    const auth = authOver(transport);

    await expect(firstValueFrom(auth.checkUserSession())).resolves.toMatchObject({ authenticated: true });
    expect(auth.authenticated()).toBe(true);
    expect(auth.hasDomains()).toBe(false);
    expect(auth.domainsUnread()).toBe(true);

    status.list = 200;
    await firstValueFrom(auth.checkUserSession());
    expect(listReads(asked)).toBe(2);
    expect(auth.domainsUnread()).toBe(false);
    expect(auth.domains()).toEqual([anvil]);
  });

  it('forgets that the list was unread when the session ends', async () => {
    const auth = authOver(serving({ list: 500 }).transport);

    await firstValueFrom(auth.checkUserSession());
    expect(auth.domainsUnread()).toBe(true);
    await firstValueFrom(auth.logout());
    expect(auth.domainsUnread()).toBe(false);
  });
});
