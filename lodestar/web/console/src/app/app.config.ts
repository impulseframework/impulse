import { withXsrfConfiguration } from '@angular/common/http';
import { ApplicationConfig, inject, Injector } from '@angular/core';
import { createApi } from '@app/service/zz_gen_api';
import { methodMeta } from '@app/service/zz_gen_methods';
import { resourceMeta } from '@app/service/zz_gen_resources';
import { provideApplication } from '@impulseframework/resource-angular/application';
import { AuthService } from '@impulseframework/resource-angular/auth-service';
import {
  IDLE_KEEPALIVE_DURATION,
  IDLE_LOGOUT_ACTION,
  IDLE_SESSION_DURATION,
  IDLE_WARNING_DURATION,
} from '@impulseframework/resource-angular/types';
import { provideTheme } from '@impulseframework/resource-angular/ui-theme';
import { firestoreChangeFeed } from '@impulseframework/resource-firestore';
import { provideFrame } from '@impulseframework/resource-angular/auth-frame';
import { ImpersonationBannerComponent } from '@components/shared/impersonation-banner/impersonation-banner.component';
import { environment } from '@env';
import { appMenus, personMenu } from './app.menus';
import { routes } from './app.routes';
import { brandName, brandPalette } from './brand';

export const appConfig: ApplicationConfig = {
  providers: [
    // The wiring every browser application of the framework has, from what the console
    // alone knows; provideApplication says what it provides and in which order: the
    // client with its error handler, the router, HttpClient with the release header, the
    // date adapter and the animations, and the service worker with the update notice (the
    // console installs as a progressive web app, and a new build is picked up when the
    // person chooses Reload).
    //
    // Demonstrates: webapp.installable, webapp.update-notice.
    provideApplication({
      // The generated API client, with the metadata of its resources and its methods: on a
      // 401 (the session gone) it keeps the attempted URL in AuthService.redirectUrl and
      // returns the browser to the login page, and an ApiError nobody caught raises one
      // global notice in the server's words (a delete Spanner refuses on the Squadrons
      // page, say), while a refusal a page reports in place and a declared answer raise
      // none (the flight deck's CompleteMission 409, its 403 on an edit).
      //
      // Demonstrates: client.login-redirect, client.uncaught-notice.
      client: (options) => createApi({ baseUrl: environment.apiUrl, ...options }),
      resourceMeta,
      methodMeta,
      baseUrl: environment.baseUrl,
      apiUrl: environment.apiUrl,
      // The release this build was made from, as the build stamped it (APP_VERSION, from
      // the VERSION the image's browser stage carries; 'dev' for a local build): the server
      // answers releases from the console outlet's oldest answered up to its own and
      // refuses the rest with 412, which the update service turns into a reload onto the
      // current build.
      //
      // Demonstrates: api.version-refusal.
      version: APP_VERSION,
      routes,
      // The change feed the live pages listen through: the Firestore feed from its own
      // package, so the client stays free of the SDK. A page is live only when its config
      // says so (the Ships page); the provider alone makes nothing live.
      //
      // Demonstrates: live.pages.
      changeFeed: () => firestoreChangeFeed(),
      // The XSRF cookie is the crew auth's (pkg/auth/crew, XSRFCookie): HttpClient echoes it
      // in the X-XSRF-TOKEN header on every mutating request, and the server verifies the echo.
      httpFeatures: [withXsrfConfiguration({ cookieName: 'crew-xsrf' })],
    }),
    // The frame every signed-in page sits in, drawn by the library: Lodestar's name, the
    // place the page is in with the way to another (Headquarters, the place outside every
    // sector, and each sector by name), the menus of the menu file (app.menus.ts), Help,
    // and the person's own menu, with the impersonation banner above the bar while the
    // session views through another person's eyes. The sector the URL names is the tenant
    // the library's pages work in (the frame provides RESOURCE_DOMAIN from it), exactly as
    // the hand-written decks do through SectorService. The person's own menu carries the
    // console's entries of it (personMenu) after Your API keys.
    //
    // Demonstrates: frame.place-switcher.
    provideFrame({
      name: brandName,
      home: 'dashboard',
      outside: { label: 'Headquarters', icon: 'apartment' },
      menus: appMenus,
      person: personMenu,
      banner: ImpersonationBannerComponent,
    }),
    // The idle session is the application's to configure. The three durations come from
    // the build's environment (environment.ts shortens them for development); the warning
    // is the library's notice over the page, which any activity ends, so the console adds
    // no button for it; and the idle logout ends the
    // server session before the service moves to the login page, so the sign-out is real
    // and not a stale cookie; a session the server already ended answers 401 there, which
    // is the same outcome. The hook resolves the service when it runs, not when the token
    // is built.
    //
    // Demonstrates: idle.configured.
    { provide: IDLE_SESSION_DURATION, useValue: environment.idle.sessionSeconds },
    { provide: IDLE_WARNING_DURATION, useValue: environment.idle.warningSeconds },
    { provide: IDLE_KEEPALIVE_DURATION, useValue: environment.idle.keepAliveSeconds },
    {
      provide: IDLE_LOGOUT_ACTION,
      useFactory: (): (() => void) => {
        const injector = inject(Injector);
        return (): void => {
          injector
            .get(AuthService)
            .logout()
            .subscribe({ error: (): void => undefined });
        };
      },
    },
    // The look the person chose, light, dark or as their device is set, and one of the
    // palettes named here, the first read from ./brand, the ids of theme.scss's palette map
    // in the same order, applied before the first page renders, remembered in the browser
    // and kept with the person's account, so it follows them to another device (the frame
    // writes it there); Appearance in the person's menu is where they choose.
    //
    // Demonstrates: webapp.theme-choice.
    provideTheme({
      palettes: [brandPalette, { id: 'workspace', label: 'Workspace' }, { id: 'violet', label: 'Violet' }],
    }),
  ],
};
