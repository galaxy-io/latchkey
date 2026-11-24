import type { TableColumn } from "@galaxy-io/dls/table/types";

import type { Binding } from "@/gen/latchkey/v1/bindings_pb";

import ActionChips from "@/components/action/ActionChips";
import { BINDING_MEMBER_COLUMN, BINDING_SCOPE_COLUMN } from "@/components/binding/constants";
import KindName from "@/components/kind/KindName";
import MemberLabel from "@/components/member/MemberLabel";

import type { RolePermissionGroup } from "@/pages/roles/types";

const ROLE_DRAWER_PERMISSIONS_COLUMN_MIN_WIDTH_KIND = 120;
const ROLE_DRAWER_PERMISSIONS_COLUMN_WIDTH_ACTIONS = 360;

export const ROLE_DRAWER_PERMISSIONS_COLUMNS: TableColumn<RolePermissionGroup>[] = [
  {
    id: "kind",
    header: "Kind",
    isRowHeader: true,
    minWidth: ROLE_DRAWER_PERMISSIONS_COLUMN_MIN_WIDTH_KIND,
    cell: ({ row }) => <KindName name={row.kindPattern} />,
  },
  {
    id: "actions",
    header: "Actions",
    align: "right",
    width: ROLE_DRAWER_PERMISSIONS_COLUMN_WIDTH_ACTIONS,
    cell: ({ row }) => <ActionChips actions={row.actions} />,
  },
];

export const ROLE_DRAWER_BINDINGS_COLUMNS: TableColumn<Binding>[] = [
  { ...BINDING_MEMBER_COLUMN, cell: ({ row }) => <MemberLabel member={row.member} /> },
  { ...BINDING_SCOPE_COLUMN, align: "right" },
];
