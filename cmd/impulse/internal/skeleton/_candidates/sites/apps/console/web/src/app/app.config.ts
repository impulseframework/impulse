import { withXsrfConfiguration } from '@angular/common/http';
import { ApplicationConfig } from '@angular/core';
import { createApi } from '@app/service/zz_gen_api';
import { methodMeta } from '@app/service/zz_gen_methods';
import { resourceMeta } from '@app/service/zz_gen_resources';
import { provideApplication } from '@impulseframework/resource-angular/application';
import { provideFrame } from '@impulseframework/resource-angular/auth-frame';
import { provideTheme } from '@impulseframework/resource-angular/ui-theme';
import { firestoreChangeFeed } from '@impulseframework/resource-firestore';
import { environment } from '@env';
import { appMenus } from './app.menus';
import { routes } from './app.routes';
import { brandName, brandPalette } from './brand';

export const appConfig: ApplicationConfig = {
  providers: [
    // The wiring every browser application of the framework has, from what this one
    // alone knows; provideApplication says what it provides and in which order.
    provideApplication({
      // The generated client, with the metadata of its resources and its methods.
      client: (options) => createApi({ baseUrl: environment.apiUrl, ...options }),
      resourceMeta,
      methodMeta,
      // Where the application is served and where its API answers.
      baseUrl: environment.baseUrl,
      apiUrl: environment.apiUrl,
      // The release this build was made from, which the build defines (APP_VERSION: dev
      // unless the build script is given VERSION, as the image's browser stage does).
      version: APP_VERSION,
      routes,
      // The change feed the live pages listen through: the Firestore feed from its own
      // package, so the client stays free of the SDK.
      changeFeed: () => firestoreChangeFeed(),
      // The XSRF cookie is the staff auth's (pkg/auth/staff, XSRFCookie): HttpClient echoes it in
      // the X-XSRF-TOKEN header on every mutating request, and the server verifies the echo.
      httpFeatures: [withXsrfConfiguration({ cookieName: 'staff-xsrf' })],
    }),
    // The frame every signed-in page sits in, drawn by the library: the application's name,
    // the place the page is in with the way to another (the place outside every tenant,
    // Configuration, and each tenant by name), the menus of the menu file (app.menus.ts),
    // Help, and the person's own menu. The tenant the URL names is the tenant the library's
    // pages work in (the frame provides RESOURCE_DOMAIN from it): a tenant's people ask that
    // tenant's digest and bind their requests to it.
    provideFrame({
      name: brandName,
      home: 'dashboard',
      outside: { label: 'Configuration', icon: 'settings' },
      menus: appMenus,
    }),
    // The look the person chose, light, dark or as their device is set, and one of the
    // palettes named here, the first read from ./brand, the ids of theme.scss's palette map
    // in the same order, applied before the first page renders, remembered in the browser
    // and kept with the person's account, so it follows them to another device (the frame
    // writes it there); Appearance in the person's menu is where they choose.
    provideTheme({
      palettes: [brandPalette, { id: 'workspace', label: 'Workspace' }],
    }),
  ],
};
