import { createRouter } from "@tanstack/react-router";

import LatchkeyErrorComponent from "@/module/LatchkeyErrorComponent";
import LatchkeyPendingComponent from "@/module/LatchkeyPendingComponent";

import { routeTree } from "@/host/routeTree.gen";

const DEFAULT_PRELOAD = "intent";
const DEFAULT_PRELOAD_STALE_TIME = 0;

export const router = createRouter({
  routeTree,
  defaultPreload: DEFAULT_PRELOAD,
  defaultPreloadStaleTime: DEFAULT_PRELOAD_STALE_TIME,
  defaultErrorComponent: LatchkeyErrorComponent,
  defaultPendingComponent: LatchkeyPendingComponent,
});

declare module "@tanstack/react-router" {
  interface Register {
    router: typeof router;
  }
}
