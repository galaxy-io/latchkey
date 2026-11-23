import type { PaletteColor } from "@galaxy-io/dls/theme/tokens/types";

import { Action } from "@/gen/latchkey/v1/common_pb";

export const ACTION_TO_LABEL_MAP: Record<Action, string> = {
  [Action.UNSPECIFIED]: "Unknown",
  [Action.READ]: "Read",
  [Action.CREATE]: "Create",
  [Action.UPDATE]: "Update",
  [Action.DELETE]: "Delete",
  [Action.INVOKE]: "Invoke",
  [Action.USE]: "Use",
};

export const ACTION_TO_COLOR_MAP: Record<Action, PaletteColor | undefined> = {
  [Action.UNSPECIFIED]: undefined,
  [Action.READ]: "blue",
  [Action.CREATE]: "green",
  [Action.UPDATE]: "amber",
  [Action.DELETE]: "red",
  [Action.INVOKE]: "violet",
  [Action.USE]: "teal",
};

export const TENANT_ONLY_ACTIONS = new Set([Action.READ, Action.CREATE]);
