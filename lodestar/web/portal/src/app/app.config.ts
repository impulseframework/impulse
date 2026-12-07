import { withXsrfConfiguration } from '@angular/common/http';
import { ApplicationConfig } from '@angular/core';
import { createApi } from '@app/service/zz_gen_api';
import { methodMeta } from '@app/service/zz_gen_methods';
import { resourceMeta } from '@app/service/zz_gen_resources';
import { provideApplication } from '@impulseframework/resource-angular/application';
import { provideFrame } from '@impulseframework/resource-angular/auth-frame';
import { provideTheme } from '@impulseframework/resource-angular/ui-theme';
import { environment } from '@env';
import { routes } from './app.routes';
import { brandName } from './brand';

export const appConfig: ApplicationConfig = {
  providers: [
    // The wiring every browser application of the framework has, from what the portal
    // alone knows; provideApplication says what it provides and in which order. The
    // portal installs as a progressive web app, as the console does: the workspace's one
    // ngsw-config.json, whose patterns the build joins with this app's base href, so the
    // worker's scope is /portal/ and its API exclusion is /portal/api, which keeps the
    // directory login and its callback reaching the server; and the library's update
    // notice beside it. It has no change feed, so no page is live.
    //
    // Demonstrates: webapp.installable, webapp.update-notice.
    provideApplication({
      // The generated API client, with the metadata of its resources and its methods: on a
      // 401 it keeps the attempted URL in AuthService.redirectUrl and returns the browser to
      // the login page, which sends it back through the directory; an ApiError nobody
      // caught raises one global notice in the server's words.
      //
      // Demonstrates: client.login-redirect, client.uncaught-notice.
      client: (options) => createApi({ baseUrl: environment.apiUrl, ...options }),
      resourceMeta,
      methodMeta,
      baseUrl: environment.baseUrl,
      apiUrl: environment.apiUrl,
      // The release this build was made from, as the build stamped it (APP_VERSION; 'dev'
      // for a local build). The portal outlet declares no oldest answered release, so every
      // release that sends the header is answered up to the server's own.
      //
      // Demonstrates: api.version-refusal.
      version: APP_VERSION,
      routes,
      // The XSRF cookie is the members auth's (pkg/auth/members, XSRFCookie): HttpClient echoes
      // it in the X-XSRF-TOKEN header on every mutating request, and the server verifies the
      // echo.
      httpFeatures: [withXsrfConfiguration({ cookieName: 'members-xsrf' })],
    }),
    // The frame every signed-in page sits in, drawn by the library: the portal's name, the
    // sector the page is in with the way to the client's other sectors, Help, and the
    // person's own menu (Your account, Appearance and Sign out; the client signs in through
    // their company's directory, so the account page shows their account with nothing to change). The
    // portal has no menus of its own. The sector the URL names is the tenant the library's pages work in.
    provideFrame({ name: brandName, home: 'tracker', menus: [] }),
    // The look the person chose, light, dark or as their device is set, applied before
    // the first page renders, remembered in the browser and kept with the person's
    // account, so it follows them to another device (the frame writes it there);
    // Appearance in the person's menu is where they choose. The portal offers one palette
    // (theme.scss), so no palette is named here.
    provideTheme(),
  ],
};
