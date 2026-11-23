import { type FC, useMemo } from "react";

import { MagnifyingGlassIcon } from "@phosphor-icons/react";

import Button, { ButtonVariant } from "@galaxy-io/dls/buttons/Button";
import SearchInput from "@galaxy-io/dls/inputs/SearchInput";
import EmptyLayout from "@galaxy-io/dls/layout/EmptyLayout";
import Flex, { AlignItems } from "@galaxy-io/dls/layout/Flex";
import FlexItem from "@galaxy-io/dls/layout/FlexItem";
import PageLayout from "@galaxy-io/dls/layout/PageLayout";

import type { AuditEntry } from "@/gen/latchkey/v1/audit_pb";

import AuditEntryDrawer from "@/components/audit/AuditEntryDrawer";
import type { AuditEntity } from "@/components/audit/types";

import AuditEntityFilter from "@/pages/audit/components/AuditEntityFilter";
import AuditTimeframeSwitcher from "@/pages/audit/components/AuditTimeframeSwitcher";
import AuditTable from "@/pages/audit/components/table/AuditTable";
import { AUDIT_DEFAULT_TIMEFRAME } from "@/pages/audit/constants";
import type { AuditTimeframe } from "@/pages/audit/types";
import { getAuditSince } from "@/pages/audit/utils";

import { useAuditSearch, useLatchkeySearchUpdate, useLatchkeyTenant } from "@/module/hooks";
import type { AuditSearch } from "@/module/schemas";

import { useListAuditEntriesInfiniteQuery } from "@/api/queries/audit";

import { LIST_SEARCH_DEBOUNCE_MS } from "@/constants";

const AuditPage: FC = () => {
  const tenant = useLatchkeyTenant();
  const { actor, entity, timeframe, entry: activeEntryId } = useAuditSearch();
  const updateSearch = useLatchkeySearchUpdate<AuditSearch>();
  const since = useMemo(() => getAuditSince(timeframe), [timeframe]);

  const { data, isLoading, hasNextPage, isFetchingNextPage, fetchNextPage } =
    useListAuditEntriesInfiniteQuery({
      input: { tenant, actor: actor ?? "", entity: entity ?? "", since },
    });
  const entries = useMemo(() => data?.pages.flatMap((page) => page.entries) ?? [], [data?.pages]);
  const activeEntry = entries.find((candidate) => candidate.id === activeEntryId);
  const hasFilters = !!actor || !!entity;

  const handleActorSearch = (term: string) => {
    void updateSearch((prev) => ({ ...prev, actor: term.trim() || undefined }), { replace: true });
  };

  const handleEntityChange = (next: AuditEntity | undefined) => {
    void updateSearch((prev) => ({ ...prev, entity: next }), { replace: true });
  };

  const handleTimeframeChange = (next: AuditTimeframe) => {
    void updateSearch(
      (prev) => ({ ...prev, timeframe: next === AUDIT_DEFAULT_TIMEFRAME ? undefined : next }),
      { replace: true },
    );
  };

  const handleClearFilters = () => {
    void updateSearch(({ actor: _, entity: __, ...rest }) => rest, { replace: true });
  };

  const handleEntryClick = (next: AuditEntry) => {
    void updateSearch((prev) => ({ ...prev, entry: next.id }));
  };

  const handleCloseEntry = () => {
    void updateSearch(({ entry: _, ...rest }) => rest, { replace: true });
  };

  return (
    <PageLayout
      header="Audit"
      actions={<AuditTimeframeSwitcher value={timeframe} onChange={handleTimeframeChange} />}
      toolbar={
        <Flex alignItems={AlignItems.CENTER} gap={8} grow={1} minWidth={0}>
          <FlexItem grow={1} minWidth={0}>
            <SearchInput
              ariaLabel="Filter by actor"
              placeholder="Filter by actor, such as user:alice..."
              defaultValue={actor}
              debounceMs={LIST_SEARCH_DEBOUNCE_MS}
              hotKeys={["/"]}
              shouldBindHotKey
              onSearch={handleActorSearch}
              fillWidth
            />
          </FlexItem>
          <AuditEntityFilter value={entity} onChange={handleEntityChange} />
        </Flex>
      }
    >
      <AuditTable
        entries={entries}
        activeEntryId={activeEntryId}
        isLoading={isLoading || isFetchingNextPage}
        onEndReached={() => {
          if (hasNextPage) void fetchNextPage();
        }}
        onEntryClick={handleEntryClick}
        emptyState={
          hasFilters ? (
            <EmptyLayout
              icon={MagnifyingGlassIcon}
              header="No changes match your filters"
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
              header="No changes in the selected timeframe"
              description="Every change to members, groups, roles and bindings appears here with who made it."
            />
          )
        }
      />
      <AuditEntryDrawer
        entry={activeEntry}
        isOpen={!!activeEntryId}
        isLoading={isLoading}
        onClose={handleCloseEntry}
      />
    </PageLayout>
  );
};

export default AuditPage;
