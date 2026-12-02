package transition

import (
	"regexp"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	"github.com/impulseframework/impulse/cmd/impulse/internal/skeleton"
)

// emptyArrayRE finds an empty array in TypeScript, on one line or over several; not the
// brackets of an array type (Menu[]), which follow a name.
var emptyArrayRE = regexp.MustCompile(`(^|[^A-Za-z0-9_$])\[\s*\]`)

// baseMenusWithout is the base skeleton's menu file without the pages of the auth's
// management: the System menu keeps the group of the Feature flags page alone.
const baseMenusWithout = `import { resourceMeta } from '@app/service/zz_gen_resources';
import { Menu } from '@impulseframework/resource-angular/auth-frame';
import { featureFlagsPage } from '@impulseframework/resource-angular/feature-flags';

export function appMenus(): Menu[] {
  return [
    {
      label: 'System',
      groups: [
        {
          entries: [
            // The feature flags the application declares: the library's page.
            featureFlagsPage(resourceMeta),
          ],
        },
      ],
    },
  ];
}
`

func TestDropIdentityRoutes(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		text string
		want string
		drop identityDrop
	}{
		{
			name: "the base's routes",
			text: `import { Routes } from '@angular/router';
import { apiDescriptor } from '@app/service/zz_gen_api';
import { resourceMeta } from '@app/service/zz_gen_resources';
import { identityRoutes } from '@impulseframework/resource-angular/identity-pages';
import { UiComponent } from '@components/ui/ui.component';

export const routes: Routes = [
  {
    path: '',
    component: UiComponent,
    children: [
      {
        path: 'dashboard',
        loadComponent: () => import('./dashboard.component').then((comp) => comp.DashboardComponent),
      },
      // The staff's accounts: the accounts with a person's row page, the mailed links,
      // the sessions and the failed sign-ins.
      ...identityRoutes(apiDescriptor, resourceMeta, { auth: 'Staff', scope: 'global' }),
      { path: '**', redirectTo: 'dashboard' },
    ],
  },
];
`,
			want: `import { Routes } from '@angular/router';
import { UiComponent } from '@components/ui/ui.component';

export const routes: Routes = [
  {
    path: '',
    component: UiComponent,
    children: [
      {
        path: 'dashboard',
        loadComponent: () => import('./dashboard.component').then((comp) => comp.DashboardComponent),
      },
      { path: '**', redirectTo: 'dashboard' },
    ],
  },
];
`,
			drop: identityDrop{taken: []string{"identityRoutes"}},
		},
		{
			name: "a tenant's pages, the helper they alone used, and names other routes still use",
			text: `import { Route, Routes } from '@angular/router';
import { apiDescriptor } from '@app/service/zz_gen_api';
import { DomainRoutePath, resourceMeta } from '@app/service/zz_gen_resources';
import { identityRoutes } from '@impulseframework/resource-angular/identity-pages';

const dashboardRoute = (): Route => ({ path: 'dashboard' });

// A page the library builds for a tenant names its whole route.
const underTenant = (page: Route): Route => ({ ...page, path: page.path?.slice(DomainRoutePath.length + 1) });

export const routes: Routes = [
  dashboardRoute(),
  ...identityRoutes(apiDescriptor, resourceMeta, { auth: 'Staff', scope: 'global' }),
  {
    path: DomainRoutePath,
    children: [
      dashboardRoute(),
      // The tenant's people and its invitations.
      ...identityRoutes(apiDescriptor, resourceMeta, {
        auth: 'Staff',
        scope: 'domain',
      }).map(underTenant),
      { path: '**', redirectTo: 'dashboard' },
    ],
  },
];
`,
			want: `import { Route, Routes } from '@angular/router';
import { DomainRoutePath } from '@app/service/zz_gen_resources';

const dashboardRoute = (): Route => ({ path: 'dashboard' });

export const routes: Routes = [
  dashboardRoute(),
  {
    path: DomainRoutePath,
    children: [
      dashboardRoute(),
      { path: '**', redirectTo: 'dashboard' },
    ],
  },
];
`,
			drop: identityDrop{taken: []string{"identityRoutes"}},
		},
		{
			name: "a name another route still uses stays, in an import over several lines too",
			text: `import { apiDescriptor } from '@app/service/zz_gen_api';
import {
  identityRoutes,
  otherRoutes,
} from '@impulseframework/resource-angular/identity-pages';

export const routes = [
  ...identityRoutes(apiDescriptor, meta, { auth: 'Staff', scope: 'global' }),
  ...otherRoutes(apiDescriptor),
];
`,
			want: `import { apiDescriptor } from '@app/service/zz_gen_api';
import { otherRoutes } from '@impulseframework/resource-angular/identity-pages';

export const routes = [
  ...otherRoutes(apiDescriptor),
];
`,
			drop: identityDrop{taken: []string{"identityRoutes"}},
		},
		{
			name: "the base's menu file: the spread, the names it alone used and the group it left empty go, a name another entry uses stays",
			text: `import { apiDescriptor } from '@app/service/zz_gen_api';
import { resourceMeta } from '@app/service/zz_gen_resources';
import { Menu } from '@impulseframework/resource-angular/auth-frame';
import { featureFlagsPage } from '@impulseframework/resource-angular/feature-flags';
import { identityMenuPages } from '@impulseframework/resource-angular/identity-pages';

export function appMenus(): Menu[] {
  return [
    {
      label: 'System',
      groups: [
        {
          entries: [
            // The staff's accounts, their mailed links, sessions and failed sign-ins.
            ...identityMenuPages(apiDescriptor, resourceMeta, { auth: 'Staff', scope: 'global' }),
          ],
        },
        {
          entries: [
            // The feature flags the application declares: the library's page.
            featureFlagsPage(resourceMeta),
          ],
        },
      ],
    },
  ];
}
`,
			// The metadata stays: the Feature flags page reads it too.
			want: baseMenusWithout,
			drop: identityDrop{taken: []string{"identityMenuPages"}, emptied: true},
		},
		{
			name: "a spread that shares its line with other code is left for a person",
			text: `import { identityRoutes } from '@impulseframework/resource-angular/identity-pages';

export const routes = [...identityRoutes(api, meta, { auth: 'Staff', scope: 'global' }), other(api)];
`,
			want: `import { identityRoutes } from '@impulseframework/resource-angular/identity-pages';

export const routes = [...identityRoutes(api, meta, { auth: 'Staff', scope: 'global' }), other(api)];
`,
			drop: identityDrop{left: []string{"identityRoutes"}},
		},
		{
			name: "a menu file with tenants: every page of the management goes, and the groups and menus it left empty",
			text: `import { apiDescriptor } from '@app/service/zz_gen_api';
import { resourceMeta } from '@app/service/zz_gen_resources';
import { Menu } from '@impulseframework/resource-angular/auth-frame';
import { featureFlagsPage } from '@impulseframework/resource-angular/feature-flags';
import {
  identityMenuPages,
  inviteTenantAction,
  tenantSignInPage,
  tenantsPage,
} from '@impulseframework/resource-angular/identity-pages';

export function appMenus(): Menu[] {
  return [
    {
      label: 'Tenants',
      groups: [
        {
          // The tenants the application serves, on the library's page.
          entries: [
            tenantsPage(apiDescriptor, resourceMeta, { auth: 'Staff' }),
            inviteTenantAction(apiDescriptor, resourceMeta, { auth: 'Staff' }),
          ],
        },
      ],
    },
    {
      label: 'Tenant',
      groups: [{ entries: [tenantSignInPage(apiDescriptor, { auth: 'Staff' })] }],
    },
    {
      label: 'System',
      groups: [
        {
          entries: [
            // The staff's accounts.
            ...identityMenuPages(apiDescriptor, resourceMeta, { auth: 'Staff', scope: 'global' }),
            // A tenant's accounts, shown inside a tenant in
            // place of the ones above.
            ...identityMenuPages(apiDescriptor, resourceMeta, { auth: 'Staff', scope: 'domain' }),
          ],
        },
        {
          entries: [
            // The feature flags the application declares: the library's page.
            featureFlagsPage(resourceMeta),
          ],
        },
      ],
    },
  ];
}
`,
			want: baseMenusWithout,
			drop: identityDrop{taken: []string{"identityMenuPages", "tenantsPage", "inviteTenantAction", "tenantSignInPage"}, emptied: true},
		},
		{
			name: "routes with tenants: every page of the management goes, and the helper they alone used",
			text: `import { Route, Routes } from '@angular/router';
import { apiDescriptor } from '@app/service/zz_gen_api';
import { DomainRoutePath, resourceMeta } from '@app/service/zz_gen_resources';
import { featureFlagsRoute } from '@impulseframework/resource-angular/feature-flags';
import { identityRoutes, tenantSignInRoute, tenantsRoute } from '@impulseframework/resource-angular/identity-pages';

const dashboardRoute = (): Route => ({ path: 'dashboard' });

// A page the library builds for a tenant names its whole route.
const underTenant = (page: Route): Route => ({ ...page, path: page.path?.slice(DomainRoutePath.length + 1) });

export const routes: Routes = [
  { path: '', pathMatch: 'full', children: [] },
  {
    path: '',
    children: [
      dashboardRoute(),
      // All tenants: the library's tenants page.
      tenantsRoute(apiDescriptor, resourceMeta, { auth: 'Staff' }),
      // The staff's accounts.
      ...identityRoutes(apiDescriptor, resourceMeta, { auth: 'Staff', scope: 'global' }),
      featureFlagsRoute(resourceMeta),
    ],
  },
  {
    path: DomainRoutePath,
    children: [
      dashboardRoute(),
      // The tenant's people.
      ...identityRoutes(apiDescriptor, resourceMeta, { auth: 'Staff', scope: 'domain' }).map(underTenant),
      // Who may enter the tenant.
      tenantSignInRoute(apiDescriptor, { auth: 'Staff' }),
      { path: '**', redirectTo: 'dashboard' },
    ],
  },
];
`,
			// The children: [] that was there stays.
			want: `import { Route, Routes } from '@angular/router';
import { DomainRoutePath, resourceMeta } from '@app/service/zz_gen_resources';
import { featureFlagsRoute } from '@impulseframework/resource-angular/feature-flags';

const dashboardRoute = (): Route => ({ path: 'dashboard' });

export const routes: Routes = [
  { path: '', pathMatch: 'full', children: [] },
  {
    path: '',
    children: [
      dashboardRoute(),
      featureFlagsRoute(resourceMeta),
    ],
  },
  {
    path: DomainRoutePath,
    children: [
      dashboardRoute(),
      { path: '**', redirectTo: 'dashboard' },
    ],
  },
];
`,
			drop: identityDrop{taken: []string{"identityRoutes", "tenantsRoute", "tenantSignInRoute"}},
		},
		{
			name: "a menu that also places a page of the application's own keeps it, its group and itself",
			text: `import { tenantsPage } from '@impulseframework/resource-angular/identity-pages';

export const appMenus = [
  {
    label: 'Tenants',
    groups: [
      {
        entries: [
          tenantsPage(api, meta, { auth: 'Staff' }),
          ownPage,
        ],
      },
    ],
  },
];
`,
			want: `export const appMenus = [
  {
    label: 'Tenants',
    groups: [
      {
        entries: [
          ownPage,
        ],
      },
    ],
  },
];
`,
			drop: identityDrop{taken: []string{"tenantsPage"}},
		},
		{
			name: "a call that shares its array with another on one line is left",
			text: `import { tenantSignInPage } from '@impulseframework/resource-angular/identity-pages';

export const appMenus = [{ label: 'T', groups: [{ entries: [tenantSignInPage(api, { auth: 'Staff' }), ownPage] }] }];
`,
			want: `import { tenantSignInPage } from '@impulseframework/resource-angular/identity-pages';

export const appMenus = [{ label: 'T', groups: [{ entries: [tenantSignInPage(api, { auth: 'Staff' }), ownPage] }] }];
`,
			drop: identityDrop{left: []string{"tenantSignInPage"}},
		},
		{
			name: "a call with an element after it on its line is left",
			text: `import { tenantsRoute } from '@impulseframework/resource-angular/identity-pages';

export const routes = [
  tenantsRoute(api, meta, { auth: 'Staff' }), other(api),
];
`,
			want: `import { tenantsRoute } from '@impulseframework/resource-angular/identity-pages';

export const routes = [
  tenantsRoute(api, meta, { auth: 'Staff' }), other(api),
];
`,
			drop: identityDrop{left: []string{"tenantsRoute"}},
		},
		{
			name: "a spread that is the only element of a one-line array goes",
			text: `import { identityRoutes } from '@impulseframework/resource-angular/identity-pages';

export const routes = [...identityRoutes(api, meta, { auth: 'Staff', scope: 'global' })];
`,
			want: `export const routes = [];
`,
			drop: identityDrop{taken: []string{"identityRoutes"}},
		},
		{
			name: "a name on a comment line is no call",
			text: `export const routes = [
  // tenantsRoute( is the console's page alone.
  dashboard(),
];
`,
			want: `export const routes = [
  // tenantsRoute( is the console's page alone.
  dashboard(),
];
`,
		},
		{
			name: "a call that is left does not stop the search",
			text: `import { identityRoutes } from '@impulseframework/resource-angular/identity-pages';

export const routes = [
  ...identityRoutes(api, meta, { auth: 'Staff', scope: 'global' }), other(api),
  ...identityRoutes(api, meta, { auth: 'Staff', scope: 'domain' }),
];
`,
			// The import stays: the spread that was left still uses it.
			want: `import { identityRoutes } from '@impulseframework/resource-angular/identity-pages';

export const routes = [
  ...identityRoutes(api, meta, { auth: 'Staff', scope: 'global' }), other(api),
];
`,
			drop: identityDrop{taken: []string{"identityRoutes"}, left: []string{"identityRoutes"}},
		},
		{
			name: "an array the removal empties is written []",
			text: `import { identityRoutes } from '@impulseframework/resource-angular/identity-pages';

export const routes = [
  ...identityRoutes(api, meta, { auth: 'Staff', scope: 'global' }),
];
`,
			want: `export const routes = [];
`,
			drop: identityDrop{taken: []string{"identityRoutes"}},
		},
		{
			name: "a name a removed comment names stays where a spread still uses it",
			text: `import { identityRoutes, otherRoutes } from '@impulseframework/resource-angular/identity-pages';

export const routes = [
  // The staff's accounts, ahead of otherRoutes.
  ...identityRoutes(api, meta, { auth: 'Staff', scope: 'global' }),
  ...otherRoutes(api),
];
`,
			want: `import { otherRoutes } from '@impulseframework/resource-angular/identity-pages';

export const routes = [
  ...otherRoutes(api),
];
`,
			drop: identityDrop{taken: []string{"identityRoutes"}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, drop := dropIdentityRoutes(tt.text)
			if got != tt.want {
				t.Errorf("dropIdentityRoutes() =\n%s\nwant\n%s", got, tt.want)
			}
			if diff := cmp.Diff(tt.drop, drop, cmp.AllowUnexported(identityDrop{}), cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("dropIdentityRoutes() answered other than what it did (-want +got):\n%s", diff)
			}
		})
	}
	if _, drop := dropIdentityRoutes("export const routes = [];\n"); len(drop.taken) > 0 {
		t.Error("dropIdentityRoutes() found a spread in routes that have none")
	}
}

