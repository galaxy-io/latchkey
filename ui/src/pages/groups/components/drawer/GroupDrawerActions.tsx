import type { FC } from "react";

import { DotsThreeIcon } from "@phosphor-icons/react";

import Button, { ButtonSize, ButtonVariant } from "@galaxy-io/dls/buttons/Button";
import Menu, { MenuItem, MenuItemVariant, MenuSeparator } from "@galaxy-io/dls/menu/Menu";

interface GroupDrawerActionsProps {
  isEditable: boolean;
  onGrantAccess: () => void;
  onRename: () => void;
  onDelete: () => void;
}

const GroupDrawerActions: FC<GroupDrawerActionsProps> = ({
  isEditable,
  onGrantAccess,
  onRename,
  onDelete,
}) => (
  <Menu
    trigger={
      <Button
        icon={DotsThreeIcon}
        ariaLabel="Group actions"
        tooltip="Group actions"
        variant={ButtonVariant.TERTIARY}
        size={ButtonSize.SMALL}
      />
    }
  >
    <MenuItem label="Grant access" onSelect={onGrantAccess} />
    {isEditable && <MenuItem label="Rename group" onSelect={onRename} />}
    {isEditable && <MenuSeparator />}
    {isEditable && (
      <MenuItem label="Delete group" variant={MenuItemVariant.ERROR} onSelect={onDelete} />
    )}
  </Menu>
);

export default GroupDrawerActions;
