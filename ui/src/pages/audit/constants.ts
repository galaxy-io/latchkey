import type { SelectOption } from "@galaxy-io/dls/inputs/SelectInput";
import type { ToggleOption } from "@galaxy-io/dls/inputs/ToggleInput";

import { AuditEntity } from "@/components/audit/types";

import { AuditTimeframe } from "@/pages/audit/types";

import { LATCHKEY_NAV_ITEM_TO_ICON_MAP } from "@/module/nav";
import { LatchkeyNavItem } from "@/module/types";

const DAY_MS = 24 * 60 * 60 * 1000;

export const AUDIT_DEFAULT_TIMEFRAME = AuditTimeframe.TWENTY_FOUR_HOURS;

const AUDIT_TIMEFRAME_TO_LABEL_MAP: Record<AuditTimeframe, string> = {
  [AuditTimeframe.TWENTY_FOUR_HOURS]: "24 hours",
  [AuditTimeframe.SEVEN_DAYS]: "7 days",
  [AuditTimeframe.THIRTY_DAYS]: "30 days",
  [AuditTimeframe.ALL]: "All time",
};

export const AUDIT_TIMEFRAME_OPTIONS: ToggleOption<AuditTimeframe>[] = Object.values(
  AuditTimeframe,
).map((timeframe) => ({ id: timeframe, label: AUDIT_TIMEFRAME_TO_LABEL_MAP[timeframe] }));

export const AUDIT_TIMEFRAME_TO_MS_MAP: Record<AuditTimeframe, number | undefined> = {
  [AuditTimeframe.TWENTY_FOUR_HOURS]: DAY_MS,
  [AuditTimeframe.SEVEN_DAYS]: 7 * DAY_MS,
  [AuditTimeframe.THIRTY_DAYS]: 30 * DAY_MS,
  [AuditTimeframe.ALL]: undefined,
};

const AUDIT_ENTITY_TO_LABEL_MAP: Record<AuditEntity, string> = {
  [AuditEntity.SUBJECT]: "Members",
  [AuditEntity.GROUP]: "Groups",
  [AuditEntity.BINDING]: "Bindings",
  [AuditEntity.ROLE]: "Roles",
  [AuditEntity.RESOURCE]: "Resources",
};

const AUDIT_ENTITY_TO_NAV_ITEM_MAP: Record<AuditEntity, LatchkeyNavItem> = {
  [AuditEntity.SUBJECT]: LatchkeyNavItem.MEMBERS,
  [AuditEntity.GROUP]: LatchkeyNavItem.GROUPS,
  [AuditEntity.BINDING]: LatchkeyNavItem.BINDINGS,
  [AuditEntity.ROLE]: LatchkeyNavItem.ROLES,
  [AuditEntity.RESOURCE]: LatchkeyNavItem.KINDS,
};

export const AUDIT_ENTITY_OPTIONS: SelectOption<AuditEntity>[] = Object.values(AuditEntity).map(
  (entity) => ({
    id: entity,
    label: AUDIT_ENTITY_TO_LABEL_MAP[entity],
    icon: LATCHKEY_NAV_ITEM_TO_ICON_MAP[AUDIT_ENTITY_TO_NAV_ITEM_MAP[entity]],
  }),
);

export const AUDIT_ENTITY_SELECT_WIDTH = 160;

export const AUDIT_SINCE_ROUNDING_MS = 60 * 1000;
