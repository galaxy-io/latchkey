import { createFileRoute } from "@tanstack/react-router";

import RolesPage from "@/pages/roles/RolesPage";

import { rolesRouteOptions } from "@/module/routes";

export const Route = createFileRoute("/_app/_latchkey/roles")({
  ...rolesRouteOptions,
  component: RolesPage,
});
