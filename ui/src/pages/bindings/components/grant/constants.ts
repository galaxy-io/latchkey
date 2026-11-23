import { BuildingsIcon, CubeIcon, type Icon } from "@phosphor-icons/react";

import {
  BINDING_SCOPE_RESOURCE_LABEL,
  BINDING_SCOPE_TENANT_LABEL,
} from "@/components/binding/constants";

import { GrantAccessScopeType } from "@/pages/bindings/components/grant/types";

export const GRANT_ACCESS_SCOPE_TYPES = Object.values(GrantAccessScopeType);

export const GRANT_ACCESS_SCOPE_NAME = "grant-access-scope";
export const GRANT_ACCESS_SCOPE_TOOLTIP_MAX_WIDTH = 320;

export const GRANT_ACCESS_SCOPE_TYPE_TO_LABEL_MAP: Record<GrantAccessScopeType, string> = {
  [GrantAccessScopeType.TENANT]: BINDING_SCOPE_TENANT_LABEL,
  [GrantAccessScopeType.RESOURCE]: BINDING_SCOPE_RESOURCE_LABEL,
};

export const GRANT_ACCESS_SCOPE_TYPE_TO_ICON_MAP: Record<GrantAccessScopeType, Icon> = {
  [GrantAccessScopeType.TENANT]: BuildingsIcon,
  [GrantAccessScopeType.RESOURCE]: CubeIcon,
};

export const GRANT_ACCESS_SCOPE_TYPE_TO_DESCRIPTION_MAP: Record<GrantAccessScopeType, string> = {
  [GrantAccessScopeType.TENANT]: "Every resource",
  [GrantAccessScopeType.RESOURCE]: "By kind and ID",
};

export const GRANT_ACCESS_SCOPE_TYPE_TO_DETAILS_MAP: Record<GrantAccessScopeType, string> = {
  [GrantAccessScopeType.TENANT]:
    "Every resource of every kind the role holds, including ones created later.",
  [GrantAccessScopeType.RESOURCE]:
    "One resource of a kind that can be bound on its own. Its children follow it.",
};

export const GRANT_ACCESS_GROUP_OPTION_GROUP = "Groups";
export const GRANT_ACCESS_USER_OPTION_GROUP = "Users";
export const GRANT_ACCESS_SERVICE_OPTION_GROUP = "Services";
