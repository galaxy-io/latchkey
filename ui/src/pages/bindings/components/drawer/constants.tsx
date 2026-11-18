import type { TableColumn } from "@galaxy-io/dls/table/types";

import type { Binding } from "@/gen/latchkey/v1/bindings_pb";
import type { Subject } from "@/gen/latchkey/v1/common_pb";

import ActionChips from "@/components/action/ActionChips";
import { BINDING_SCOPE_COLUMN } from "@/components/binding/constants";
import type { BindingKindAccess } from "@/components/binding/types";
import KindName from "@/components/kind/KindName";
import MemberLabel from "@/components/member/MemberLabel";

import { createSubjectMember } from "@/utils/members";

const BINDING_DRAWER_ACCESS_COLUMN_MIN_WIDTH_KIND = 120;
const BINDING_DRAWER_ACCESS_COLUMN_WIDTH_ACTIONS = 360;

export const BINDING_DRAWER_ACCESS_COLUMNS: TableColumn<BindingKindAccess>[] = [
  {
    id: "kind",
    header: "Kind",
    isRowHeader: true,
    minWidth: BINDING_DRAWER_ACCESS_COLUMN_MIN_WIDTH_KIND,
    cell: ({ row }) => <KindName name={row.kind.name} />,
  },
  {
    id: "actions",
    header: "Can",
    align: "right",
    width: BINDING_DRAWER_ACCESS_COLUMN_WIDTH_ACTIONS,
    cell: ({ row }) => <ActionChips actions={row.actions} />,
  },
];

export const BINDING_DRAWER_SCOPES_COLUMNS: TableColumn<Binding>[] = [
  { ...BINDING_SCOPE_COLUMN, isRowHeader: true },
];

export const BINDING_DRAWER_MEMBERS_COLUMNS: TableColumn<Subject>[] = [
  {
    id: "member",
    header: "Member",
    isRowHeader: true,
    cell: ({ row }) => <MemberLabel member={createSubjectMember(row)} />,
  },
];
