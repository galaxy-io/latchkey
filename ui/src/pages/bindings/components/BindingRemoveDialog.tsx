import type { FC } from "react";

import Alert, { AlertVariant } from "@galaxy-io/dls/feedback/Alert";
import ConfirmDialog from "@galaxy-io/dls/modal/ConfirmDialog";

import type { Binding } from "@/gen/latchkey/v1/bindings_pb";

import { formatBindingScopePhrase } from "@/components/binding/utils";

interface BindingRemoveDialogProps {
  binding: Binding | undefined;
  isOpen: boolean;
  isDefaultViewer: boolean;
  onClose: () => void;
  onConfirm: () => Promise<void>;
}

const BindingRemoveDialog: FC<BindingRemoveDialogProps> = ({
  binding,
  isOpen,
  isDefaultViewer,
  onClose,
  onConfirm,
}) => (
  <ConfirmDialog
    isOpen={isOpen}
    onOpenChange={(next) => {
      if (!next) onClose();
    }}
    onConfirm={onConfirm}
    header={`Remove ${binding?.role ?? "this"} binding?`}
    description={`Its member loses ${binding?.role ?? "this role"} on ${formatBindingScopePhrase(binding?.scope)} at once, unless another binding grants it.`}
    label="Remove binding"
    isDestructive
  >
    {isDefaultViewer && (
      <Alert variant={AlertVariant.WARNING} header="Everyone loses default read access">
        Everyone holds every active user. Without this binding, a user reads only what another
        binding grants them.
      </Alert>
    )}
  </ConfirmDialog>
);

export default BindingRemoveDialog;
