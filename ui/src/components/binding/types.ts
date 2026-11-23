import type { Action, Kind } from "@/gen/latchkey/v1/common_pb";

export interface BindingKindAccess {
  kind: Kind;
  actions: Action[];
}
