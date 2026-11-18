import { AvatarSize } from "@galaxy-io/dls/avatar/Avatar";
import type { TableColumn } from "@galaxy-io/dls/table/types";

import type { Binding } from "@/gen/latchkey/v1/bindings_pb";
import type { SubjectRecord } from "@/gen/latchkey/v1/subjects_pb";

import { BINDING_ROLE_COLUMN, BINDING_SCOPE_COLUMN } from "@/components/binding/constants";
import SubjectLabel from "@/components/member/SubjectLabel";

export const GROUP_DRAWER_ACCESS_COLUMNS: TableColumn<Binding>[] = [
  BINDING_ROLE_COLUMN,
  { ...BINDING_SCOPE_COLUMN, align: "right" },
];

const GROUP_DRAWER_MEMBER_COLUMN: TableColumn<SubjectRecord> = {
  id: "member",
  header: "Member",
  isRowHeader: true,
  cell: ({ row }) => <SubjectLabel record={row} size={AvatarSize.SMALL} />,
};

export const GROUP_DRAWER_MEMBERS_COLUMNS: TableColumn<SubjectRecord>[] = [
  GROUP_DRAWER_MEMBER_COLUMN,
];
