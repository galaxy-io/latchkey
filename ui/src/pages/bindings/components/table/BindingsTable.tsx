import type { FC, ReactNode } from "react";

import Flex, { FlexDirection } from "@galaxy-io/dls/layout/Flex";
import InfiniteTable from "@galaxy-io/dls/table/InfiniteTable";

import type { Binding } from "@/gen/latchkey/v1/bindings_pb";

import BindingsTableRowActions from "@/pages/bindings/components/table/BindingsTableRowActions";
import {
  BINDINGS_TABLE_COLUMN_ID_CREATED_AT,
  BINDINGS_TABLE_COLUMNS,
} from "@/pages/bindings/components/table/constants";

interface BindingsTableProps {
  bindings: Binding[];
  activeBindingId: Binding["id"] | undefined;
  emptyState: ReactNode;
  onBindingClick: (binding: Binding) => void;
  onRemove: (binding: Binding) => void;
}

const BindingsTable: FC<BindingsTableProps> = ({
  bindings,
  activeBindingId,
  emptyState,
  onBindingClick,
  onRemove,
}) => (
  <Flex direction={FlexDirection.COLUMN} grow={1} basis={0} minHeight={0}>
    <InfiniteTable<Binding>
      ariaLabel="Bindings"
      columns={BINDINGS_TABLE_COLUMNS}
      data={bindings}
      getRowId={(row) => row.id}
      activeRowId={activeBindingId ?? null}
      defaultSort={{ columnId: BINDINGS_TABLE_COLUMN_ID_CREATED_AT, isDescending: true }}
      onRowClick={onBindingClick}
      emptyState={emptyState}
      rowActions={(row) => <BindingsTableRowActions binding={row} onRemove={onRemove} />}
    />
  </Flex>
);

export default BindingsTable;
