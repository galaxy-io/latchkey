import { type FC, useMemo } from "react";

import { MagnifyingGlassIcon, PlusIcon } from "@phosphor-icons/react";

import Button, { ButtonSize, ButtonVariant } from "@galaxy-io/dls/buttons/Button";
import SelectInput from "@galaxy-io/dls/inputs/SelectInput";
import Box from "@galaxy-io/dls/layout/Box";
import EmptyLayout from "@galaxy-io/dls/layout/EmptyLayout";
import Flex, { AlignItems } from "@galaxy-io/dls/layout/Flex";
import FlexItem from "@galaxy-io/dls/layout/FlexItem";
import PageLayout from "@galaxy-io/dls/layout/PageLayout";

import type { Binding } from "@/gen/latchkey/v1/bindings_pb";

import { GRANT_ACCESS_TITLE } from "@/components/binding/constants";
import ListSearch from "@/components/ListSearch";
import { createRoleOptions } from "@/components/role/utils";

import BindingRemoveDialog from "@/pages/bindings/components/BindingRemoveDialog";
import BindingsTable from "@/pages/bindings/components/table/BindingsTable";
import {
  BINDINGS_FILTER_SELECT_WIDTH,
  BINDINGS_SCOPE_FILTER_OPTIONS,
} from "@/pages/bindings/constants";
import { useBindingRemove } from "@/pages/bindings/hooks/useBindingRemove";
import { filterBindings } from "@/pages/bindings/utils";

import {
  useBindingsSearch,
  useLatchkeyDrawerOpen,
  useLatchkeyFlowOpen,
  useLatchkeyLayoutSearch,
  useLatchkeySearchUpdate,
  useLatchkeyTenant,
} from "@/module/hooks";
import type { BindingsSearch, LatchkeyLayoutSearch } from "@/module/schemas";
import { Flow } from "@/module/types";

import { createListBindingsInput, useSuspenseListBindingsQuery } from "@/api/queries/bindings";
import { createListGroupsInput, useSuspenseListGroupsQuery } from "@/api/queries/groups";
import { createListRolesInput, useSuspenseListRolesQuery } from "@/api/queries/roles";
import { createListSubjectsInput, useSuspenseListSubjectsQuery } from "@/api/queries/subjects";

import { createMemberNameLookup } from "@/utils/members";

const BindingsPage: FC = () => {
  const tenant = useLatchkeyTenant();
  const { q, roleFilter, scopeFilter } = useBindingsSearch();
  const { binding: activeBindingId } = useLatchkeyLayoutSearch();
  const updateSearch = useLatchkeySearchUpdate<BindingsSearch & LatchkeyLayoutSearch>();
  const openDrawer = useLatchkeyDrawerOpen();
  const openFlow = useLatchkeyFlowOpen();

  const { data } = useSuspenseListBindingsQuery({ input: createListBindingsInput(tenant) });
  const { data: rolesData } = useSuspenseListRolesQuery({ input: createListRolesInput(tenant) });
  const roleOptions = useMemo(() => createRoleOptions(rolesData.roles), [rolesData.roles]);
  const { data: groupsData } = useSuspenseListGroupsQuery({ input: createListGroupsInput(tenant) });
  const { data: subjectsData } = useSuspenseListSubjectsQuery({
    input: createListSubjectsInput(tenant),
  });
  const remove = useBindingRemove();

  const bindings = useMemo(() => {
    const getMemberName = createMemberNameLookup(groupsData.groups, subjectsData.subjects);
    return filterBindings(data.bindings, {
      q,
      roleFilter,
      scopeFilter,
      getMemberName: (binding) => getMemberName(binding.member),
    });
  }, [data.bindings, groupsData.groups, subjectsData.subjects, q, roleFilter, scopeFilter]);

  const hasFilters = !!q || !!roleFilter || !!scopeFilter;

  const handleGrant = () => openFlow(Flow.GRANT_ACCESS);

  const handleBindingClick = (binding: Binding) => {
    openDrawer({ binding: binding.id });
  };

  const handleClearFilters = () => {
    void updateSearch(({ q: _, roleFilter: __, scopeFilter: ___, ...rest }) => rest, {
      replace: true,
    });
  };

  return (
    <PageLayout
      header="Bindings"
      actions={
        <Button
          label={GRANT_ACCESS_TITLE}
          icon={PlusIcon}
          variant={ButtonVariant.PRIMARY}
          onClick={handleGrant}
        />
      }
      toolbar={
        <Flex alignItems={AlignItems.CENTER} gap={8} grow={1} minWidth={0}>
          <FlexItem grow={1} minWidth={0}>
            <ListSearch placeholder="Search members, roles and resources" />
          </FlexItem>
          <Box width={BINDINGS_FILTER_SELECT_WIDTH}>
            <SelectInput
              ariaLabel="Role"
              placeholder="All roles"
              options={roleOptions}
              value={roleFilter ?? null}
              onChange={(next) =>
                void updateSearch((prev) => ({ ...prev, roleFilter: next ?? undefined }), {
                  replace: true,
                })
              }
              isSearchable
              isClearable
              fillWidth
            />
          </Box>
          <Box width={BINDINGS_FILTER_SELECT_WIDTH}>
            <SelectInput
              ariaLabel="Scope"
              placeholder="All scopes"
              options={BINDINGS_SCOPE_FILTER_OPTIONS}
              value={scopeFilter ?? null}
              onChange={(next) =>
                void updateSearch((prev) => ({ ...prev, scopeFilter: next ?? undefined }), {
                  replace: true,
                })
              }
              isClearable
              fillWidth
            />
          </Box>
        </Flex>
      }
    >
      <BindingsTable
        bindings={bindings}
        activeBindingId={activeBindingId}
        onBindingClick={handleBindingClick}
        onRemove={remove.open}
        emptyState={
          hasFilters ? (
            <EmptyLayout
              icon={MagnifyingGlassIcon}
              header="No bindings match your filters"
              actions={
                <Button
                  label="Clear filters"
                  variant={ButtonVariant.SECONDARY}
                  onClick={handleClearFilters}
                />
              }
            />
          ) : (
            <EmptyLayout
              header="No bindings yet"
              description="A binding gives a member a role across the tenant or on one resource."
              actions={
                <Button
                  label={GRANT_ACCESS_TITLE}
                  icon={PlusIcon}
                  variant={ButtonVariant.PRIMARY}
                  size={ButtonSize.LARGE}
                  onClick={handleGrant}
                />
              }
            />
          )
        }
      />
      <BindingRemoveDialog {...remove.dialogProps} />
    </PageLayout>
  );
};

export default BindingsPage;
