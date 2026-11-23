import {
  ClockCounterClockwiseIcon,
  CubeIcon,
  type Icon,
  KeyIcon,
  LockKeyIcon,
  ShieldCheckIcon,
  UserIcon,
  UsersThreeIcon,
} from "@phosphor-icons/react";

import { LatchkeyPath } from "@/module/paths";
import { LatchkeyNavItem } from "@/module/types";

export const LATCHKEY_NAV_ITEMS: LatchkeyNavItem[] = [
  LatchkeyNavItem.ACCESS,
  LatchkeyNavItem.KINDS,
  LatchkeyNavItem.ROLES,
  LatchkeyNavItem.MEMBERS,
  LatchkeyNavItem.GROUPS,
  LatchkeyNavItem.BINDINGS,
  LatchkeyNavItem.AUDIT,
];

export const LATCHKEY_NAV_ITEM_TO_LABEL_MAP: Record<LatchkeyNavItem, string> = {
  [LatchkeyNavItem.ACCESS]: "Access",
  [LatchkeyNavItem.KINDS]: "Kinds",
  [LatchkeyNavItem.ROLES]: "Roles",
  [LatchkeyNavItem.MEMBERS]: "Members",
  [LatchkeyNavItem.GROUPS]: "Groups",
  [LatchkeyNavItem.BINDINGS]: "Bindings",
  [LatchkeyNavItem.AUDIT]: "Audit",
};

export const LATCHKEY_NAV_ITEM_TO_ICON_MAP: Record<LatchkeyNavItem, Icon> = {
  [LatchkeyNavItem.ACCESS]: LockKeyIcon,
  [LatchkeyNavItem.KINDS]: CubeIcon,
  [LatchkeyNavItem.ROLES]: ShieldCheckIcon,
  [LatchkeyNavItem.MEMBERS]: UserIcon,
  [LatchkeyNavItem.GROUPS]: UsersThreeIcon,
  [LatchkeyNavItem.BINDINGS]: KeyIcon,
  [LatchkeyNavItem.AUDIT]: ClockCounterClockwiseIcon,
};

export const LATCHKEY_NAV_ITEM_TO_PATH_MAP: Record<LatchkeyNavItem, LatchkeyPath> = {
  [LatchkeyNavItem.ACCESS]: LatchkeyPath.ACCESS,
  [LatchkeyNavItem.KINDS]: LatchkeyPath.KINDS,
  [LatchkeyNavItem.ROLES]: LatchkeyPath.ROLES,
  [LatchkeyNavItem.MEMBERS]: LatchkeyPath.MEMBERS,
  [LatchkeyNavItem.GROUPS]: LatchkeyPath.GROUPS,
  [LatchkeyNavItem.BINDINGS]: LatchkeyPath.BINDINGS,
  [LatchkeyNavItem.AUDIT]: LatchkeyPath.AUDIT,
};

export const LATCHKEY_NAV_ITEM_TO_KEYWORDS_MAP: Record<LatchkeyNavItem, string[]> = {
  [LatchkeyNavItem.ACCESS]: ["home", "overview"],
  [LatchkeyNavItem.KINDS]: ["resources", "domains", "catalog"],
  [LatchkeyNavItem.ROLES]: ["permissions", "actions", "custom roles"],
  [LatchkeyNavItem.MEMBERS]: ["users", "services", "subjects", "people"],
  [LatchkeyNavItem.GROUPS]: ["teams", "directory", "membership"],
  [LatchkeyNavItem.BINDINGS]: ["access", "grants", "permissions", "who can"],
  [LatchkeyNavItem.AUDIT]: ["history", "changes", "log", "who changed"],
};

export const LATCHKEY_NAV_ITEM_TO_COMMAND_ID_MAP: Record<LatchkeyNavItem, string> = {
  [LatchkeyNavItem.ACCESS]: "go-access",
  [LatchkeyNavItem.KINDS]: "go-kinds",
  [LatchkeyNavItem.ROLES]: "go-roles",
  [LatchkeyNavItem.MEMBERS]: "go-members",
  [LatchkeyNavItem.GROUPS]: "go-groups",
  [LatchkeyNavItem.BINDINGS]: "go-bindings",
  [LatchkeyNavItem.AUDIT]: "go-audit",
};
