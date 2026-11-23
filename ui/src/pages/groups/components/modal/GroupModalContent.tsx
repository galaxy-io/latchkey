import { type FC, useState } from "react";

import { create } from "@bufbuild/protobuf";

import Button, { ButtonVariant } from "@galaxy-io/dls/buttons/Button";
import TextInput from "@galaxy-io/dls/inputs/TextInput";
import Modal, { ModalSize } from "@galaxy-io/dls/modal/Modal";
import { ToastVariant } from "@galaxy-io/dls/toast/Toast";
import { useToast } from "@galaxy-io/dls/toast/useToast";

import {
  CreateGroupRequestSchema,
  type Group,
  UpdateGroupRequestSchema,
} from "@/gen/latchkey/v1/groups_pb";

import { GROUP_CREATE_TITLE } from "@/components/group/constants";

import { useLatchkeyTenant } from "@/module/hooks";

import { useCreateGroupMutation, useUpdateGroupMutation } from "@/api/queries/groups";

import { getErrorMessage } from "@/utils/errors";

interface GroupModalState {
  name: Group["name"];
}

interface GroupModalContentProps {
  isOpen: boolean;
  group: Group | undefined;
  onClose: () => void;
  onSaved: (group: Group) => void;
}

const GroupModalContent: FC<GroupModalContentProps> = ({ isOpen, group, onClose, onSaved }) => {
  const { toast } = useToast();
  const tenant = useLatchkeyTenant();
  const [state, setState] = useState<GroupModalState>(() => ({ name: group?.name ?? "" }));
  const { mutate: createGroup, isPending: isCreating } = useCreateGroupMutation();
  const { mutate: updateGroup, isPending: isUpdating } = useUpdateGroupMutation();
  const isSaving = isCreating || isUpdating;
  const name = state.name.trim();
  const canSave = name !== "" && name !== group?.name;

  const callbacks = {
    onSuccess: ({ group: saved }: { group?: Group }) => {
      toast({ header: group ? "Group renamed" : "Group created", variant: ToastVariant.SUCCESS });
      if (saved) onSaved(saved);
    },
    onError: (error: unknown) => {
      toast({
        header: group ? "Rename failed" : "Create failed",
        description: getErrorMessage(error, "Failed to save group"),
        variant: ToastVariant.ERROR,
      });
    },
  };

  const handleSave = () => {
    if (!canSave || isSaving) return;
    if (group) {
      updateGroup(create(UpdateGroupRequestSchema, { tenant, groupId: group.id, name }), callbacks);
      return;
    }
    createGroup(create(CreateGroupRequestSchema, { tenant, name }), callbacks);
  };

  return (
    <Modal
      header={group ? "Rename group" : GROUP_CREATE_TITLE}
      size={ModalSize.MEDIUM}
      isOpen={isOpen}
      isDismissable={!isSaving}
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
            label={group ? "Rename group" : "Create group"}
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
      <TextInput
        label="Name"
        labelTooltip={group ? undefined : "A manual group. Directory groups arrive through sync."}
        placeholder="platform..."
        value={state.name}
        onChange={(name) => setState({ name })}
        onEnter={handleSave}
        isRequired
        autoFocus
        fillWidth
      />
    </Modal>
  );
};

export default GroupModalContent;
