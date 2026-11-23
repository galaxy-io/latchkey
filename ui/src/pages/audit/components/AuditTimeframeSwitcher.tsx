import type { FC } from "react";

import ToggleInput, { ToggleInputVariant } from "@galaxy-io/dls/inputs/ToggleInput";

import { AUDIT_TIMEFRAME_OPTIONS } from "@/pages/audit/constants";
import type { AuditTimeframe } from "@/pages/audit/types";

interface AuditTimeframeSwitcherProps {
  value: AuditTimeframe;
  onChange: (timeframe: AuditTimeframe) => void;
}

const AuditTimeframeSwitcher: FC<AuditTimeframeSwitcherProps> = ({ value, onChange }) => (
  <ToggleInput
    variant={ToggleInputVariant.PRIMARY}
    options={AUDIT_TIMEFRAME_OPTIONS}
    value={value}
    onChange={onChange}
    ariaLabel="Timeframe"
  />
);

export default AuditTimeframeSwitcher;
