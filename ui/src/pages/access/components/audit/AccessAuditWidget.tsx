import type { FC } from "react";

import { css } from "@linaria/core";
import { ArrowRightIcon } from "@phosphor-icons/react";

import Button, { ButtonSize, ButtonVariant } from "@galaxy-io/dls/buttons/Button";
import EmptyLayout, { EmptyLayoutSize } from "@galaxy-io/dls/layout/EmptyLayout";
import InfiniteTable from "@galaxy-io/dls/table/InfiniteTable";
import Widget from "@galaxy-io/dls/widget/Widget";

import type { AuditEntry } from "@/gen/latchkey/v1/audit_pb";

import AuditEntryDrawer from "@/components/audit/AuditEntryDrawer";
import { AUDIT_COLUMNS } from "@/components/audit/constants";
import RouterLink from "@/components/RouterLink";

import { useAccessSearch, useLatchkeySearchUpdate, useLatchkeyTenant } from "@/module/hooks";
import { createLatchkeyHref, LatchkeyPath } from "@/module/paths";
import type { AccessSearch } from "@/module/schemas";

import { useListAuditEntriesInfiniteQuery } from "@/api/queries/audit";

const ACCESS_AUDIT_WIDGET_CSS = css`
  flex: 1 1 0;
  min-height: 0;
  border-inline: none;
  border-bottom: none;
  border-radius: 0;
`;

const AccessAuditWidget: FC = () => {
  const tenant = useLatchkeyTenant();
  const { entry: activeEntryId } = useAccessSearch();
  const updateSearch = useLatchkeySearchUpdate<AccessSearch>();
  const { data, isLoading, hasNextPage, isFetchingNextPage, fetchNextPage } =
    useListAuditEntriesInfiniteQuery({ input: { tenant, actor: "", entity: "" } });
  const entries = data?.pages.flatMap((page) => page.entries) ?? [];

  const handleEntryClick = (next: AuditEntry) => {
    void updateSearch((prev) => ({ ...prev, entry: next.id }));
  };

  const handleCloseEntry = () => {
    void updateSearch(({ entry: _, ...rest }) => rest, { replace: true });
  };

  return (
    <>
      <Widget
        className={ACCESS_AUDIT_WIDGET_CSS}
        isFlush
        gap={0}
        header="Audit"
        actions={
          <Button
            label="View all"
            icon={ArrowRightIcon}
            isIconTrailing
            variant={ButtonVariant.TERTIARY}
            size={ButtonSize.SMALL}
            href={createLatchkeyHref(LatchkeyPath.AUDIT)}
            as={RouterLink}
          />
        }
      >
        <InfiniteTable<AuditEntry>
          ariaLabel="Audit"
          columns={AUDIT_COLUMNS}
          data={entries}
          getRowId={(row) => row.id}
          activeRowId={activeEntryId ?? null}
          onRowClick={handleEntryClick}
          isLoading={isLoading || isFetchingNextPage}
          onEndReached={() => {
            if (hasNextPage) void fetchNextPage();
          }}
          emptyState={<EmptyLayout size={EmptyLayoutSize.SMALL} header="No changes yet" />}
        />
      </Widget>
      <AuditEntryDrawer
        entry={entries.find((candidate) => candidate.id === activeEntryId)}
        isOpen={!!activeEntryId}
        isLoading={isLoading || isFetchingNextPage}
        onClose={handleCloseEntry}
      />
    </>
  );
};

export default AccessAuditWidget;
