import type { ToggleOption } from "@galaxy-io/dls/inputs/ToggleInput";
import type { Space } from "@galaxy-io/dls/theme/enums";

import { AccessView } from "@/pages/access/types";

export const ACCESS_WORDMARK_SIZE = 20;
export const ACCESS_LAYOUT_CONTAINER_NAME = "access";
export const ACCESS_SHAPE_WIDTH = 320;
export const ACCESS_BLOCK_STACK_MAX_WIDTH = 1000;
export const ACCESS_SCROLL_END_TOLERANCE_PX = 1;
export const ACCESS_WHEEL_LINE_PX = 16;
export const ACCESS_TREE_CARET_SIZE = 12;

export const ACCESS_TREE_DEPTH_TO_INDENT_MAP: Record<number, Space> = {
  0: 0,
  1: 16,
  2: 32,
  3: 48,
};

export const ACCESS_DEFAULT_VIEW = AccessView.DOMAIN;

const ACCESS_VIEW_TO_LABEL_MAP: Record<AccessView, string> = {
  [AccessView.DOMAIN]: "By domain",
  [AccessView.MEMBER]: "By member",
};

export const ACCESS_VIEW_TO_TREE_HEADER_MAP: Record<AccessView, string> = {
  [AccessView.DOMAIN]: "Domains",
  [AccessView.MEMBER]: "Members",
};

export const ACCESS_VIEW_OPTIONS: ToggleOption<AccessView>[] = Object.values(AccessView).map(
  (view) => ({ id: view, label: ACCESS_VIEW_TO_LABEL_MAP[view] }),
);
