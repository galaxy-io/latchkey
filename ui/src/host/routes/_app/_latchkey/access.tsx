import { createFileRoute } from "@tanstack/react-router";

import AccessPage from "@/pages/access/AccessPage";

import { accessRouteOptions } from "@/module/routes";

export const Route = createFileRoute("/_app/_latchkey/access")({
  ...accessRouteOptions,
  component: AccessPage,
});
