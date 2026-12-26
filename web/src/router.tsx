import { NotFound } from "@luminyra/console/not-found";
import type { RouterPlace } from "@luminyra/console/embed";
import { record, scrolls, withRecords } from "@luminyra/console/records";
import type { QueryClient } from "@tanstack/react-query";
import { type AnyRouter, createRootRouteWithContext, createRoute, createRouter, lazyRouteComponent, redirect } from "@tanstack/react-router";
import { z } from "zod";

import { AuthenticatedLayout } from "@/components/layout/authenticated-layout";
import type { Session } from "@/context/session";

interface RouterContext {
  session: Session;
  queryClient: QueryClient;
}

// Routes live in the URL's hash, so any static host serves one file for
// every page and a reload never reaches the API's paths. Each page is its
// own chunk, loaded when the page is first opened.
const root = createRootRouteWithContext<RouterContext>()({ component: AuthenticatedLayout, notFoundComponent: NotFound });
const getParentRoute = () => root;

const users = createRoute({
  getParentRoute,
  path: "/apps/$app/users",
  validateSearch: z.object({ q: z.string().optional().catch(undefined) }),
  component: withRecords(lazyRouteComponent(() => import("@/features/users"), "Users")),
});

const organizations = createRoute({ getParentRoute, path: "/apps/$app/organizations", component: withRecords(lazyRouteComponent(() => import("@/features/organizations"), "Organizations")) });

const machines = createRoute({ getParentRoute, path: "/apps/$app/machines", component: withRecords(lazyRouteComponent(() => import("@/features/machines"), "Machines")) });

const routeTree = root.addChildren([
  createRoute({ getParentRoute, path: "/", component: lazyRouteComponent(() => import("@/features/overview"), "Overview") }),
  createRoute({
    getParentRoute,
    path: "/apps",
    validateSearch: z.object({ create: z.literal(1).optional().catch(undefined) }),
    component: lazyRouteComponent(() => import("@/features/apps"), "Apps"),
  }),
  createRoute({
    getParentRoute,
    path: "/apps/$app",
    beforeLoad: ({ params }) => {
      throw redirect({ to: "/apps/$app/users", params, replace: true });
    },
  }),
  users.addChildren([
    createRoute({ getParentRoute: () => users, path: "$user", ...record(lazyRouteComponent(() => import("@/features/users/user-detail"), "UserDetail")) }),
  ]),
  organizations.addChildren([
    createRoute({ getParentRoute: () => organizations, path: "$organization", ...record(lazyRouteComponent(() => import("@/features/organizations/organization-detail"), "OrganizationDetail")) }),
  ]),
  machines.addChildren([
    createRoute({ getParentRoute: () => machines, path: "$machine", ...record(lazyRouteComponent(() => import("@/features/machines/machine-detail"), "MachineDetail")) }),
  ]),
  createRoute({ getParentRoute, path: "/apps/$app/sign-in", component: lazyRouteComponent(() => import("@/features/settings/sign-in"), "SignIn") }),
  createRoute({ getParentRoute, path: "/apps/$app/providers", component: lazyRouteComponent(() => import("@/features/settings/providers"), "Providers") }),
  createRoute({ getParentRoute, path: "/apps/$app/mail", component: lazyRouteComponent(() => import("@/features/settings/mail"), "MailTemplates") }),
  createRoute({ getParentRoute, path: "/apps/$app/webhooks", component: lazyRouteComponent(() => import("@/features/settings/webhooks"), "Webhooks") }),
  createRoute({ getParentRoute, path: "/apps/$app/keys", component: lazyRouteComponent(() => import("@/features/settings/secret-keys"), "SecretKeys") }),
  createRoute({ getParentRoute, path: "/apps/$app/settings", component: lazyRouteComponent(() => import("@/features/settings/general"), "General") }),
  createRoute({ getParentRoute, path: "/me", component: lazyRouteComponent(() => import("@/features/me"), "Me") }),
]);

// makeRouter makes the router of these pages, for a history and the part of the
// address before them.
export const makeRouter = (at: RouterPlace) => {
  const router = createRouter({
    routeTree,
    ...at,
    // Whoever renders the router passes the session and query client.
    context: { session: undefined!, queryClient: undefined! },
    defaultPreload: "intent",
    scrollRestoration: scrolls((): AnyRouter => router),
  });
  return router;
};

export type Router = ReturnType<typeof makeRouter>;

declare module "@tanstack/react-router" {
  interface Register {
    router: Router;
  }
}
