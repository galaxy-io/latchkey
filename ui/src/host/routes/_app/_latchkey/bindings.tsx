import { createFileRoute } from "@tanstack/react-router";

import BindingsPage from "@/pages/bindings/BindingsPage";

import { bindingsRouteOptions } from "@/module/routes";

export const Route = createFileRoute("/_app/_latchkey/bindings")({
  ...bindingsRouteOptions,
  component: BindingsPage,
});
