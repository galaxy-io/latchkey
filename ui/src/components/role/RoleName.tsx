import type { FC } from "react";

import Chip, { ChipSize, ChipVariant } from "@galaxy-io/dls/chips/Chip";
import FlexItem from "@galaxy-io/dls/layout/FlexItem";

import type { Role } from "@/gen/latchkey/v1/roles_pb";

interface RoleNameProps {
  name: Role["name"];
}

const RoleName: FC<RoleNameProps> = ({ name }) => (
  <FlexItem minWidth={0}>
    <Chip label={name} size={ChipSize.SMALL} variant={ChipVariant.TERTIARY} />
  </FlexItem>
);

export default RoleName;
