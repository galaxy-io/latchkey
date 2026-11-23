import type { FC } from "react";

import { DotsThreeIcon } from "@phosphor-icons/react";

import Button, { ButtonSize, ButtonVariant } from "@galaxy-io/dls/buttons/Button";
import Menu, { MenuItem, MenuItemVariant, MenuSeparator } from "@galaxy-io/dls/menu/Menu";

import type { Binding } from "@/gen/latchkey/v1/bindings_pb";

import { BINDING_ADD_RESOURCE_TITLE } from "@/components/binding/constants";
import { readBindingScopeKind } from "@/components/binding/utils";

interface BindingDrawerActionsProps {
  binding: Binding;
  onAddResource: () => void;
  onRemove: (binding: Binding) => void;
}

const BindingDrawerActions: FC<BindingDrawerActionsProps> = ({
  binding,
  onAddResource,
  onRemove,
}) => {
  const isResource = readBindingScopeKind(binding) !== undefined;

  return (
    <Menu
      trigger={
        <Button
          icon={DotsThreeIcon}
          ariaLabel="Binding actions"
          tooltip="Binding actions"
          variant={ButtonVariant.TERTIARY}
          size={ButtonSize.SMALL}
        />
      }
    >
      {isResource && <MenuItem label={BINDING_ADD_RESOURCE_TITLE} onSelect={onAddResource} />}
      {isResource && <MenuSeparator />}
      <MenuItem
        label="Remove binding"
        variant={MenuItemVariant.ERROR}
        onSelect={() => onRemove(binding)}
      />
    </Menu>
  );
};

export default BindingDrawerActions;
