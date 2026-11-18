import { createFileRoute, redirect } from "@tanstack/react-router";

export const Route = createFileRoute("/_app/_latchkey/")({
  beforeLoad: () => {
    throw redirect({ to: "/access", search: true });
  },
});
