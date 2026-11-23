import type { FC } from "react";

import Flex, { AlignItems, FlexDirection } from "@galaxy-io/dls/layout/Flex";
import InfiniteTable, { InfiniteTableSize } from "@galaxy-io/dls/table/InfiniteTable";
import { EMPTY_VALUE } from "@galaxy-io/dls/utils/format";

import type { Binding } from "@/gen/latchkey/v1/bindings_pb";
import type { Role } from "@/gen/latchkey/v1/roles_pb";

import CopyableId from "@/components/CopyableId";
import DrawerSection from "@/components/DrawerSection";
import KeyValueList from "@/components/KeyValueList";
import KeyValueListRow from "@/components/KeyValueListRow";
import RoleSource from "@/components/role/RoleSource";

import {
  ROLE_DRAWER_BINDINGS_COLUMNS,
  ROLE_DRAWER_PERMISSIONS_COLUMNS,
} from "@/pages/roles/components/drawer/constants";
import type { RolePermissionGroup } from "@/pages/roles/types";
import { groupRolePermissions } from "@/pages/roles/utils";

import { useLatchkeyTenant } from "@/module/hooks";

import { createListBindingsInput, useListBindingsQuery } from "@/api/queries/bindings";

interface RoleDrawerContentProps {
  role: Role;
  onBindingClick: (binding: Binding) => void;
}

const RoleDrawerContent: FC<RoleDrawerContentProps> = ({ role, onBindingClick }) => {
  const tenant = useLatchkeyTenant();
  const groups = groupRolePermissions(role.permissions);
  const { data, isLoading, isError } = useListBindingsQuery({
    input: createListBindingsInput(tenant, { role: role.name }),
  });
  const bindings = data?.bindings ?? [];

  return (
    <Flex direction={FlexDirection.COLUMN} alignItems={AlignItems.STRETCH} gap={12}>
      <KeyValueList>
        <KeyValueListRow
          label="Name"
          value={<CopyableId value={role.name} ariaLabel="Copy role name" />}
        />
        <KeyValueListRow label="Source" value={<RoleSource isBuiltin={role.builtin} />} />
        <KeyValueListRow label="Description" value={role.description || EMPTY_VALUE} />
      </KeyValueList>
      <DrawerSection
        header="Permissions"
        count={groups.length}
        emptyHeader={role.builtin ? "No kinds registered yet" : "No permissions"}
        emptyMessage={
          role.builtin
            ? "A built-in role's permissions follow the kinds domains register."
            : "This role allows nothing until it holds an action on a kind."
        }
        isFlush
      >
        <InfiniteTable<RolePermissionGroup>
          ariaLabel="Permissions"
          size={InfiniteTableSize.SMALL}
          columns={ROLE_DRAWER_PERMISSIONS_COLUMNS}
          data={groups}
          getRowId={(row) => row.kindPattern}
          hasHeader={false}
        />
      </DrawerSection>
      <DrawerSection
        header="Bindings"
        count={isLoading ? undefined : bindings.length}
        emptyHeader="No bindings yet"
        emptyMessage="Grant it to a member or group to put it to use."
        isLoading={isLoading}
        isError={isError}
        isFlush
      >
        <InfiniteTable<Binding>
          ariaLabel="Bindings"
          size={InfiniteTableSize.SMALL}
          columns={ROLE_DRAWER_BINDINGS_COLUMNS}
          data={bindings}
          getRowId={(row) => row.id}
          onRowClick={onBindingClick}
          hasHeader={false}
        />
      </DrawerSection>
    </Flex>
  );
};

export default RoleDrawerContent;
