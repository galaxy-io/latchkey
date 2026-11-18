import type { TableColumn } from "@galaxy-io/dls/table/types";
import Text, { TextSize, TextVariant } from "@galaxy-io/dls/text/Text";
import { EMPTY_VALUE, formatNumber } from "@galaxy-io/dls/utils/format";

import type { Role } from "@/gen/latchkey/v1/roles_pb";

import RoleName from "@/components/role/RoleName";
import RoleSource from "@/components/role/RoleSource";

const ROLES_TABLE_COLUMN_ID_NAME = "name";

const ROLES_TABLE_COLUMN_MIN_WIDTH_NAME = 180;
const ROLES_TABLE_COLUMN_MIN_WIDTH_DESCRIPTION = 240;
const ROLES_TABLE_COLUMN_WIDTH_SOURCE = 120;
const ROLES_TABLE_COLUMN_WIDTH_PERMISSIONS = 120;

export const ROLES_TABLE_COLUMNS: TableColumn<Role>[] = [
  {
    id: ROLES_TABLE_COLUMN_ID_NAME,
    header: "Name",
    accessor: (row) => row.name,
    isRowHeader: true,
    minWidth: ROLES_TABLE_COLUMN_MIN_WIDTH_NAME,
    cell: ({ value }) => <RoleName name={value} />,
  } satisfies TableColumn<Role, string>,
  {
    id: "description",
    header: "Description",
    accessor: (row) => row.description,
    minWidth: ROLES_TABLE_COLUMN_MIN_WIDTH_DESCRIPTION,
    cell: ({ value }) => (
      <Text
        size={TextSize.BODY_SM}
        variant={TextVariant.SECONDARY}
        lineClamp={1}
        shouldTooltipOnOverflow
      >
        {value || EMPTY_VALUE}
      </Text>
    ),
  } satisfies TableColumn<Role, string>,
  {
    id: "source",
    header: "Source",
    accessor: (row) => row.builtin,
    width: ROLES_TABLE_COLUMN_WIDTH_SOURCE,
    cell: ({ value }) => <RoleSource isBuiltin={value} />,
  } satisfies TableColumn<Role, boolean>,
  {
    id: "permissions",
    header: "Permissions",
    accessor: (row) => row.permissions.length,
    align: "right",
    width: ROLES_TABLE_COLUMN_WIDTH_PERMISSIONS,
    cell: ({ value }) => (
      <Text size={TextSize.BODY_SM} variant={TextVariant.SECONDARY} isTabular>
        {formatNumber(value)}
      </Text>
    ),
  } satisfies TableColumn<Role, number>,
];
