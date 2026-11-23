import { type FC, type RefObject, useMemo } from "react";

import { MagnifyingGlassIcon, PlusIcon } from "@phosphor-icons/react";

import Button, { ButtonSize, ButtonVariant } from "@galaxy-io/dls/buttons/Button";
import { useEndReached } from "@galaxy-io/dls/hooks/useEndReached";
import Box from "@galaxy-io/dls/layout/Box";
import EmptyLayout from "@galaxy-io/dls/layout/EmptyLayout";
import Grid from "@galaxy-io/dls/layout/Grid";
import PageLayout from "@galaxy-io/dls/layout/PageLayout";
import PendingLayout from "@galaxy-io/dls/layout/PendingLayout";
import ScrollArea from "@galaxy-io/dls/layout/ScrollArea";

import type { SubjectRecord } from "@/gen/latchkey/v1/subjects_pb";

import ListSearch from "@/components/ListSearch";
import { MEMBER_ADD_TITLE } from "@/components/member/constants";

import MemberCard from "@/pages/members/components/card/MemberCard";
import { MEMBERS_GRID_MIN_COLUMN_WIDTH } from "@/pages/members/constants";

import {
  useLatchkeyDrawerOpen,
  useLatchkeyFlowOpen,
  useLatchkeyLayoutSearch,
  useLatchkeyTenant,
  useListSearch,
} from "@/module/hooks";
import { Flow } from "@/module/types";

import { createSearchSubjectsInput, useListSubjectsInfiniteQuery } from "@/api/queries/subjects";

import { formatSubjectKey } from "@/utils/subjects";

const MembersPage: FC = () => {
  const tenant = useLatchkeyTenant();
  const search = useListSearch();
  const { member: activeMemberKey } = useLatchkeyLayoutSearch();
  const openDrawer = useLatchkeyDrawerOpen();
  const openFlow = useLatchkeyFlowOpen();

  const { data, isLoading, hasNextPage, isFetchingNextPage, fetchNextPage } =
    useListSubjectsInfiniteQuery({ input: createSearchSubjectsInput(tenant, search) });

  const members = useMemo(() => data?.pages.flatMap((page) => page.subjects) ?? [], [data?.pages]);
  const endRef = useEndReached({
    onEndReached: hasNextPage ? () => void fetchNextPage() : undefined,
    isEnabled: !isFetchingNextPage,
    itemCount: members.length,
  });

  const handleMemberClick = (record: SubjectRecord) => {
    openDrawer({ member: formatSubjectKey(record.subject) });
  };

  const handleAdd = () => openFlow(Flow.ADD_MEMBER);

  const renderContent = () => {
    if (isLoading) {
      return <PendingLayout />;
    }

    if (!members.length && search.q) {
      return <EmptyLayout icon={MagnifyingGlassIcon} header="No members match your search" />;
    }

    if (!members.length) {
      return (
        <EmptyLayout
          header="No members yet"
          description="Members arrive from your directory, on their first sign-in, or when you add them by their identity provider ID."
          actions={
            <Button
              label={MEMBER_ADD_TITLE}
              icon={PlusIcon}
              variant={ButtonVariant.PRIMARY}
              size={ButtonSize.LARGE}
              onClick={handleAdd}
            />
          }
        />
      );
    }

    return (
      <ScrollArea ariaLabel="Members">
        <Box padding={16}>
          <Grid
            columns={`repeat(auto-fill, minmax(${MEMBERS_GRID_MIN_COLUMN_WIDTH}px, 1fr))`}
            gap={12}
          >
            {members.map((record) => {
              const key = formatSubjectKey(record.subject);
              return (
                <MemberCard
                  key={key}
                  record={record}
                  isSelected={key === activeMemberKey}
                  onClick={() => handleMemberClick(record)}
                />
              );
            })}
          </Grid>
          <div ref={endRef as RefObject<HTMLDivElement>} />
        </Box>
      </ScrollArea>
    );
  };

  return (
    <PageLayout
      header="Members"
      actions={
        <Button
          label={MEMBER_ADD_TITLE}
          icon={PlusIcon}
          variant={ButtonVariant.PRIMARY}
          onClick={handleAdd}
        />
      }
      toolbar={<ListSearch placeholder="Search members by name, email or ID" />}
    >
      {renderContent()}
    </PageLayout>
  );
};

export default MembersPage;
