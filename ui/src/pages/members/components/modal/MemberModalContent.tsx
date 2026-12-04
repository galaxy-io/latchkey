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
import {
  AddSubjectRequestSchema,
  type SubjectRecord,
  UpdateSubjectRequestSchema,
} from "@/gen/latchkey/v1/subjects_pb";

import { MEMBER_ADD_TITLE, MEMBER_EDIT_TITLE } from "@/components/member/constants";

import {
  MEMBER_MODAL_TYPE_OPTIONS,
  MEMBER_MODAL_TYPE_TO_ID_LABEL_MAP,
  MEMBER_MODAL_TYPE_TO_ID_PLACEHOLDER_MAP,
  MEMBER_MODAL_TYPE_TO_ID_TOOLTIP_MAP,
  MEMBER_MODAL_TYPE_TO_NAME_PLACEHOLDER_MAP,
} from "@/pages/members/components/modal/constants";

import { useLatchkeyTenant } from "@/module/hooks";

import { useAddSubjectMutation, useUpdateSubjectMutation } from "@/api/queries/subjects";

import { getErrorMessage } from "@/utils/errors";
import { mapOptionIdToEnum } from "@/utils/select";

interface MemberModalState {
  type: SubjectType;
  id: string;
  displayName: string;
  email: string;
}

interface MemberModalContentProps {
  isOpen: boolean;
  record: SubjectRecord | undefined;
  onClose: () => void;
  onSaved: (record: SubjectRecord) => void;
}

const MemberModalContent: FC<MemberModalContentProps> = ({ isOpen, record, onClose, onSaved }) => {
  const { toast } = useToast();
  const tenant = useLatchkeyTenant();
  const [state, setState] = useState<MemberModalState>(() => ({
    type: record?.subject?.type ?? SubjectType.USER,
    id: record?.subject?.id ?? "",
    displayName: record?.displayName ?? "",
    email: record?.email ?? "",
  }));
  const [seed] = useState(record);
  const { mutate: addSubject, isPending: isAdding } = useAddSubjectMutation();
  const { mutate: updateSubject, isPending: isUpdating } = useUpdateSubjectMutation();
  const isSaving = isAdding || isUpdating;
  const title = record ? MEMBER_EDIT_TITLE : MEMBER_ADD_TITLE;

  const isUser = state.type === SubjectType.USER;
  const hasEmail = isUser || !!seed;
  const displayName = state.displayName.trim();
  const email = hasEmail ? state.email.trim() : "";
  const isNameChanged = !!seed && displayName !== seed.displayName.trim();
  const isEmailChanged = !!seed && email !== seed.email.trim();
  const canSave = record ? isNameChanged || isEmailChanged : state.id.trim() !== "";

  const handleChange = (partial: Partial<MemberModalState>) => {
    setState((prev) => ({ ...prev, ...partial }));
  };

  const callbacks = {
    onSuccess: ({ subject }: { subject?: SubjectRecord }) => {
      toast({
        header: record ? "Member updated" : "Member added",
        variant: ToastVariant.SUCCESS,
      });
      if (subject) onSaved(subject);
    },
    onError: (error: unknown) => {
      toast({
        header: record ? "Update failed" : "Add failed",
        description: getErrorMessage(error, "Failed to save member"),
        variant: ToastVariant.ERROR,
      });
    },
  };

  const handleSave = () => {
    if (!canSave || isSaving) return;
    if (record) {
      updateSubject(
        create(UpdateSubjectRequestSchema, {
          tenant,
          subject: record.subject,
          displayName: isNameChanged ? displayName : undefined,
          email: isEmailChanged ? email : undefined,
        }),
        callbacks,
      );
      return;
    }
    addSubject(
      create(AddSubjectRequestSchema, {
        tenant,
        subject: { type: state.type, id: state.id.trim() },
        displayName,
        email,
      }),
      callbacks,
    );
  };

  return (
    <Modal
      header={title}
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
            label={record ? "Save member" : MEMBER_ADD_TITLE}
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
        {!record && (
          <ToggleInput
            label="Type"
            options={MEMBER_MODAL_TYPE_OPTIONS}
            value={String(state.type)}
            onChange={(next) => handleChange({ type: mapOptionIdToEnum(SubjectType, next) })}
          />
        )}
        {!record && (
          <TextInput
            label={MEMBER_MODAL_TYPE_TO_ID_LABEL_MAP[state.type]}
            labelTooltip={MEMBER_MODAL_TYPE_TO_ID_TOOLTIP_MAP[state.type]}
            placeholder={MEMBER_MODAL_TYPE_TO_ID_PLACEHOLDER_MAP[state.type]}
            family={FontFamily.MONO}
            value={state.id}
            onChange={(id) => handleChange({ id })}
            onEnter={handleSave}
            isRequired
            autoFocus
            fillWidth
          />
        )}
        <TextInput
          label="Display name"
          placeholder={MEMBER_MODAL_TYPE_TO_NAME_PLACEHOLDER_MAP[state.type]}
          value={state.displayName}
          onChange={(next) => handleChange({ displayName: next })}
          onEnter={handleSave}
          autoFocus={!!record}
          fillWidth
        />
        {hasEmail && (
          <TextInput
            label="Email"
            placeholder="erin@example.com..."
            value={state.email}
            onChange={(next) => handleChange({ email: next })}
            onEnter={handleSave}
            fillWidth
          />
        )}
      </Flex>
    </Modal>
  );
};

export default MemberModalContent;
