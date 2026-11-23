import type { FC, ReactNode } from "react";

import Flex, { FlexDirection } from "@galaxy-io/dls/layout/Flex";
import InfiniteTable from "@galaxy-io/dls/table/InfiniteTable";

import type { AuditEntry } from "@/gen/latchkey/v1/audit_pb";

import { AUDIT_COLUMNS } from "@/components/audit/constants";

interface AuditTableProps {
  entries: AuditEntry[];
  activeEntryId: AuditEntry["id"] | undefined;
  emptyState: ReactNode;
  isLoading: boolean;
  onEndReached: () => void;
  onEntryClick: (entry: AuditEntry) => void;
}

const AuditTable: FC<AuditTableProps> = ({
  entries,
  activeEntryId,
  emptyState,
  isLoading,
  onEndReached,
  onEntryClick,
}) => (
  <Flex direction={FlexDirection.COLUMN} grow={1} basis={0} minHeight={0}>
    <InfiniteTable<AuditEntry>
      ariaLabel="Audit"
      columns={AUDIT_COLUMNS}
      data={entries}
      getRowId={(row) => row.id}
      activeRowId={activeEntryId ?? null}
      onRowClick={onEntryClick}
      emptyState={emptyState}
      isLoading={isLoading}
      onEndReached={onEndReached}
    />
  </Flex>
);

export default AuditTable;
