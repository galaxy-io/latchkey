import { type FC, useState } from "react";

import { create } from "@bufbuild/protobuf";

import Button, { ButtonVariant } from "@galaxy-io/dls/buttons/Button";
import TextInput from "@galaxy-io/dls/inputs/TextInput";
import ToggleInput from "@galaxy-io/dls/inputs/ToggleInput";
import Flex, { FlexDirection } from "@galaxy-io/dls/layout/Flex";
import Modal, { ModalSize } from "@galaxy-io/dls/modal/Modal";
import { FontFamily } from "@galaxy-io/dls/theme/enums";
import { ToastVariant } from "@galaxy-io/dls/toast/Toast";
import { useToast } from "@galaxy-io/dls/toast/useToast";

import { SubjectType } from "@/gen/latchkey/v1/common_pb";
import { AddSubjectRequestSchema, type SubjectRecord } from "@/gen/latchkey/v1/subjects_pb";

import { MEMBER_ADD_TITLE } from "@/components/member/constants";

import {
  ADD_MEMBER_MODAL_TYPE_OPTIONS,
  ADD_MEMBER_MODAL_TYPE_TO_ID_LABEL_MAP,
  ADD_MEMBER_MODAL_TYPE_TO_ID_PLACEHOLDER_MAP,
  ADD_MEMBER_MODAL_TYPE_TO_ID_TOOLTIP_MAP,
  ADD_MEMBER_MODAL_TYPE_TO_NAME_PLACEHOLDER_MAP,
} from "@/pages/members/components/add/constants";

import { useLatchkeyTenant } from "@/module/hooks";

import { useAddSubjectMutation } from "@/api/queries/subjects";

import { getErrorMessage } from "@/utils/errors";
import { mapOptionIdToEnum } from "@/utils/select";

interface AddMemberModalState {
  type: SubjectType;
  id: string;
  displayName: string;
  email: string;
}

const DEFAULT_STATE: AddMemberModalState = {
  type: SubjectType.USER,
  id: "",
  displayName: "",
  email: "",
};

interface AddMemberModalContentProps {
  isOpen: boolean;
  onClose: () => void;
  onAdded: (record: SubjectRecord) => void;
}

const AddMemberModalContent: FC<AddMemberModalContentProps> = ({ isOpen, onClose, onAdded }) => {
  const { toast } = useToast();
  const tenant = useLatchkeyTenant();
  const [state, setState] = useState<AddMemberModalState>(DEFAULT_STATE);
  const { mutate: addSubject, isPending: isAdding } = useAddSubjectMutation();

  const isUser = state.type === SubjectType.USER;
  const canAdd = state.id.trim() !== "";

  const handleChange = (partial: Partial<AddMemberModalState>) => {
    setState((prev) => ({ ...prev, ...partial }));
  };

  const handleAdd = () => {
    if (!canAdd || isAdding) return;
    addSubject(
      create(AddSubjectRequestSchema, {
        tenant,
        subject: { type: state.type, id: state.id.trim() },
        displayName: state.displayName.trim(),
        email: isUser ? state.email.trim() : "",
      }),
      {
        onSuccess: ({ subject }) => {
          toast({ header: "Member added", variant: ToastVariant.SUCCESS });
          if (subject) onAdded(subject);
        },
        onError: (error) => {
          toast({
            header: "Add failed",
            description: getErrorMessage(error, "Failed to add member"),
            variant: ToastVariant.ERROR,
          });
        },
      },
    );
  };

  return (
    <Modal
      header={MEMBER_ADD_TITLE}
      size={ModalSize.MEDIUM}
      isOpen={isOpen}
      isDismissable={!isAdding}
      onOpenChange={(next) => {
        if (!next) onClose();
      }}
      footer={
        <>
          <Button
            label="Cancel"
            variant={ButtonVariant.SECONDARY}
            isDisabled={isAdding}
            onClick={onClose}
          />
          <Button
            label={MEMBER_ADD_TITLE}
            variant={ButtonVariant.PRIMARY}
            hotKeys={["mod", "enter"]}
            shouldBindHotKey
            isDisabled={!canAdd}
            isLoading={isAdding}
            onClick={handleAdd}
          />
        </>
      }
    >
      <Flex direction={FlexDirection.COLUMN} gap={16}>
        <ToggleInput
          label="Type"
          options={ADD_MEMBER_MODAL_TYPE_OPTIONS}
          value={String(state.type)}
          onChange={(next) => handleChange({ type: mapOptionIdToEnum(SubjectType, next) })}
        />
        <TextInput
          label={ADD_MEMBER_MODAL_TYPE_TO_ID_LABEL_MAP[state.type]}
          labelTooltip={ADD_MEMBER_MODAL_TYPE_TO_ID_TOOLTIP_MAP[state.type]}
          placeholder={ADD_MEMBER_MODAL_TYPE_TO_ID_PLACEHOLDER_MAP[state.type]}
          family={FontFamily.MONO}
          value={state.id}
          onChange={(id) => handleChange({ id })}
          onEnter={handleAdd}
          isRequired
          autoFocus
          fillWidth
        />
        <TextInput
          label="Display name"
          placeholder={ADD_MEMBER_MODAL_TYPE_TO_NAME_PLACEHOLDER_MAP[state.type]}
          value={state.displayName}
          onChange={(displayName) => handleChange({ displayName })}
          onEnter={handleAdd}
          fillWidth
        />
        {isUser && (
          <TextInput
            label="Email"
            placeholder="erin@example.com..."
            value={state.email}
            onChange={(email) => handleChange({ email })}
            onEnter={handleAdd}
            fillWidth
          />
        )}
      </Flex>
    </Modal>
  );
};

export default AddMemberModalContent;
