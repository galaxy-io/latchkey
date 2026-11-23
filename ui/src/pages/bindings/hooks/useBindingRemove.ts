import { create } from "@bufbuild/protobuf";

import { type Binding, DeleteBindingRequestSchema } from "@/gen/latchkey/v1/bindings_pb";

import { isDefaultViewerBinding } from "@/pages/bindings/utils";

import { useLatchkeyTenant } from "@/module/hooks";

import { useDeleteBindingMutation } from "@/api/queries/bindings";
import { createListGroupsInput, useListGroupsQuery } from "@/api/queries/groups";

import { useConfirm } from "@/hooks/useConfirm";

export const useBindingRemove = (onRemoved?: () => void) => {
  const tenant = useLatchkeyTenant();
  const { data: groupsData } = useListGroupsQuery({ input: createListGroupsInput(tenant) });
  const { mutate: deleteBinding } = useDeleteBindingMutation();
  const confirm = useConfirm<Binding>({
    entityLabel: "Binding",
    messages: { successHeader: "Binding removed", errorHeader: "Remove failed" },
    onConfirm: (target, callbacks) =>
      deleteBinding(
        create(DeleteBindingRequestSchema, { tenant, bindingId: target.id }),
        callbacks,
      ),
    onConfirmed: onRemoved,
  });

  return {
    open: confirm.handleOpen,
    dialogProps: {
      binding: confirm.target,
      isOpen: confirm.isOpen,
      isDefaultViewer: isDefaultViewerBinding(confirm.target, groupsData?.groups ?? []),
      onClose: confirm.handleClose,
      onConfirm: confirm.handleConfirm,
    },
  };
};
