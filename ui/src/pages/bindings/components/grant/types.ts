import type { Binding } from "@/gen/latchkey/v1/bindings_pb";

export enum GrantAccessScopeType {
  TENANT = "TENANT",
  RESOURCE = "RESOURCE",
}

export interface GrantAccessModalState {
  memberKey: string | null;
  role: Binding["role"] | null;
  scopeType: GrantAccessScopeType;
  kind: string | null;
  resourceId: string;
}
