import type { FC } from "react";

import { MenuItem, MenuItemVariant } from "@galaxy-io/dls/menu/Menu";

import type { Binding } from "@/gen/latchkey/v1/bindings_pb";

interface BindingsTableRowActionsProps {
  binding: Binding;
  onRemove: (binding: Binding) => void;
}

const BindingsTableRowActions: FC<BindingsTableRowActionsProps> = ({ binding, onRemove }) => (
  <MenuItem
    label="Remove binding"
    variant={MenuItemVariant.ERROR}
    onSelect={() => onRemove(binding)}
  />
);

export default BindingsTableRowActions;
