import { type FC, useState } from "react";

import { create } from "@bufbuild/protobuf";

import Button, { ButtonVariant } from "@galaxy-io/dls/buttons/Button";
import TextAreaInput from "@galaxy-io/dls/inputs/TextAreaInput";
import TextInput from "@galaxy-io/dls/inputs/TextInput";
import Flex, { FlexDirection } from "@galaxy-io/dls/layout/Flex";
import Modal, { ModalSize } from "@galaxy-io/dls/modal/Modal";
import { FontFamily } from "@galaxy-io/dls/theme/enums";
import { ToastVariant } from "@galaxy-io/dls/toast/Toast";
import { useToast } from "@galaxy-io/dls/toast/useToast";

import type { Kind } from "@/gen/latchkey/v1/common_pb";
import {
  CreateRoleRequestSchema,
  type Role,
  UpdateRoleRequestSchema,
} from "@/gen/latchkey/v1/roles_pb";

import {
  ROLE_MODAL_MODE_TO_ERROR_HEADER_MAP,
  ROLE_MODAL_MODE_TO_HEADER_MAP,
  ROLE_MODAL_MODE_TO_SUBMIT_LABEL_MAP,
  ROLE_MODAL_MODE_TO_SUCCESS_HEADER_MAP,
  ROLE_MODAL_STALE_DESCRIPTION,
} from "@/pages/roles/components/modal/constants";
import RolePermissionsInput from "@/pages/roles/components/modal/RolePermissionsInput";
import { RoleModalMode, type RoleModalState } from "@/pages/roles/components/modal/types";
import {
  createRoleModalState,
  hasRoleModalChanges,
  mapPermissionKeysToPermissions,
} from "@/pages/roles/components/modal/utils";

import { useLatchkeyTenant } from "@/module/hooks";

import { useCreateRoleMutation, useUpdateRoleMutation } from "@/api/queries/roles";

import { getErrorMessage, isAbortedError } from "@/utils/errors";

const DEFAULT_STATE: RoleModalState = {
  name: "",
  description: "",
  permissionKeys: [],
  etag: "",
};

interface RoleModalContentProps {
  isOpen: boolean;
  mode: RoleModalMode;
  role: Role | undefined;
  kinds: Kind[];
  onClose: () => void;
  onSaved: (role: Role) => void;
}

const RoleModalContent: FC<RoleModalContentProps> = ({
  isOpen,
  mode,
  role,
  kinds,
  onClose,
  onSaved,
}) => {
  const { toast } = useToast();
  const tenant = useLatchkeyTenant();
  const [initial] = useState<RoleModalState>(() =>
    role ? createRoleModalState(role) : DEFAULT_STATE,
  );
  const [state, setState] = useState<RoleModalState>(initial);
  const { mutate: createRole, isPending: isCreating } = useCreateRoleMutation();
  const { mutate: updateRole, isPending: isUpdating } = useUpdateRoleMutation();
  const isSaving = isCreating || isUpdating;
  const canSave =
    state.name.trim() !== "" &&
    (mode === RoleModalMode.CREATE || hasRoleModalChanges(state, initial));

  const handleChange = (partial: Partial<RoleModalState>) => {
    setState((prev) => ({ ...prev, ...partial }));
  };

  const callbacks = {
    onSuccess: ({ role: saved }: { role?: Role }) => {
      toast({ header: ROLE_MODAL_MODE_TO_SUCCESS_HEADER_MAP[mode], variant: ToastVariant.SUCCESS });
      if (saved) onSaved(saved);
    },
    onError: (error: unknown) => {
      toast({
        header: ROLE_MODAL_MODE_TO_ERROR_HEADER_MAP[mode],
        description: isAbortedError(error)
          ? ROLE_MODAL_STALE_DESCRIPTION
          : getErrorMessage(error, "Failed to save role"),
        variant: ToastVariant.ERROR,
      });
    },
  };

  const handleSave = () => {
    const fields = {
      tenant,
      description: state.description.trim(),
      permissions: mapPermissionKeysToPermissions(state.permissionKeys),
    };
    if (mode === RoleModalMode.CREATE) {
      createRole(
        create(CreateRoleRequestSchema, { ...fields, name: state.name.trim() }),
        callbacks,
      );
      return;
    }
    updateRole(
      create(UpdateRoleRequestSchema, { ...fields, role: state.name, etag: initial.etag }),
      callbacks,
    );
  };

  return (
    <Modal
      header={ROLE_MODAL_MODE_TO_HEADER_MAP[mode]}
      size={ModalSize.LARGE}
      isOpen={isOpen}
      isDismissable={!isSaving}
      hasDividers
      onOpenChange={(next) => {
        if (!next) onClose();
      }}
      footer={
        <>
          <Button
            label="Cancel"
            variant={ButtonVariant.SECONDARY}
            isDisabled={isSaving}
            onClick={onClose}
          />
          <Button
            label={ROLE_MODAL_MODE_TO_SUBMIT_LABEL_MAP[mode]}
            variant={ButtonVariant.PRIMARY}
            hotKeys={["mod", "enter"]}
            shouldBindHotKey
            isDisabled={!canSave}
            isLoading={isSaving}
            onClick={handleSave}
          />
        </>
      }
    >
      <Flex direction={FlexDirection.COLUMN} gap={16}>
        <TextInput
          label="Name"
          value={state.name}
          onChange={(name) => handleChange({ name })}
          placeholder="pipeline-editor..."
          family={FontFamily.MONO}
          isReadOnly={mode === RoleModalMode.EDIT}
          labelTooltip={
            mode === RoleModalMode.EDIT ? "A role keeps its name. Bindings refer to it." : undefined
          }
          isRequired
          autoFocus={mode === RoleModalMode.CREATE}
          fillWidth
        />
        <TextAreaInput
          label="Description"
          value={state.description}
          onChange={(description) => handleChange({ description })}
          placeholder="Edits and runs pipelines..."
          minRows={2}
          isAutoGrow
          fillWidth
        />
        <RolePermissionsInput
          kinds={kinds}
          value={state.permissionKeys}
          onChange={(permissionKeys) => handleChange({ permissionKeys })}
        />
      </Flex>
    </Modal>
  );
};

export default RoleModalContent;
