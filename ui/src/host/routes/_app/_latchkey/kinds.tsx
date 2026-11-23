import { createFileRoute } from "@tanstack/react-router";

import KindsPage from "@/pages/kinds/KindsPage";

import { kindsRouteOptions } from "@/module/routes";

export const Route = createFileRoute("/_app/_latchkey/kinds")({
  ...kindsRouteOptions,
  component: KindsPage,
});
