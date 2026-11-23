import type { PaletteColor } from "@galaxy-io/dls/theme/tokens/types";

import {
  BINDING_SCOPE_RESOURCE_LABEL,
  BINDING_SCOPE_TENANT_LABEL,
} from "@/components/binding/constants";

import { AccessShapeFilter } from "@/pages/access/types";

export const ACCESS_SHAPE_FILTER_TO_LABEL_MAP: Record<AccessShapeFilter, string> = {
  [AccessShapeFilter.TENANT]: BINDING_SCOPE_TENANT_LABEL,
  [AccessShapeFilter.RESOURCE]: BINDING_SCOPE_RESOURCE_LABEL,
  [AccessShapeFilter.GROUPS]: "Groups",
  [AccessShapeFilter.USERS]: "Users",
  [AccessShapeFilter.SERVICES]: "Services",
  [AccessShapeFilter.DEFAULT_ROLES]: "Default roles",
  [AccessShapeFilter.CUSTOM_ROLES]: "Custom roles",
};

export const ACCESS_SHAPE_SECTIONS: { label: string; filters: AccessShapeFilter[] }[] = [
  { label: "Scope", filters: [AccessShapeFilter.TENANT, AccessShapeFilter.RESOURCE] },
  {
    label: "Granted to",
    filters: [AccessShapeFilter.GROUPS, AccessShapeFilter.USERS, AccessShapeFilter.SERVICES],
  },
  { label: "Roles", filters: [AccessShapeFilter.DEFAULT_ROLES, AccessShapeFilter.CUSTOM_ROLES] },
];

export const ACCESS_SHAPE_BAR_HEIGHT = 6;
export const ACCESS_SHAPE_SEGMENT_GAP = 2;
export const ACCESS_SHAPE_DIMMED_OPACITY = 0.3;

export const ACCESS_SHAPE_FILTER_TO_COLOR_MAP: Record<AccessShapeFilter, PaletteColor> = {
  [AccessShapeFilter.TENANT]: "blue",
  [AccessShapeFilter.RESOURCE]: "amber",
  [AccessShapeFilter.GROUPS]: "violet",
  [AccessShapeFilter.USERS]: "teal",
  [AccessShapeFilter.SERVICES]: "orange",
  [AccessShapeFilter.DEFAULT_ROLES]: "sky",
  [AccessShapeFilter.CUSTOM_ROLES]: "fuchsia",
};
