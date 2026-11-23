import type { FC } from "react";

import type { ErrorComponentProps } from "@tanstack/react-router";

import LatchkeyErrorComponent from "@/module/LatchkeyErrorComponent";
import LatchkeyPendingComponent from "@/module/LatchkeyPendingComponent";
import {
  accessSearchSchema,
  auditSearchSchema,
  bindingsSearchSchema,
  groupsSearchSchema,
  kindsSearchSchema,
  latchkeyLayoutSearchSchema,
  membersSearchSchema,
  rolesSearchSchema,
} from "@/module/schemas";

interface LatchkeyRouteComponents {
  errorComponent: FC<ErrorComponentProps>;
  pendingComponent: FC;
}

const createLatchkeyRouteOptions = <TOptions extends object>(
  options: TOptions,
): LatchkeyRouteComponents & TOptions => ({
  errorComponent: LatchkeyErrorComponent,
  pendingComponent: LatchkeyPendingComponent,
  ...options,
});

export const latchkeyLayoutRouteOptions = createLatchkeyRouteOptions({
  validateSearch: latchkeyLayoutSearchSchema,
  staticData: { latchkey: true },
});

export const latchkeyNotFoundRouteOptions = createLatchkeyRouteOptions({});

export const accessRouteOptions = createLatchkeyRouteOptions({
  validateSearch: accessSearchSchema,
});

export const membersRouteOptions = createLatchkeyRouteOptions({
  validateSearch: membersSearchSchema,
});

export const groupsRouteOptions = createLatchkeyRouteOptions({
  validateSearch: groupsSearchSchema,
});

export const auditRouteOptions = createLatchkeyRouteOptions({
  validateSearch: auditSearchSchema,
});

export const bindingsRouteOptions = createLatchkeyRouteOptions({
  validateSearch: bindingsSearchSchema,
});

export const kindsRouteOptions = createLatchkeyRouteOptions({
  validateSearch: kindsSearchSchema,
});

export const rolesRouteOptions = createLatchkeyRouteOptions({
  validateSearch: rolesSearchSchema,
});
