import { useMemo } from "react";

import type { Transport } from "@connectrpc/connect";
import { PlusIcon } from "@phosphor-icons/react";
import { useNavigate } from "@tanstack/react-router";

import type { CommandPaletteItem } from "@galaxy-io/dls/navigation/CommandPalette";

import type { Role } from "@/gen/latchkey/v1/roles_pb";

import { GRANT_ACCESS_TITLE } from "@/components/binding/constants";
import { GROUP_CREATE_TITLE } from "@/components/group/constants";
import { MEMBER_ADD_TITLE } from "@/components/member/constants";
import { ROLE_CREATE_TITLE } from "@/components/role/constants";

import {
  LATCHKEY_COMMAND_GROUP_CREATE,
  LATCHKEY_COMMAND_GROUP_GO_TO,
  LATCHKEY_COMMAND_GROUP_ROLES,
  LATCHKEY_ROOT_PATH,
} from "@/module/constants";
import {
  useLatchkeyFlowOpen,
  useLatchkeyMountedBase,
  useLatchkeySearchUpdate,
} from "@/module/hooks";
import {
  LATCHKEY_NAV_ITEM_TO_COMMAND_ID_MAP,
  LATCHKEY_NAV_ITEM_TO_ICON_MAP,
  LATCHKEY_NAV_ITEM_TO_KEYWORDS_MAP,
  LATCHKEY_NAV_ITEM_TO_LABEL_MAP,
  LATCHKEY_NAV_ITEM_TO_PATH_MAP,
  LATCHKEY_NAV_ITEMS,
} from "@/module/nav";
import { createLatchkeyFlowSearch, LatchkeyPath } from "@/module/paths";
import type { LatchkeyLayoutSearch } from "@/module/schemas";
import { Flow, LatchkeyNavItem } from "@/module/types";

import { createListRolesInput, useListRolesQuery } from "@/api/queries/roles";

const LATCHKEY_CREATE_COMMANDS = [
  { id: "new-role", label: ROLE_CREATE_TITLE, to: LatchkeyPath.ROLES, flow: Flow.CREATE_ROLE },
  {
    id: "add-member",
    label: MEMBER_ADD_TITLE,
    to: LatchkeyPath.MEMBERS,
    flow: Flow.ADD_MEMBER,
  },
  {
    id: "new-group",
    label: GROUP_CREATE_TITLE,
    to: LatchkeyPath.GROUPS,
    flow: Flow.CREATE_GROUP,
  },
  {
    id: "grant-access",
    label: GRANT_ACCESS_TITLE,
    to: LatchkeyPath.BINDINGS,
    flow: Flow.GRANT_ACCESS,
  },
];

export interface UseLatchkeyCommandItemsInput {
  tenant: string;
  base?: string;
  transport?: Transport;
}

export const useLatchkeyCommandItems = ({
  tenant,
  base,
  transport,
}: UseLatchkeyCommandItemsInput): CommandPaletteItem[] => {
  const navigate = useNavigate();
  const mountedBase = useLatchkeyMountedBase();
  const openFlow = useLatchkeyFlowOpen();
  const updateSearch = useLatchkeySearchUpdate<LatchkeyLayoutSearch>();

  const { data: rolesData } = useListRolesQuery({
    input: createListRolesInput(tenant),
    options: { transport },
  });

  return useMemo(() => {
    const from = mountedBase ?? base ?? LATCHKEY_ROOT_PATH;

    const navigateFromBase = (to: LatchkeyPath, search?: LatchkeyLayoutSearch) =>
      void navigate({ from, to, search } as Parameters<typeof navigate>[0]);

    const openCreateFlow = (to: LatchkeyPath, flow: Flow) => {
      if (mountedBase) {
        openFlow(flow);
        return;
      }
      navigateFromBase(to, createLatchkeyFlowSearch(flow));
    };

    const openRole = (role: Role["name"]) => {
      if (mountedBase) {
        void updateSearch((prev) => ({
          ...prev,
          ...createLatchkeyFlowSearch(undefined, { role }),
        }));
        return;
      }
      navigateFromBase(LatchkeyPath.ROLES, createLatchkeyFlowSearch(undefined, { role }));
    };

    return [
      ...LATCHKEY_NAV_ITEMS.map((item) => ({
        id: LATCHKEY_NAV_ITEM_TO_COMMAND_ID_MAP[item],
        label: LATCHKEY_NAV_ITEM_TO_LABEL_MAP[item],
        icon: LATCHKEY_NAV_ITEM_TO_ICON_MAP[item],
        group: LATCHKEY_COMMAND_GROUP_GO_TO,
        keywords: LATCHKEY_NAV_ITEM_TO_KEYWORDS_MAP[item],
        onSelect: () => navigateFromBase(LATCHKEY_NAV_ITEM_TO_PATH_MAP[item]),
      })),
      ...LATCHKEY_CREATE_COMMANDS.map(({ id, label, to, flow }) => ({
        id,
        label,
        icon: PlusIcon,
        group: LATCHKEY_COMMAND_GROUP_CREATE,
        onSelect: () => openCreateFlow(to, flow),
      })),
      ...(rolesData?.roles ?? []).map((role) => ({
        id: `role-${role.name}`,
        label: role.name,
        description: role.description || undefined,
        icon: LATCHKEY_NAV_ITEM_TO_ICON_MAP[LatchkeyNavItem.ROLES],
        group: LATCHKEY_COMMAND_GROUP_ROLES,
        onSelect: () => openRole(role.name),
      })),
    ];
  }, [base, mountedBase, navigate, openFlow, updateSearch, rolesData?.roles]);
};
