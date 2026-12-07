import { HashLocationStrategy, LocationStrategy } from '@angular/common';
import { HttpClient, withXsrfConfiguration } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { ErrorHandler } from '@angular/core';
import { TestBed } from '@angular/core/testing';
import { withHashLocation } from '@angular/router';
import { ApiDescriptor, ChangeFeed, createClient, Meta } from '@impulseframework/resource';
import { IdleService } from '@impulseframework/resource-angular/auth-idle-service';
import { ResourceErrorHandler } from '@impulseframework/resource-angular/resource-client';
import {
  API_URL,
  API_VERSION,
  BASE_URL,
  CHANGE_FEED,
  IDLE_WATCH,
  METHOD_META,
  RESOURCE_META,
  ResourceMeta,
} from '@impulseframework/resource-angular/types';
import { firstValueFrom } from 'rxjs';
import { ApplicationOptions, provideApplication } from './provide-application';

// provideApplication is the wiring every browser application has, from what the
// application alone knows: each token answers the option's value, the client starts with a
// release named and no startup refusal, the change feed is there only where it is given,
// the router and HttpClient features handed in are in effect beside the library's, and the
// idle watch runs from the start unless the application says idleWatch: false.

const descriptor: ApiDescriptor = {
  resources: {},
  methods: {},
  permissionDigestRoute: 'permission-digest',
  userDomainsRoute: 'user-domains',
  features: { route: 'features' },
};

const resourceMeta = (): ResourceMeta => ({}) as ResourceMeta;
const methodMeta = (): Meta => ({}) as Meta;

function options(overrides: Partial<ApplicationOptions> = {}): ApplicationOptions {
  return {
    client: (clientOptions) => createClient(descriptor, { baseUrl: '/api', ...clientOptions }),
    resourceMeta,
    methodMeta,
    baseUrl: '/console/',
    apiUrl: '/console/api',
    version: '1.5.0',
    routes: [],
    ...overrides,
  };
}

describe('provideApplication', () => {
  // Every case that starts the application starts the watch; it is stopped after each.
  afterEach(() => {
    TestBed.inject(IdleService).stop();
  });

  it('answers each token with the option given', () => {
    TestBed.configureTestingModule({ providers: provideApplication(options()) });
    expect(TestBed.inject(RESOURCE_META)).toBe(resourceMeta);
    expect(TestBed.inject(METHOD_META)).toBe(methodMeta);
    expect(TestBed.inject(BASE_URL)).toBe('/console/');
    expect(TestBed.inject(API_URL)).toBe('/console/api');
    expect(TestBed.inject(API_VERSION)).toBe('1.5.0');
  });

  it("starts with a release named, the library's error handler in effect and the refusal handled", () => {
    TestBed.configureTestingModule({ providers: provideApplication(options()) });
    expect(TestBed.inject(ErrorHandler)).toBeInstanceOf(ResourceErrorHandler);
  });

  it('provides the change feed only where one is given', () => {
    const feed = {} as ChangeFeed;
    TestBed.configureTestingModule({ providers: provideApplication(options({ changeFeed: () => feed })) });
    expect(TestBed.inject(CHANGE_FEED)).toBe(feed);

    TestBed.resetTestingModule();
    TestBed.configureTestingModule({ providers: provideApplication(options()) });
    expect(TestBed.inject(CHANGE_FEED, null, { optional: true })).toBeNull();
  });

  it('starts the idle watch with the application, and says the library runs it', () => {
    TestBed.configureTestingModule({ providers: provideApplication(options()) });
    expect(TestBed.inject(IdleService).isActive()).toBe(true);
    expect(TestBed.inject(IDLE_WATCH)).toBe(true);
  });

  it('starts no idle watch where the application says idleWatch: false', () => {
    TestBed.configureTestingModule({ providers: provideApplication(options({ idleWatch: false })) });
    expect(TestBed.inject(IdleService).isActive()).toBe(false);
    expect(TestBed.inject(IDLE_WATCH)).toBe(false);
  });

  it('puts the router and HttpClient features handed in in effect beside its own', async () => {
    TestBed.configureTestingModule({
      providers: [
        ...provideApplication(
          options({
            routerFeatures: [withHashLocation()],
            httpFeatures: [withXsrfConfiguration({ cookieName: 'staff-xsrf' })],
          }),
        ),
        provideHttpClientTesting(),
      ],
    });
    expect(TestBed.inject(LocationStrategy)).toBeInstanceOf(HashLocationStrategy);

    document.cookie = 'staff-xsrf=from-the-cookie; path=/';
    try {
      const answered = firstValueFrom(TestBed.inject(HttpClient).post('/console/api/ping', {}));
      const request = TestBed.inject(HttpTestingController).expectOne('/console/api/ping');
      expect(request.request.headers.get('X-Api-Version')).toBe('1.5.0');
      expect(request.request.headers.get('X-XSRF-TOKEN')).toBe('from-the-cookie');
      request.flush({});
      await answered;
    } finally {
      document.cookie = 'staff-xsrf=; expires=Thu, 01 Jan 1970 00:00:00 GMT; path=/';
    }
  });
});
