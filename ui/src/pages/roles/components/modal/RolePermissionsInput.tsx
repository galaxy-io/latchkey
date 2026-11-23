import type { FC } from "react";

import CheckboxGroup, { CheckboxGroupSize } from "@galaxy-io/dls/inputs/CheckboxGroup";
import Fieldset from "@galaxy-io/dls/inputs/Fieldset";
import EmptyLayout, { EmptyLayoutSize } from "@galaxy-io/dls/layout/EmptyLayout";
import { Orientation } from "@galaxy-io/dls/theme/enums";
import Widget, { WidgetSize } from "@galaxy-io/dls/widget/Widget";

import { Action, type Kind } from "@/gen/latchkey/v1/common_pb";

import { ACTION_TO_LABEL_MAP } from "@/components/action/constants";
import { DOMAIN_WILDCARD_SUFFIX } from "@/components/domain/constants";
import DomainName from "@/components/domain/DomainName";

import {
  ROLE_MODAL_UNREGISTERED_HEADER,
  ROLE_MODAL_UNREGISTERED_TOOLTIP,
} from "@/pages/roles/components/modal/constants";
import type { RolePermissionsInputRow } from "@/pages/roles/components/modal/types";
import {
  createPermissionKey,
  getRolePermissionsInputDomains,
  getRoleUnregisteredRows,
} from "@/pages/roles/components/modal/utils";

import { mapOptionIdToEnum } from "@/utils/select";

interface RolePermissionsInputProps {
  kinds: Kind[];
  value: string[];
  onChange: (value: string[]) => void;
}

const RolePermissionsInput: FC<RolePermissionsInputProps> = ({ kinds, value, onChange }) => {
  const domains = getRolePermissionsInputDomains(kinds);
  const unregisteredRows = getRoleUnregisteredRows(domains, value);

  const handleRowChange = (row: RolePermissionsInputRow, actionIds: string[]) => {
    const rowKeys = new Set(
      row.actions.map((action) => createPermissionKey(row.kindPattern, action)),
    );
    const next = actionIds.map((id) =>
      createPermissionKey(row.kindPattern, mapOptionIdToEnum(Action, id)),
    );
    onChange([...value.filter((key) => !rowKeys.has(key)), ...next].sort());
  };

  if (domains.length === 0 && unregisteredRows.length === 0) {
    return (
      <EmptyLayout
        size={EmptyLayoutSize.SMALL}
        header="No kinds to grant"
        description="Each domain registers its kinds when its service starts. Custom roles can hold actions on them after that."
      />
    );
  }

  return (
    <Fieldset label="Permissions">
      {domains.map(({ domain, rows }) => (
        <Widget key={domain} header={<DomainName domain={domain} />} size={WidgetSize.SMALL}>
          {rows.map((row) => (
            <CheckboxGroup
              key={row.kindPattern}
              label={row.label}
              labelTooltip={
                row.kindPattern === `${domain}${DOMAIN_WILDCARD_SUFFIX}`
                  ? `Every ${domain} kind, including ones added later.`
                  : undefined
              }
              orientation={Orientation.HORIZONTAL}
              size={CheckboxGroupSize.SMALL}
              options={row.actions.map((action) => ({
                id: String(action),
                label: ACTION_TO_LABEL_MAP[action],
              }))}
              value={row.actions
                .filter((action) => value.includes(createPermissionKey(row.kindPattern, action)))
                .map(String)}
              onChange={(ids) => handleRowChange(row, ids)}
            />
          ))}
        </Widget>
      ))}
      {unregisteredRows.length > 0 && (
        <Widget header={ROLE_MODAL_UNREGISTERED_HEADER} size={WidgetSize.SMALL}>
          {unregisteredRows.map((row) => (
            <CheckboxGroup
              key={row.kindPattern}
              label={row.label}
              labelTooltip={ROLE_MODAL_UNREGISTERED_TOOLTIP}
              orientation={Orientation.HORIZONTAL}
              size={CheckboxGroupSize.SMALL}
              options={row.actions.map((action) => ({
                id: String(action),
                label: ACTION_TO_LABEL_MAP[action],
              }))}
              value={row.actions
                .filter((action) => value.includes(createPermissionKey(row.kindPattern, action)))
                .map(String)}
              onChange={(ids) => handleRowChange(row, ids)}
            />
          ))}
        </Widget>
      )}
    </Fieldset>
  );
};

export default RolePermissionsInput;
