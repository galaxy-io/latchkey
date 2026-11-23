import { type FC, useMemo } from "react";

import { css } from "@linaria/core";
import { styled } from "@linaria/react";
import { MagnifyingGlassIcon, PlusIcon } from "@phosphor-icons/react";

import GalaxyLatchkeyWordmark from "@galaxy-io/dls/brand/GalaxyLatchkeyWordmark";
import Button, { ButtonVariant } from "@galaxy-io/dls/buttons/Button";
import Chip, { ChipSize } from "@galaxy-io/dls/chips/Chip";
import EmptyLayout from "@galaxy-io/dls/layout/EmptyLayout";
import Flex, { AlignItems, FlexDirection } from "@galaxy-io/dls/layout/Flex";
import PageLayout from "@galaxy-io/dls/layout/PageLayout";
import ScrollArea from "@galaxy-io/dls/layout/ScrollArea";
import { HAIRLINE_WIDTH } from "@galaxy-io/dls/styles/mixins";
import { t } from "@galaxy-io/dls/theme/tokens/t";

import type { Binding } from "@/gen/latchkey/v1/bindings_pb";
import type { Role } from "@/gen/latchkey/v1/roles_pb";

import { GRANT_ACCESS_TITLE } from "@/components/binding/constants";
import ListSearch from "@/components/ListSearch";

import AccessViewSwitcher from "@/pages/access/components/AccessViewSwitcher";
import AccessAuditWidget from "@/pages/access/components/audit/AccessAuditWidget";
import AccessShapeWidget from "@/pages/access/components/shape/AccessShapeWidget";
import { ACCESS_SHAPE_FILTER_TO_LABEL_MAP } from "@/pages/access/components/shape/constants";
import AccessTreeWidget from "@/pages/access/components/tree/AccessTreeWidget";
import {
  ACCESS_BLOCK_STACK_MAX_WIDTH,
  ACCESS_DEFAULT_VIEW,
  ACCESS_LAYOUT_CONTAINER_NAME,
  ACCESS_SHAPE_WIDTH,
  ACCESS_VIEW_TO_TREE_HEADER_MAP,
  ACCESS_WORDMARK_SIZE,
} from "@/pages/access/constants";
import { useAccessScrollTakeover } from "@/pages/access/hooks/useAccessScrollTakeover";
import type { AccessShapeFilter, AccessView } from "@/pages/access/types";
import {
  ACCESS_VIEW_TO_TREE_BUILDER_MAP,
  filterAccessShape,
  filterAccessTree,
  pruneAccessTree,
} from "@/pages/access/utils";

import {
  useAccessSearch,
  useLatchkeyDrawerOpen,
  useLatchkeyFlowOpen,
  useLatchkeySearchUpdate,
  useLatchkeyTenant,
} from "@/module/hooks";
import type { AccessSearch, LatchkeyLayoutSearch } from "@/module/schemas";
import { Flow } from "@/module/types";

import { createListBindingsInput, useSuspenseListBindingsQuery } from "@/api/queries/bindings";
import { createListDomainsInput, useSuspenseListDomainsQuery } from "@/api/queries/domains";
import { createListGroupsInput, useSuspenseListGroupsQuery } from "@/api/queries/groups";
import { createListKindsInput, useSuspenseListKindsQuery } from "@/api/queries/kinds";
import { createListRolesInput, useSuspenseListRolesQuery } from "@/api/queries/roles";
import { createListSubjectsInput, useSuspenseListSubjectsQuery } from "@/api/queries/subjects";

import { createMemberNameLookup } from "@/utils/members";

const ACCESS_PAGE_SCROLL_CSS = css`
  container-type: size;
`;

const ACCESS_AUDIT_TAKEOVER_HEIGHT = `calc(100cqh + ${HAIRLINE_WIDTH})`;

const AccessLayout = styled.div`
  container: ${ACCESS_LAYOUT_CONTAINER_NAME} / inline-size;
  width: 100%;
`;

const AccessBlock = styled.div`
  display: grid;
  grid-template-columns: minmax(0, 1fr) ${ACCESS_SHAPE_WIDTH}px;
  gap: ${t.space[12]};

  & > :last-child {
    align-self: start;
  }

  @container ${ACCESS_LAYOUT_CONTAINER_NAME} (max-width: ${ACCESS_BLOCK_STACK_MAX_WIDTH}px) {
    grid-template-columns: minmax(0, 1fr);

    & > :last-child {
      order: -1;
    }
  }
`;

