import type { FC } from "react";

import { DotsThreeIcon } from "@phosphor-icons/react";

import Button, { ButtonSize, ButtonVariant } from "@galaxy-io/dls/buttons/Button";
import Menu, { MenuItem, MenuItemVariant, MenuSeparator } from "@galaxy-io/dls/menu/Menu";

import type { Role } from "@/gen/latchkey/v1/roles_pb";

import { GRANT_ACCESS_TITLE } from "@/components/binding/constants";

interface RoleDrawerActionsProps {
  role: Role;
  onGrant: () => void;
  onEdit: () => void;
  onDelete: (role: Role) => void;
}

const RoleDrawerActions: FC<RoleDrawerActionsProps> = ({ role, onGrant, onEdit, onDelete }) => (
  <Menu
    trigger={
      <Button
        icon={DotsThreeIcon}
        ariaLabel="Role actions"
        tooltip="Role actions"
        variant={ButtonVariant.TERTIARY}
        size={ButtonSize.SMALL}
      />
    }
  >
    <MenuItem label={GRANT_ACCESS_TITLE} onSelect={onGrant} />
    {!role.builtin && <MenuItem label="Edit role" onSelect={onEdit} />}
    {!role.builtin && <MenuSeparator />}
    {!role.builtin && (
      <MenuItem
        label="Delete role"
        variant={MenuItemVariant.ERROR}
        onSelect={() => onDelete(role)}
      />
    )}
  </Menu>
);

export default RoleDrawerActions;
