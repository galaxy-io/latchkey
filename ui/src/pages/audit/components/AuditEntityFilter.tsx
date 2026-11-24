import type { FC } from "react";

import SelectInput from "@galaxy-io/dls/inputs/SelectInput";
import Box from "@galaxy-io/dls/layout/Box";

import type { AuditEntity } from "@/components/audit/types";

import { AUDIT_ENTITY_OPTIONS, AUDIT_ENTITY_SELECT_WIDTH } from "@/pages/audit/constants";

interface AuditEntityFilterProps {
  value: AuditEntity | undefined;
  onChange: (entity: AuditEntity | undefined) => void;
}

const AuditEntityFilter: FC<AuditEntityFilterProps> = ({ value, onChange }) => (
  <Box width={AUDIT_ENTITY_SELECT_WIDTH}>
    <SelectInput<AuditEntity>
      ariaLabel="Type"
      placeholder="All types"
      options={AUDIT_ENTITY_OPTIONS}
      value={value ?? null}
      onChange={(next) => onChange(next ?? undefined)}
      isClearable
      fillWidth
    />
  </Box>
);

export default AuditEntityFilter;
