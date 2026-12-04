import type { FC } from "react";

import PendingLayout from "@galaxy-io/dls/layout/PendingLayout";
import Modal, { ModalSize } from "@galaxy-io/dls/modal/Modal";

import type { SubjectRecord } from "@/gen/latchkey/v1/subjects_pb";

import { MEMBER_EDIT_TITLE } from "@/components/member/constants";
import OverlayError from "@/components/OverlayError";

import MemberModalContent from "@/pages/members/components/modal/MemberModalContent";

import { useLatchkeyTenant } from "@/module/hooks";

import { createGetSubjectInput, useGetSubjectQuery } from "@/api/queries/subjects";

import { useOverlaySession } from "@/hooks/useOverlaySession";

import { isNotFoundError } from "@/utils/errors";
import { parseSubjectKey } from "@/utils/subjects";

interface MemberModalProps {
  isOpen: boolean;
  memberKey?: string;
  onClose: () => void;
  onSaved: (record: SubjectRecord) => void;
}

const MemberModal: FC<MemberModalProps> = ({ isOpen, memberKey, onClose, onSaved }) => {
  const tenant = useLatchkeyTenant();
  const session = useOverlaySession(isOpen);
  const subject = memberKey ? parseSubjectKey(memberKey) : undefined;
  const { data, error } = useGetSubjectQuery({
    input: createGetSubjectInput(tenant, subject),
    options: { enabled: !!session && !!subject, retry: false },
  });

  if (!session) {
    return null;
  }

  const record = data?.subject;

  if (memberKey && !record) {
    const isNotFound = !subject || isNotFoundError(error);
    return (
      <Modal
        header={MEMBER_EDIT_TITLE}
        size={ModalSize.MEDIUM}
        isOpen={isOpen}
        onOpenChange={(next) => {
          if (!next) onClose();
        }}
      >
        {error || !subject ? (
          <OverlayError
            header={isNotFound ? "Member not found" : "Failed to load member"}
            description={
              isNotFound ? "This member is not in the tenant." : "Try again in a moment."
            }
            error={error}
            onClose={onClose}
          />
        ) : (
          <PendingLayout />
        )}
      </Modal>
    );
  }

  return (
    <MemberModalContent
      key={session}
      isOpen={isOpen}
      record={record}
      onClose={onClose}
      onSaved={onSaved}
    />
  );
};

export default MemberModal;
