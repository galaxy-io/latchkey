import { AvatarSize } from "@galaxy-io/dls/avatar/Avatar";
import type { TableColumn } from "@galaxy-io/dls/table/types";

import type { Binding } from "@/gen/latchkey/v1/bindings_pb";

import BindingScope from "@/components/binding/BindingScope";
import MemberLabel from "@/components/member/MemberLabel";
import RoleName from "@/components/role/RoleName";

export const BINDING_SCOPE_TENANT_LABEL = "Tenant";
export const BINDING_SCOPE_RESOURCE_LABEL = "Resource";
export const GRANT_ACCESS_TITLE = "Grant access";
export const BINDING_SCOPE_MIN_WIDTH = 320;
export const BINDING_ADD_RESOURCE_TITLE = "Add a resource";

const BINDING_COLUMN_MIN_WIDTH_MEMBER = 200;
const BINDING_COLUMN_WIDTH_ROLE = 180;

export const BINDING_MEMBER_COLUMN: TableColumn<Binding> = {
  id: "member",
  header: "Member",
  isRowHeader: true,
  minWidth: BINDING_COLUMN_MIN_WIDTH_MEMBER,
  cell: ({ row }) => <MemberLabel member={row.member} size={AvatarSize.SMALL} />,
};

export const BINDING_ROLE_COLUMN: TableColumn<Binding, string> = {
  id: "role",
  header: "Role",
  accessor: (row) => row.role,
  width: BINDING_COLUMN_WIDTH_ROLE,
  cell: ({ value }) => <RoleName name={value} />,
};

export const BINDING_SCOPE_COLUMN: TableColumn<Binding> = {
  id: "scope",
  header: "Scope",
  minWidth: BINDING_SCOPE_MIN_WIDTH,
  cell: ({ row }) => <BindingScope scope={row.scope} />,
};
