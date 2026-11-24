import { useCallback, useContext } from "react";

import { useMatches, useMatchRoute, useNavigate, useSearch } from "@tanstack/react-router";

import { ACCESS_DEFAULT_VIEW } from "@/pages/access/constants";
import { AUDIT_DEFAULT_TIMEFRAME } from "@/pages/audit/constants";

import { LATCHKEY_ROOT_PATH } from "@/module/constants";
import { LatchkeyTenantContext } from "@/module/context";
import { createLatchkeyFlowSearch, type LatchkeyFlowSeed, type LatchkeyPath } from "@/module/paths";
import {
  accessSearchSchema,
  auditSearchSchema,
  bindingsSearchSchema,
  kindsSearchSchema,
  type LatchkeyLayoutSearch,
  latchkeyLayoutSearchSchema,
  listSearchParamsSchema,
} from "@/module/schemas";
import type { Flow } from "@/module/types";

interface LatchkeySearchUpdateOptions {
  replace?: boolean;
}

interface LatchkeyMatchRouteOptions {
  params?: Record<string, string>;
  fuzzy?: boolean;
}

export const useLatchkeyTenant = (): string => {
  const tenant = useContext(LatchkeyTenantContext);
  if (!tenant) throw new Error("Latchkey needs a tenant: render it inside LatchkeyLayout");
  return tenant;
};

export const useLatchkeyMountedBase = () =>
  useMatches({
    select: (matches): string | undefined =>
      matches.find((match) => match.staticData.latchkey)?.fullPath,
  });

export const useLatchkeyBase = (fallback?: string) =>
  (useLatchkeyMountedBase() ?? fallback ?? LATCHKEY_ROOT_PATH) as typeof LATCHKEY_ROOT_PATH;

export const useLatchkeySearchUpdate = <TSearch extends object>() => {
  const navigate = useNavigate();
  return useCallback(
    (update: (prev: TSearch) => TSearch, { replace = false }: LatchkeySearchUpdateOptions = {}) =>
      navigate({ to: ".", replace, search: update as never }),
    [navigate],
  );
};

export const useLatchkeyDrawerOpen = () => {
  const updateSearch = useLatchkeySearchUpdate<LatchkeyLayoutSearch>();
  return useCallback(
    (seed: LatchkeyFlowSeed, options?: LatchkeySearchUpdateOptions) =>
      void updateSearch(
        (prev) => ({ ...prev, ...createLatchkeyFlowSearch(undefined, seed) }),
        options,
      ),
    [updateSearch],
  );
};

export const useLatchkeyFlowOpen = () => {
  const updateSearch = useLatchkeySearchUpdate<LatchkeyLayoutSearch>();
  return useCallback(
    (flow: Flow, seed?: LatchkeyFlowSeed) =>
      void updateSearch((prev) => ({ ...prev, ...createLatchkeyFlowSearch(flow, seed) })),
    [updateSearch],
  );
};

export const useLatchkeyMatchRoute = () => {
  const base = useLatchkeyBase();
  const matchRoute = useMatchRoute();
  return useCallback(
    (to: LatchkeyPath, { params, fuzzy = false }: LatchkeyMatchRouteOptions = {}) =>
      matchRoute({ from: base, to, params, fuzzy } as Parameters<typeof matchRoute>[0]) !== false,
    [base, matchRoute],
  );
};

export const useLatchkeyLayoutSearch = () =>
  useSearch({
    strict: false,
    structuralSharing: true,
    select: (search) => latchkeyLayoutSearchSchema.parse(search),
  });

export const useListSearch = () =>
  useSearch({
    strict: false,
    structuralSharing: true,
    select: (search) => listSearchParamsSchema.parse(search),
  });

export const useKindsSearch = () =>
  useSearch({
    strict: false,
    structuralSharing: true,
    select: (search) => {
      const parsed = kindsSearchSchema.parse(search);
      return { ...parsed, retired: parsed.retired ?? false };
    },
  });

export const useBindingsSearch = () =>
  useSearch({
    strict: false,
    structuralSharing: true,
    select: (search) => bindingsSearchSchema.parse(search),
  });

export const useAccessSearch = () =>
  useSearch({
    strict: false,
    structuralSharing: true,
    select: (search) => {
      const parsed = accessSearchSchema.parse(search);
      return { ...parsed, view: parsed.view ?? ACCESS_DEFAULT_VIEW };
    },
  });

export const useAuditSearch = () =>
  useSearch({
    strict: false,
    structuralSharing: true,
    select: (search) => {
      const parsed = auditSearchSchema.parse(search);
      return { ...parsed, timeframe: parsed.timeframe ?? AUDIT_DEFAULT_TIMEFRAME };
    },
  });
