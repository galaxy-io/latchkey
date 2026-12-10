import type { TableColumn } from "@galaxy-io/dls/table/types";
import Text, { TextSize, TextVariant } from "@galaxy-io/dls/text/Text";

import { DenyReason, type EffectiveBinding } from "@/gen/latchkey/v1/authorization_pb";
import type { Group } from "@/gen/latchkey/v1/groups_pb";

import BindingScope from "@/components/binding/BindingScope";
import { BINDING_SCOPE_MIN_WIDTH } from "@/components/binding/constants";
import GroupLabel from "@/components/group/GroupLabel";
import GroupSourceLabel from "@/components/group/GroupSourceLabel";
import MemberLabel from "@/components/member/MemberLabel";
import RoleName from "@/components/role/RoleName";

import { createGroupMember } from "@/utils/members";

const MEMBER_DRAWER_ACCESS_COLUMN_WIDTH_ROLE = 160;
const MEMBER_DRAWER_ACCESS_COLUMN_WIDTH_VIA = 140;
const MEMBER_DRAWER_GROUPS_COLUMN_WIDTH_SOURCE = 120;

export const MEMBER_DRAWER_DENY_REASON_TO_LABEL_MAP: Record<DenyReason, string> = {
  [DenyReason.UNSPECIFIED]: "Denied",
  [DenyReason.NO_BINDING]: "No binding grants it",
  [DenyReason.SUBJECT_UNKNOWN]: "This member is unknown",
  [DenyReason.SUBJECT_INACTIVE]: "This member is inactive",
  [DenyReason.REVISION_TIMEOUT]: "Latchkey could not confirm its data in time",
  [DenyReason.IMPERSONATION_NOT_ALLOWED]: "Impersonation allows read only",
  [DenyReason.TENANT_NOT_PROVISIONED]: "This tenant is not provisioned",
  [DenyReason.KIND_RETIRED]: "This kind is retired",
};

export const MEMBER_DRAWER_ACCESS_COLUMNS: TableColumn<EffectiveBinding>[] = [
  {
    id: "role",
    header: "Role",
    width: MEMBER_DRAWER_ACCESS_COLUMN_WIDTH_ROLE,
    isRowHeader: true,
    cell: ({ row }) => <RoleName name={row.binding?.role ?? ""} />,
  },
  {
    id: "scope",
    header: "Scope",
    minWidth: BINDING_SCOPE_MIN_WIDTH,
    cell: ({ row }) => <BindingScope scope={row.binding?.scope} />,
  },
  {
    id: "via",
    header: "Through",
    width: MEMBER_DRAWER_ACCESS_COLUMN_WIDTH_VIA,
    cell: ({ row }) =>
      row.viaGroupId ? (
        <MemberLabel member={createGroupMember(row.viaGroupId)} />
      ) : (
        <Text size={TextSize.BODY_SM} variant={TextVariant.TERTIARY}>
          Direct
        </Text>
      ),
  },
];

export const MEMBER_DRAWER_GROUPS_COLUMNS: TableColumn<Group>[] = [
  {
    id: "name",
    header: "Group",
    isRowHeader: true,
    cell: ({ row }) => <GroupLabel group={row} />,
  },
  {
    id: "source",
    header: "Source",
    width: MEMBER_DRAWER_GROUPS_COLUMN_WIDTH_SOURCE,
    align: "right",
    cell: ({ row }) => <GroupSourceLabel source={row.source} />,
  },
];
