import type { FC } from "react";

import ToggleInput, { ToggleInputVariant } from "@galaxy-io/dls/inputs/ToggleInput";

import { ACCESS_VIEW_OPTIONS } from "@/pages/access/constants";
import type { AccessView } from "@/pages/access/types";

interface AccessViewSwitcherProps {
  value: AccessView;
  onChange: (view: AccessView) => void;
}

const AccessViewSwitcher: FC<AccessViewSwitcherProps> = ({ value, onChange }) => (
  <ToggleInput
    variant={ToggleInputVariant.PRIMARY}
    options={ACCESS_VIEW_OPTIONS}
    value={value}
    onChange={onChange}
    ariaLabel="View"
  />
);

export default AccessViewSwitcher;
