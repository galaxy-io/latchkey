import { createFileRoute } from "@tanstack/react-router";

import GroupsPage from "@/pages/groups/GroupsPage";

import { groupsRouteOptions } from "@/module/routes";

export const Route = createFileRoute("/_app/_latchkey/groups")({
  ...groupsRouteOptions,
  component: GroupsPage,
});
