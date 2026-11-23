import { timestampMs } from "@bufbuild/protobuf/wkt";

import type { TableColumn } from "@galaxy-io/dls/table/types";

import type { Binding } from "@/gen/latchkey/v1/bindings_pb";

import AuditActor from "@/components/audit/AuditActor";
import {
  BINDING_MEMBER_COLUMN,
  BINDING_ROLE_COLUMN,
  BINDING_SCOPE_COLUMN,
} from "@/components/binding/constants";
import RelativeTime from "@/components/RelativeTime";

export const BINDINGS_TABLE_COLUMN_ID_CREATED_AT = "createdAt";

const BINDINGS_TABLE_COLUMN_WIDTH_CREATED_BY = 160;
const BINDINGS_TABLE_COLUMN_WIDTH_CREATED_AT = 120;

export const BINDINGS_TABLE_COLUMNS: TableColumn<Binding>[] = [
  BINDING_MEMBER_COLUMN,
  { ...BINDING_ROLE_COLUMN, canSort: true } satisfies TableColumn<Binding, string>,
  BINDING_SCOPE_COLUMN,
  {
    id: "createdBy",
    header: "Granted by",
    width: BINDINGS_TABLE_COLUMN_WIDTH_CREATED_BY,
    cell: ({ row }) => <AuditActor actor={row.createdBy} />,
  },
  {
    id: BINDINGS_TABLE_COLUMN_ID_CREATED_AT,
    header: "Granted",
    accessor: (row) => (row.createdAt ? timestampMs(row.createdAt) : 0),
    canSort: true,
    align: "right",
    width: BINDINGS_TABLE_COLUMN_WIDTH_CREATED_AT,
    cell: ({ row }) => <RelativeTime timestamp={row.createdAt} />,
  } satisfies TableColumn<Binding, number>,
];
