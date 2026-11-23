import type { FC, ReactNode } from "react";

import Flex, { FlexDirection } from "@galaxy-io/dls/layout/Flex";
import InfiniteTable from "@galaxy-io/dls/table/InfiniteTable";

import type { Kind } from "@/gen/latchkey/v1/common_pb";

import {
  KINDS_TABLE_COLUMN_ID_NAME,
  KINDS_TABLE_COLUMNS,
} from "@/pages/kinds/components/table/constants";

interface KindsTableProps {
  kinds: Kind[];
  emptyState: ReactNode;
}

const KindsTable: FC<KindsTableProps> = ({ kinds, emptyState }) => (
  <Flex direction={FlexDirection.COLUMN} grow={1} basis={0} minHeight={0}>
    <InfiniteTable<Kind>
      ariaLabel="Kinds"
      columns={KINDS_TABLE_COLUMNS}
      data={kinds}
      getRowId={(row) => row.name}
      defaultSort={{ columnId: KINDS_TABLE_COLUMN_ID_NAME, isDescending: false }}
      emptyState={emptyState}
    />
  </Flex>
);

export default KindsTable;