const AccessPage: FC = () => {
  const tenant = useLatchkeyTenant();
  const { q = "", view, shape } = useAccessSearch();
  const updateSearch = useLatchkeySearchUpdate<AccessSearch & LatchkeyLayoutSearch>();
  const openDrawer = useLatchkeyDrawerOpen();
  const openFlow = useLatchkeyFlowOpen();
  const { scrollRef, takeoverRef } = useAccessScrollTakeover();

  const { data: kindsData } = useSuspenseListKindsQuery({ input: createListKindsInput() });
  const { data: domainsData } = useSuspenseListDomainsQuery({ input: createListDomainsInput() });
  const { data: rolesData } = useSuspenseListRolesQuery({ input: createListRolesInput(tenant) });
  const { data: bindingsData } = useSuspenseListBindingsQuery({
    input: createListBindingsInput(tenant),
  });
  const { data: groupsData } = useSuspenseListGroupsQuery({ input: createListGroupsInput(tenant) });
  const { data: subjectsData } = useSuspenseListSubjectsQuery({
    input: createListSubjectsInput(tenant),
  });

  const tree = useMemo(() => {
    const built = ACCESS_VIEW_TO_TREE_BUILDER_MAP[view ?? ACCESS_DEFAULT_VIEW](
      kindsData.kinds,
      rolesData.roles,
      filterAccessShape(bindingsData.bindings, rolesData.roles, shape),
    );
    return shape ? pruneAccessTree(built) : built;
  }, [view, shape, kindsData.kinds, rolesData.roles, bindingsData.bindings]);
  const visibleTree = useMemo(
    () =>
      filterAccessTree(
        tree,
        q,
        createMemberNameLookup(groupsData.groups, subjectsData.subjects),
        domainsData.domains,
      ),
    [tree, q, groupsData.groups, subjectsData.subjects, domainsData.domains],
  );

  const handleBindingClick = (binding: Binding) => {
    openDrawer({ binding: binding.id });
  };

  const handleViewChange = (next: AccessView) => {
    void updateSearch(
      (prev) => ({ ...prev, view: next === ACCESS_DEFAULT_VIEW ? undefined : next }),
      { replace: true },
    );
  };

  const handleShapeChange = (next: AccessShapeFilter | undefined) => {
    void updateSearch((prev) => ({ ...prev, shape: next }), { replace: true });
  };

  const handleRoleClick = (role: Role) => {
    openDrawer({ role: role.name });
  };

  return (
    <PageLayout
      header={<GalaxyLatchkeyWordmark size={ACCESS_WORDMARK_SIZE} ariaLabel="Latchkey" />}
      actions={
        <Flex alignItems={AlignItems.CENTER} gap={8}>
          <AccessViewSwitcher value={view} onChange={handleViewChange} />
          <Button
            label={GRANT_ACCESS_TITLE}
            icon={PlusIcon}
            variant={ButtonVariant.PRIMARY}
            onClick={() => openFlow(Flow.GRANT_ACCESS)}
          />
        </Flex>
      }
      toolbar={<ListSearch placeholder="Search domains, kinds, roles and members" />}
    >
      <ScrollArea ariaLabel="Access" ref={scrollRef} className={ACCESS_PAGE_SCROLL_CSS}>
        <AccessLayout>
          <Flex direction={FlexDirection.COLUMN} padding={16}>
            <AccessBlock>
              <AccessTreeWidget
                key={view}
                header={ACCESS_VIEW_TO_TREE_HEADER_MAP[view ?? ACCESS_DEFAULT_VIEW]}
                tree={visibleTree}
                isSearching={!!q || !!shape}
                actions={
                  shape && (
                    <Chip
                      label={ACCESS_SHAPE_FILTER_TO_LABEL_MAP[shape]}
                      size={ChipSize.SMALL}
                      onDismiss={() => handleShapeChange(undefined)}
                    />
                  )
                }
                onBindingClick={handleBindingClick}
                onRoleClick={handleRoleClick}
                emptyState={
                  q || shape ? (
                    <EmptyLayout icon={MagnifyingGlassIcon} header="No access matches" />
                  ) : (
                    <EmptyLayout
                      header="No kinds yet"
                      description="Each domain registers its kinds with Latchkey when its service starts."
                    />
                  )
                }
              />
              <AccessShapeWidget
                roles={rolesData.roles}
                bindings={bindingsData.bindings}
                value={shape}
                onChange={handleShapeChange}
              />
            </AccessBlock>
          </Flex>
        </AccessLayout>
        <Flex
          ref={takeoverRef}
          direction={FlexDirection.COLUMN}
          height={ACCESS_AUDIT_TAKEOVER_HEIGHT}
        >
          <AccessAuditWidget />
        </Flex>
      </ScrollArea>
    </PageLayout>
  );
};

export default AccessPage;
