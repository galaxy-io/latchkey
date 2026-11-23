import type { FC } from "react";

import { PlusIcon } from "@phosphor-icons/react";

import Button, { ButtonVariant } from "@galaxy-io/dls/buttons/Button";
import PageLayout from "@galaxy-io/dls/layout/PageLayout";

import type { Role } from "@/gen/latchkey/v1/roles_pb";

import ListSearch from "@/components/ListSearch";
import { ROLE_CREATE_TITLE } from "@/components/role/constants";

import RolesTable from "@/pages/roles/components/table/RolesTable";
import { filterRoles } from "@/pages/roles/utils";

import {
  useLatchkeyDrawerOpen,
  useLatchkeyFlowOpen,
  useLatchkeyLayoutSearch,
  useLatchkeyTenant,
  useListSearch,
} from "@/module/hooks";
import { Flow } from "@/module/types";

import { createListRolesInput, useSuspenseListRolesQuery } from "@/api/queries/roles";

const RolesPage: FC = () => {
  const tenant = useLatchkeyTenant();
  const { q } = useListSearch();
  const { role: activeRoleName } = useLatchkeyLayoutSearch();
  const openDrawer = useLatchkeyDrawerOpen();
  const openFlow = useLatchkeyFlowOpen();

  const { data } = useSuspenseListRolesQuery({
    input: createListRolesInput(tenant),
  });
  const roles = filterRoles(data.roles, q);

  const handleRoleClick = (role: Role) => {
    openDrawer({ role: role.name });
  };

  return (
    <PageLayout
      header="Roles"
      actions={
        <Button
          label={ROLE_CREATE_TITLE}
          icon={PlusIcon}
          variant={ButtonVariant.PRIMARY}
          onClick={() => openFlow(Flow.CREATE_ROLE)}
        />
      }
      toolbar={<ListSearch placeholder="Search roles" />}
    >
      <RolesTable roles={roles} activeRoleName={activeRoleName} onRoleClick={handleRoleClick} />
    </PageLayout>
  );
};

export default RolesPage;
