import type { FC } from "react";

import { TransportProvider } from "@connectrpc/connect-query";
import { createConnectTransport } from "@connectrpc/connect-web";
import {
  createRootRoute,
  createRoute,
  createRouter,
  Link,
  lazyRouteComponent,
  linkOptions,
  Outlet,
  redirect,
} from "@tanstack/react-router";

import CommandPalette from "@galaxy-io/dls/navigation/CommandPalette";
import { useLatchkeyCommandItems } from "@galaxy-io/latchkey-ui/commands";
import LatchkeyLayout from "@galaxy-io/latchkey-ui/LatchkeyLayout";
import { createLatchkeyFlowSearch, Flow, LatchkeyPath } from "@galaxy-io/latchkey-ui/paths";
import {
  accessRouteOptions,
  auditRouteOptions,
  bindingsRouteOptions,
  groupsRouteOptions,
  kindsRouteOptions,
  latchkeyLayoutRouteOptions,
  latchkeyNotFoundRouteOptions,
  membersRouteOptions,
  rolesRouteOptions,
} from "@galaxy-io/latchkey-ui/routes";

const MOUNT_PATH = "latchkey";
const FIXTURE_TENANT = "galaxy";

const latchkeyTransport = createConnectTransport({ baseUrl: "" });

const HomePage: FC = () => {
  const commandItems = useLatchkeyCommandItems({
    tenant: FIXTURE_TENANT,
    base: `/${MOUNT_PATH}`,
    transport: latchkeyTransport,
  });

  return (
    <>
      <Link to={`/${MOUNT_PATH}`}>Open the module</Link>
      <Link from={`/${MOUNT_PATH}`} to={LatchkeyPath.ROLES}>
        Open roles
      </Link>
      <Link to={`/${MOUNT_PATH}/bindings`} search={createLatchkeyFlowSearch(Flow.GRANT_ACCESS)}>
        Grant access from the host
      </Link>
      <CommandPalette items={commandItems} shouldBindHotKey />
    </>
  );
};

const MountLayout: FC = () => (
  <TransportProvider transport={latchkeyTransport}>
    <LatchkeyLayout tenant={FIXTURE_TENANT} />
  </TransportProvider>
);

const rootRoute = createRootRoute({ component: Outlet });

const homeRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/",
  component: HomePage,
});

const mountRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: MOUNT_PATH,
  ...latchkeyLayoutRouteOptions,
  component: MountLayout,
});

const mountIndexRoute = createRoute({
  getParentRoute: () => mountRoute,
  path: "/",
  beforeLoad: () => {
    throw redirect({ to: `/${MOUNT_PATH}/access` });
  },
});

const accessRoute = createRoute({
  getParentRoute: () => mountRoute,
  path: "access",
  ...accessRouteOptions,
  component: lazyRouteComponent(() => import("@galaxy-io/latchkey-ui/pages/AccessPage")),
});

const membersRoute = createRoute({
  getParentRoute: () => mountRoute,
  path: "members",
  ...membersRouteOptions,
  component: lazyRouteComponent(() => import("@galaxy-io/latchkey-ui/pages/MembersPage")),
});

const groupsRoute = createRoute({
  getParentRoute: () => mountRoute,
  path: "groups",
  ...groupsRouteOptions,
  component: lazyRouteComponent(() => import("@galaxy-io/latchkey-ui/pages/GroupsPage")),
});

const bindingsRoute = createRoute({
  getParentRoute: () => mountRoute,
  path: "bindings",
  ...bindingsRouteOptions,
  component: lazyRouteComponent(() => import("@galaxy-io/latchkey-ui/pages/BindingsPage")),
});

const rolesRoute = createRoute({
  getParentRoute: () => mountRoute,
  path: "roles",
  ...rolesRouteOptions,
  component: lazyRouteComponent(() => import("@galaxy-io/latchkey-ui/pages/RolesPage")),
});

const kindsRoute = createRoute({
  getParentRoute: () => mountRoute,
  path: "kinds",
  ...kindsRouteOptions,
  component: lazyRouteComponent(() => import("@galaxy-io/latchkey-ui/pages/KindsPage")),
});

const auditRoute = createRoute({
  getParentRoute: () => mountRoute,
  path: "audit",
  ...auditRouteOptions,
  component: lazyRouteComponent(() => import("@galaxy-io/latchkey-ui/pages/AuditPage")),
});

const notFoundRoute = createRoute({
  getParentRoute: () => mountRoute,
  path: "$",
  ...latchkeyNotFoundRouteOptions,
  component: lazyRouteComponent(() => import("@galaxy-io/latchkey-ui/pages/NotFoundPage")),
});

const routeTree = rootRoute.addChildren([
  homeRoute,
  mountRoute.addChildren([
    mountIndexRoute,
    accessRoute,
    membersRoute,
    groupsRoute,
    bindingsRoute,
    rolesRoute,
    kindsRoute,
    auditRoute,
    notFoundRoute,
  ]),
]);

export const router = createRouter({ routeTree });

export const unknownSearchKeyLink = linkOptions({
  to: `/${MOUNT_PATH}/roles`,
  // @ts-expect-error a module route rejects search keys its schema does not declare
  search: { nope: 1 },
});

declare module "@tanstack/react-router" {
  interface Register {
    router: typeof router;
  }
}
