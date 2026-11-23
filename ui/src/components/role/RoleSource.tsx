import type { FC } from "react";

import Chip, { ChipSize } from "@galaxy-io/dls/chips/Chip";

import type { Role } from "@/gen/latchkey/v1/roles_pb";

import LatchkeySource from "@/components/latchkey/LatchkeySource";

interface RoleSourceProps {
  isBuiltin: Role["builtin"];
}

const RoleSource: FC<RoleSourceProps> = ({ isBuiltin }) =>
  isBuiltin ? <LatchkeySource /> : <Chip label="CUSTOM" size={ChipSize.X_SMALL} color="yellow" />;

export default RoleSource;
