import { HttpFeature, HttpFeatureKind, provideHttpClient, withInterceptors } from '@angular/common/http';
import { EnvironmentProviders, inject, isDevMode, Provider, provideEnvironmentInitializer } from '@angular/core';
import { provideNativeDateAdapter } from '@angular/material/core';
import { provideAnimationsAsync } from '@angular/platform-browser/animations/async';
import { provideRouter, RouterFeatures, Routes, withComponentInputBinding, withRouterConfig } from '@angular/router';
import { provideServiceWorker } from '@angular/service-worker';
import { ChangeFeed, ClientBase, Meta, Method } from '@impulseframework/resource';
import { IdleService } from '@impulseframework/resource-angular/auth-idle-service';
import {
  apiVersionInterceptor,
  provideResourceClient,
  ResourceClientOptions,
} from '@impulseframework/resource-angular/resource-client';
import {
  API_URL,
  API_VERSION,
  BASE_URL,
  CHANGE_FEED,
  IDLE_WATCH,
  METHOD_META,
  Resource,
  RESOURCE_META,
  ResourceMeta,
} from '@impulseframework/resource-angular/types';
import { provideAppUpdate } from '@impulseframework/resource-angular/ui-app-update';

/** What provideApplication takes: what the application alone knows of its wiring. */
export interface ApplicationOptions {
  /** The generated client's factory, as provideResourceClient takes it. */
  client: (options: ResourceClientOptions) => ClientBase;
  /**
   * The generated metadata of the resources and of the methods, as the generated client
   * declares them (zz_gen_resources.ts, zz_gen_methods.ts).
   */
  resourceMeta: (resource: Resource) => ResourceMeta;
  methodMeta: (method: Method) => Meta;
  /** Where the application is served, and where its API answers. */
  baseUrl: string;
  apiUrl: string;
  /** The release this build was made from. */
  version: string;
  /** The application's routes, and router features beside the two the function sets. */
  routes: Routes;
  routerFeatures?: RouterFeatures[];
  /**
   * HttpClient features beside the version interceptor: the XSRF cookie of the auth the
   * application signs in to (withXsrfConfiguration), and any other.
   */
  httpFeatures?: HttpFeature<HttpFeatureKind>[];
  /** The change feed the live pages listen through; with none no page is live. */
  changeFeed?: () => ChangeFeed;
  /** Whether the application signs people out when they stop using it; true where it is left out. */
  idleWatch?: boolean;
}

/**
 * The wiring every browser application of the framework has, from what the application
 * alone knows (ApplicationOptions): the generated client and its metadata, where the
 * application is served and where its API answers, its release, the router, HttpClient,
 * the date adapter and the animations, the service worker with the update notice, and the
 * idle watch, in the order they must stand in. The application's frame (provideFrame) and
 * its theme (provideTheme) follow it in the application's own list. Each provider it makes
 * is a function of its own, still exported: an application that needs another list writes
 * it from them. FRONTEND_LOGIN_PATH and SESSION_PATH keep their tokens' own defaults
 * (`/login`, `user/session`); an application with another value provides the token itself.
 */
export function provideApplication(options: ApplicationOptions): (Provider | EnvironmentProviders)[] {
  return [
    { provide: RESOURCE_META, useValue: options.resourceMeta },
    { provide: METHOD_META, useValue: options.methodMeta },
    { provide: BASE_URL, useValue: options.baseUrl },
    { provide: API_URL, useValue: options.apiUrl },
    // The release this build was made from. The client sends it in X-Api-Version with every
    // request; the server answers releases from the outlet's oldest answered up to its own
    // and refuses the rest with 412, which the update provider below turns into a reload
    // onto the current build. A dev build sends no header and is never refused.
    { provide: API_VERSION, useValue: options.version },
    // The generated API client: one typed surface over every route, one permission cache
    // for the app's pages and the library's guard, directive, and forms. The library hands
    // the factory the options it owns and the application spreads them beside its own
    // baseUrl: the transport over HttpClient, which counts each request as activity, and
    // the error hook, which on a 401 returns the browser to the login page with the
    // attempted URL kept. With the client comes the ErrorHandler: an ApiError nobody caught
    // raises one global notice in the server's words, and a refusal a page reports in place
    // raises none. The one HTTP interceptor, registered below, adds the release header to
    // the application's own HttpClient calls.
    ...provideResourceClient(options.client),
    // The change feed the live pages listen through. AuthService starts the client's live
    // session with it once the session is authenticated, fetching the tab's identity from
    // the API's token route, and stops it at logout, unsubscribing everything and revoking
    // the identity before the session itself is logged out. With the feed provided, every
    // list and record page on a table-backed resource is live (the generated metadata says
    // the resource's changes are published); live: false on a page's view configuration
    // opts it out.
    ...(options.changeFeed ? [{ provide: CHANGE_FEED, useFactory: options.changeFeed }] : []),
    provideRouter(
      options.routes,
      withComponentInputBinding(),
      withRouterConfig({ paramsInheritanceStrategy: 'always' }),
      ...(options.routerFeatures ?? []),
    ),
    // The date adapter and the animations as standalone providers: the animations module,
    // imported through the module-to-providers bridge, carried the browser module's
    // providers, whose default ErrorHandler replaced the one provideResourceClient registers
    // above, and the adapter refuses to start that way.
    provideNativeDateAdapter(),
    provideAnimationsAsync(),
    // The version interceptor adds X-Api-Version to the application's own same-origin
    // HttpClient calls, as the client does to its own; the application's features follow
    // it (the XSRF cookie its auth names).
    provideHttpClient(withInterceptors([apiVersionInterceptor]), ...(options.httpFeatures ?? [])),
    // The service worker that installs the application and keeps an open tab on the build
    // it loaded through a release: the worker keeps that build's files, so a lazy chunk
    // still loads after a deploy, and the new build is picked up when the person chooses.
    // Off in dev mode, where the dev server emits no worker; registered once the
    // application is stable or thirty seconds after start, whichever comes first. The
    // update provider starts the library's update service: one persistent notice with
    // Reload when a new build is ready, and the server's build picked up when the server
    // refuses this one's release.
    provideServiceWorker('ngsw-worker.js', { enabled: !isDevMode(), registrationStrategy: 'registerWhenStable:30000' }),
    provideAppUpdate(),
    // The idle watch, unless the application says idleWatch: false: it starts with the
    // application, on every page, and the library's login component stops it while its page
    // shows and starts it again when a person has signed in (IDLE_WATCH).
    ...(options.idleWatch === false
      ? []
      : [{ provide: IDLE_WATCH, useValue: true }, provideEnvironmentInitializer(() => inject(IdleService).start())]),
  ];
}
