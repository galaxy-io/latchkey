import { createFileRoute } from "@tanstack/react-router";

import AuditPage from "@/pages/audit/AuditPage";

import { auditRouteOptions } from "@/module/routes";

export const Route = createFileRoute("/_app/_latchkey/audit")({
  ...auditRouteOptions,
  component: AuditPage,
});