// TestDropIdentityRoutesSkeletons holds the function to the pages of the management every
// skeleton places: it takes them all out of the console's routes and menu file, and leaves
// no group or menu they emptied.
func TestDropIdentityRoutesSkeletons(t *testing.T) {
	t.Parallel()

	for _, candidate := range []string{skeleton.Base, TenancyReferenceCandidate, ReferenceCandidate} {
		for _, rel := range []string{appRoutesFile, appMenusFile} {
			t.Run(candidate+" "+rel, func(t *testing.T) {
				t.Parallel()

				text, err := referenceText(candidate, rel)
				if err != nil {
					t.Fatalf("referenceText() error = %v", err)
				}
				got, drop := dropIdentityRoutes(text)
				if len(drop.taken) == 0 {
					t.Errorf("dropIdentityRoutes() took no page of the management out of the %s skeleton's %s", candidate, rel)
				}
				if len(drop.left) > 0 {
					t.Errorf("dropIdentityRoutes() left %v in the %s skeleton's %s", drop.left, candidate, rel)
				}
				var still []string
				if strings.Contains(got, "identity-pages") {
					still = append(still, "identity-pages")
				}
				for _, call := range identityPagesCalls {
					if strings.Contains(got, call+"(") {
						still = append(still, call+"(")
					}
				}
				if len(still) > 0 {
					t.Errorf("the %s skeleton's %s still names %v without the pages of the management: it places a page of the management that is not in dropIdentityRoutes's table:\n%s", candidate, rel, still, got)
				}
				if rel == appMenusFile && emptyArrayRE.MatchString(got) {
					t.Errorf("the %s skeleton's %s keeps an array the removal left empty:\n%s", candidate, rel, got)
				}
			})
		}
	}
}
