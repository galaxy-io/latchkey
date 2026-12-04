import type { FC } from "react";

import { DotsThreeIcon } from "@phosphor-icons/react";

import Button, { ButtonSize, ButtonVariant } from "@galaxy-io/dls/buttons/Button";
import Menu, { MenuItem, MenuItemVariant, MenuSeparator } from "@galaxy-io/dls/menu/Menu";

import { GRANT_ACCESS_TITLE } from "@/components/binding/constants";
import { MEMBER_EDIT_TITLE } from "@/components/member/constants";

interface MemberDrawerActionsProps {
  isEditable: boolean;
  isActive: boolean;
  onGrantAccess: () => void;
  onEdit: () => void;
  onActivate: () => void;
  onDeactivate: () => void;
}

const MemberDrawerActions: FC<MemberDrawerActionsProps> = ({
  isEditable,
  isActive,
  onGrantAccess,
  onEdit,
  onActivate,
  onDeactivate,
}) => (
  <Menu
    trigger={
      <Button
        icon={DotsThreeIcon}
        ariaLabel="Member actions"
        tooltip="Member actions"
        variant={ButtonVariant.TERTIARY}
        size={ButtonSize.SMALL}
      />
    }
  >
    <MenuItem label={GRANT_ACCESS_TITLE} onSelect={onGrantAccess} />
    {isEditable && <MenuItem label={MEMBER_EDIT_TITLE} onSelect={onEdit} />}
    {isEditable && isActive && <MenuSeparator />}
    {isEditable && isActive && (
      <MenuItem label="Deactivate member" variant={MenuItemVariant.ERROR} onSelect={onDeactivate} />
    )}
    {isEditable && !isActive && <MenuItem label="Activate member" onSelect={onActivate} />}
  </Menu>
);

export default MemberDrawerActions;
