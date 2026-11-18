import type { FC } from "react";

import { MagnifyingGlassIcon } from "@phosphor-icons/react";

import EmptyLayout from "@galaxy-io/dls/layout/EmptyLayout";
import Flex, { FlexDirection } from "@galaxy-io/dls/layout/Flex";
import InfiniteTable from "@galaxy-io/dls/table/InfiniteTable";

import type { Role } from "@/gen/latchkey/v1/roles_pb";

import { ROLES_TABLE_COLUMNS } from "@/pages/roles/components/table/constants";

interface RolesTableProps {
  roles: Role[];
  activeRoleName: Role["name"] | undefined;
  onRoleClick: (role: Role) => void;
}

const RolesTable: FC<RolesTableProps> = ({ roles, activeRoleName, onRoleClick }) => (
  <Flex direction={FlexDirection.COLUMN} grow={1} basis={0} minHeight={0}>
    <InfiniteTable<Role>
      ariaLabel="Roles"
      columns={ROLES_TABLE_COLUMNS}
      data={roles}
      getRowId={(row) => row.name}
      activeRowId={activeRoleName ?? null}
      onRowClick={onRoleClick}
      emptyState={<EmptyLayout icon={MagnifyingGlassIcon} header="No roles match your search" />}
    />
  </Flex>
);

export default RolesTable;
