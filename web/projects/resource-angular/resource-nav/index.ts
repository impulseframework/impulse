import { inject } from '@angular/core';
import { toSignal } from '@angular/core/rxjs-interop';
import { ActivatedRoute, ActivatedRouteSnapshot, NavigationEnd, Router } from '@angular/router';
import { here } from '@impulseframework/resource-angular/auth-frame';
import { RESOURCE_CLIENT } from '@impulseframework/resource-angular/resource-client';
import { Resource, RESOURCE_DOMAIN } from '@impulseframework/resource-angular/types';
import { filter } from 'rxjs';

/**
 * Where each resource's config-driven page lives, registered by resourceRoutes: a
 * list's row route opens its target on that page. The first registration for a
 * resource stands, and a resource with no page opens on its metadata route. The route
 * is recorded as the config wrote it, so it may carry the tenant parameter
 * (`sectors/:sectorID/missions`); a link built from it goes through the resolver
 * `pageRouteResolver` builds, which puts the page's tenant in the parameter's place.
 */
const resourcePages = new Map<Resource, string>();

/** Records the page a resource's rows open on, as the config wrote its route. */
export function registerResourcePage(resource: Resource, route: string): void {
  if (!resourcePages.has(resource)) {
    resourcePages.set(resource, route);
  }
}

/** The page a resource's rows open on, undefined when none is registered. */
export function resourcePageRoute(resource: Resource): string | undefined {
  return resourcePages.get(resource);
}

/**
 * Where each resource's rows open by a route of their own, registered by resourceRoutes
 * for a page that carries a row route: the page's route as its config wrote it, under
 * which `:key` is the row. A resource with none has no page a link to one of its rows
 * could open, so a list that must link each row to its own route (a list across tenants)
 * draws none. The first registration for a resource stands.
 */
const rowPages = new Map<Resource, string>();

/** Records the page whose row route opens the resource's rows, as the config wrote its route. */
export function registerRowPage(resource: Resource, route: string): void {
  if (!rowPages.has(resource)) {
    rowPages.set(resource, route);
  }
}

/** The page whose row route opens the resource's rows, undefined when the application mounts none. */
export function rowPageRoute(resource: Resource): string | undefined {
  return rowPages.get(resource);
}

/** Resolves a registered route into the path a link or a navigation uses; `pageRouteResolver` builds one. */
export type PageRouteResolver = (route: string) => string;

/**
 * Builds the resolver of registered routes into concrete paths. A registered route is
 * the path a config-driven page lives at as its config wrote it, and it may carry the
 * API's tenant parameter as the router names it (`sectors/:sectorID/missions`: the
 * descriptor's `domainRoute.param` after a colon). The resolver puts the page's tenant
 * in the parameter's place, so a row link is the row's real URL, one that opens in a
 * new tab, and an after-create navigation lands on the new row. The tenant is the
 * activated route's value for the parameter when the page is under it, else the
 * selected tenant (RESOURCE_DOMAIN). A route naming no parameter is returned as
 * written, as is any route on an API that declares no domain route. A route naming the
 * parameter when no tenant is known is refused, naming the route and the parameter:
 * the link cannot be drawn.
 *
 * A route that starts with `here` is the page of a table whose rows each belong to one
 * account, a page every place has, and the rest of the route is resolved into the place
 * the person is in: the rest alone on an API that declares no domain route; refused,
 * naming the rest, where the rest names the tenant parameter, whether or not a tenant is
 * known, since such a page cannot be drawn in every place; under the tenant's segment
 * (the descriptor's `domainRoute.segment`, then the tenant) where a tenant is known, as
 * above; else the rest alone, outside every tenant.
 *
 * Call it in an injection context (a component's field initializer). The resolver
 * reads the last navigation, so one read in a computed follows the URL: a navigation
 * that changes the tenant re-resolves the links.
 */
export function pageRouteResolver(): PageRouteResolver {
  const domainRoute = inject(RESOURCE_CLIENT).descriptor.domainRoute;
  const param = domainRoute?.param;
  const activatedRoute = inject(ActivatedRoute);
  const domain = inject(RESOURCE_DOMAIN);
  const navigated = toSignal(inject(Router).events.pipe(filter((event) => event instanceof NavigationEnd)));

  return (route: string): string => {
    const [first, ...rest] = route.split('/');
    if (first === here) {
      return inThePlace(rest);
    }
    if (!param) {
      return route;
    }
    const marker = `:${param}`;
    const segments = route.split('/');
    if (!segments.includes(marker)) {
      return route;
    }
    navigated();
    const tenant = routeParam(activatedRoute.snapshot, param) ?? domain();
    if (!tenant) {
      throw new Error(
        `${route}: the route names the tenant parameter ${marker}, and no tenant is known: the page is not under the parameter and no tenant is selected (RESOURCE_DOMAIN)`,
      );
    }
    return segments.map((segment) => (segment === marker ? tenant : segment)).join('/');
  };

  /** The rest of a route under `here`, in the place the person is in. */
  function inThePlace(rest: readonly string[]): string {
    const path = rest.join('/');
    if (!domainRoute) {
      return path;
    }
    const marker = `:${domainRoute.param}`;
    if (rest.includes(marker)) {
      throw new Error(
        `${path}: the route names the tenant parameter ${marker}, and it is the route of the page of a table whose rows each belong to one account, a page every place has. Set routeData.route in the page's config to a path with no tenant parameter, or leave it out.`,
      );
    }
    navigated();
    const tenant = routeParam(activatedRoute.snapshot, domainRoute.param) ?? domain();
    return tenant ? [domainRoute.segment, tenant, path].join('/') : path;
  }
}

/**
 * The parameter's value on the page's route or the nearest ancestor carrying it, so the
 * tenant is found whether the page's route declares the parameter or sits under a
 * segment that does, whatever the router's parameter inheritance. A snapshot with no path
 * (one a spec stubs) is read alone.
 */
function routeParam(snapshot: ActivatedRouteSnapshot | undefined, param: string): string | undefined {
  const path = snapshot?.pathFromRoot ?? (snapshot ? [snapshot] : []);
  for (let i = path.length - 1; i >= 0; i--) {
    const value = path[i].params?.[param] as string | undefined;
    if (value) {
      return value;
    }
  }
  return undefined;
}
