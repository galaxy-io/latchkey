import Flex, { AlignItems } from "@galaxy-io/dls/layout/Flex";
import type { TableColumn } from "@galaxy-io/dls/table/types";
import Text, { TextSize, TextVariant } from "@galaxy-io/dls/text/Text";

import type { Kind } from "@/gen/latchkey/v1/common_pb";

import ActionChips from "@/components/action/ActionChips";
import KindMention from "@/components/kind/KindMention";
import KindName from "@/components/kind/KindName";
import StatusMark from "@/components/StatusMark";

import { formatKindScope } from "@/pages/kinds/utils";

export const KINDS_TABLE_COLUMN_ID_NAME = "name";

const KINDS_TABLE_COLUMN_MIN_WIDTH_NAME = 200;
const KINDS_TABLE_COLUMN_MIN_WIDTH_ACTIONS = 340;
const KINDS_TABLE_COLUMN_WIDTH_SCOPE = 220;
const KINDS_TABLE_COLUMN_WIDTH_ACCESS = 120;
const KINDS_TABLE_COLUMN_WIDTH_STATUS = 100;

const KIND_ACTIVE_STATUS = { label: "Active", hue: "success" } as const;
const KIND_RETIRED_STATUS = { label: "Retired", hue: "warning" } as const;

export const KINDS_TABLE_COLUMNS: TableColumn<Kind>[] = [
  {
    id: KINDS_TABLE_COLUMN_ID_NAME,
    header: "Kind",
    accessor: (row) => row.name,
    isRowHeader: true,
    canSort: true,
    minWidth: KINDS_TABLE_COLUMN_MIN_WIDTH_NAME,
    cell: ({ row, value }) => <KindName name={value} isRetired={row.retired} />,
  } satisfies TableColumn<Kind, string>,
  {
    id: "actions",
    header: "Actions",
    accessor: (row) => row.actions.length,
    minWidth: KINDS_TABLE_COLUMN_MIN_WIDTH_ACTIONS,
    cell: ({ row }) => <ActionChips actions={row.actions} />,
  } satisfies TableColumn<Kind, number>,
  {
    id: "scope",
    header: "Scope",
    accessor: (row) => formatKindScope(row),
    width: KINDS_TABLE_COLUMN_WIDTH_SCOPE,
    cell: ({ row, value }) =>
      row.parentKind ? (
        <Flex alignItems={AlignItems.CENTER} gap={4} minWidth={0}>
          <Text size={TextSize.BODY_SM} variant={TextVariant.SECONDARY}>
            Through
          </Text>
          <KindMention name={row.parentKind} />
        </Flex>
      ) : (
        <Text size={TextSize.BODY_SM} variant={TextVariant.SECONDARY} lineClamp={1}>
          {value}
        </Text>
      ),
  } satisfies TableColumn<Kind, string>,
  {
    id: "access",
    header: "Access",
    accessor: (row) => row.adminOnly,
    width: KINDS_TABLE_COLUMN_WIDTH_ACCESS,
    cell: ({ value }) => (
      <Text
        size={TextSize.BODY_SM}
        variant={value ? TextVariant.PRIMARY : TextVariant.TERTIARY}
        lineClamp={1}
      >
        {value ? "Admin only" : "Any role"}
      </Text>
    ),
  } satisfies TableColumn<Kind, boolean>,
  {
    id: "status",
    header: "Status",
    accessor: (row) => row.retired,
    width: KINDS_TABLE_COLUMN_WIDTH_STATUS,
    cell: ({ value }) => <StatusMark {...(value ? KIND_RETIRED_STATUS : KIND_ACTIVE_STATUS)} />,
  } satisfies TableColumn<Kind, boolean>,
];
