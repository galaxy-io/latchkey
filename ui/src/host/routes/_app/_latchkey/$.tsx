import { createFileRoute } from "@tanstack/react-router";

import NotFoundPage from "@/pages/NotFoundPage";

import { latchkeyNotFoundRouteOptions } from "@/module/routes";

export const Route = createFileRoute("/_app/_latchkey/$")({
  ...latchkeyNotFoundRouteOptions,
  component: NotFoundPage,
});
