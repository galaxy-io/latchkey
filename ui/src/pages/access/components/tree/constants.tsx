import type { TableColumn } from "@galaxy-io/dls/table/types";

import { BINDING_SCOPE_MIN_WIDTH } from "@/components/binding/constants";

import AccessTreeAppliesTo from "@/pages/access/components/tree/AccessTreeAppliesTo";
import AccessTreeCan from "@/pages/access/components/tree/AccessTreeCan";
import AccessTreeName from "@/pages/access/components/tree/AccessTreeName";
import type { AccessRow } from "@/pages/access/types";

const ACCESS_TREE_COLUMN_MIN_WIDTH_NAME = 280;
const ACCESS_TREE_COLUMN_WIDTH_CAN = 320;

export const ACCESS_TREE_COLUMNS: TableColumn<AccessRow>[] = [
  {
    id: "access",
    header: "Access",
    isRowHeader: true,
    minWidth: ACCESS_TREE_COLUMN_MIN_WIDTH_NAME,
    cell: ({ row }) => <AccessTreeName row={row} />,
  },
  {
    id: "can",
    header: "Can",
    width: ACCESS_TREE_COLUMN_WIDTH_CAN,
    cell: ({ row }) => <AccessTreeCan row={row} />,
  },
  {
    id: "appliesTo",
    header: "Applies to",
    width: BINDING_SCOPE_MIN_WIDTH,
    cell: ({ row }) => <AccessTreeAppliesTo row={row} />,
  },
];
