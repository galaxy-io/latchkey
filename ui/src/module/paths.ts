import type { LatchkeyLayoutSearch } from "@/module/schemas";
import { Flow } from "@/module/types";

export { Flow };

export enum LatchkeyPath {
  ACCESS = "./access",
  KINDS = "./kinds",
  ROLES = "./roles",
  MEMBERS = "./members",
  GROUPS = "./groups",
  BINDINGS = "./bindings",
  AUDIT = "./audit",
}

export const createLatchkeyHref = (path: LatchkeyPath, params: Record<string, string> = {}) =>
  path.replace(/\$(\w+)/g, (_, key: string) => encodeURIComponent(params[key] ?? ""));

export type LatchkeyFlowSeed = Pick<LatchkeyLayoutSearch, "role" | "member" | "group" | "binding">;

const LATCHKEY_FLOW_SEARCH_RESET: { [K in keyof Required<LatchkeyFlowSeed>]: undefined } = {
  role: undefined,
  member: undefined,
  group: undefined,
  binding: undefined,
};

export const createLatchkeyFlowSearch = (
  flow?: Flow,
  seed: LatchkeyFlowSeed = {},
): LatchkeyLayoutSearch => ({ ...LATCHKEY_FLOW_SEARCH_RESET, ...seed, flow });
