import type { FC } from "react";

import { createFileRoute, useRouteContext } from "@tanstack/react-router";

import LatchkeyLayout from "@/module/LatchkeyLayout";
import { latchkeyLayoutRouteOptions } from "@/module/routes";

const HostLatchkeyLayout: FC = () => {
  const { tenant } = useRouteContext({ from: "/_app" });
  return <LatchkeyLayout tenant={tenant} />;
};

export const Route = createFileRoute("/_app/_latchkey")({
  ...latchkeyLayoutRouteOptions,
  component: HostLatchkeyLayout,
});
