import { createFileRoute } from "@tanstack/react-router";

import MembersPage from "@/pages/members/MembersPage";

import { membersRouteOptions } from "@/module/routes";

export const Route = createFileRoute("/_app/_latchkey/members")({
  ...membersRouteOptions,
  component: MembersPage,
});
