import { type FC, useMemo } from "react";

import { MagnifyingGlassIcon, PlusIcon } from "@phosphor-icons/react";

import Button, { ButtonSize, ButtonVariant } from "@galaxy-io/dls/buttons/Button";
import Box from "@galaxy-io/dls/layout/Box";
import EmptyLayout from "@galaxy-io/dls/layout/EmptyLayout";
import Grid from "@galaxy-io/dls/layout/Grid";
import PageLayout from "@galaxy-io/dls/layout/PageLayout";
import ScrollArea from "@galaxy-io/dls/layout/ScrollArea";

import type { Group } from "@/gen/latchkey/v1/groups_pb";

import { GROUP_CREATE_TITLE } from "@/components/group/constants";
import ListSearch from "@/components/ListSearch";

import GroupCard from "@/pages/groups/components/card/GroupCard";
import { GROUPS_GRID_MIN_COLUMN_WIDTH } from "@/pages/groups/constants";
import { filterGroups } from "@/pages/groups/utils";

import {
  useLatchkeyDrawerOpen,
  useLatchkeyFlowOpen,
  useLatchkeyLayoutSearch,
  useLatchkeyTenant,
  useListSearch,
} from "@/module/hooks";
import { Flow } from "@/module/types";

import { createListGroupsInput, useSuspenseListGroupsQuery } from "@/api/queries/groups";
import { createListSubjectsInput, useSuspenseListSubjectsQuery } from "@/api/queries/subjects";

import { formatSubjectKey } from "@/utils/subjects";

const GroupsPage: FC = () => {
  const tenant = useLatchkeyTenant();
  const { q } = useListSearch();
  const { group: activeGroupId } = useLatchkeyLayoutSearch();
  const openDrawer = useLatchkeyDrawerOpen();
  const openFlow = useLatchkeyFlowOpen();

  const { data } = useSuspenseListGroupsQuery({
    input: createListGroupsInput(tenant),
  });
  const { data: subjectsData } = useSuspenseListSubjectsQuery({
    input: createListSubjectsInput(tenant),
  });

  const groups = filterGroups(data.groups, q);
  const records = useMemo(
    () =>
      new Map(subjectsData.subjects.map((record) => [formatSubjectKey(record.subject), record])),
    [subjectsData.subjects],
  );

  const handleCreate = () => openFlow(Flow.CREATE_GROUP);

  const handleGroupClick = (group: Group) => {
    openDrawer({ group: group.id });
  };

  return (
    <PageLayout
      header="Groups"
      actions={
        <Button
          label={GROUP_CREATE_TITLE}
          icon={PlusIcon}
          variant={ButtonVariant.PRIMARY}
          onClick={handleCreate}
        />
      }
      toolbar={<ListSearch placeholder="Search groups" />}
    >
      {groups.length === 0 && q && (
        <EmptyLayout icon={MagnifyingGlassIcon} header="No groups match your search" />
      )}
      {groups.length === 0 && !q && (
        <EmptyLayout
          header="No groups yet"
          description="A group gives the same roles to everyone in it."
          actions={
            <Button
              label={GROUP_CREATE_TITLE}
              icon={PlusIcon}
              variant={ButtonVariant.PRIMARY}
              size={ButtonSize.LARGE}
              onClick={handleCreate}
            />
          }
        />
      )}
      {groups.length > 0 && (
        <ScrollArea ariaLabel="Groups">
          <Box padding={16}>
            <Grid
              columns={`repeat(auto-fill, minmax(${GROUPS_GRID_MIN_COLUMN_WIDTH}px, 1fr))`}
              gap={12}
            >
              {groups.map((group) => (
                <GroupCard
                  key={group.id}
                  group={group}
                  records={records}
                  isSelected={group.id === activeGroupId}
                  onClick={() => handleGroupClick(group)}
                />
              ))}
            </Grid>
          </Box>
        </ScrollArea>
      )}
    </PageLayout>
  );
};

export default GroupsPage;
