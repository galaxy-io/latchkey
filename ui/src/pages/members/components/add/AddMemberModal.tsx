import type { FC } from "react";

import type { SubjectRecord } from "@/gen/latchkey/v1/subjects_pb";

import AddMemberModalContent from "@/pages/members/components/add/AddMemberModalContent";

import { useOverlaySession } from "@/hooks/useOverlaySession";

interface AddMemberModalProps {
  isOpen: boolean;
  onClose: () => void;
  onAdded: (record: SubjectRecord) => void;
}

const AddMemberModal: FC<AddMemberModalProps> = ({ isOpen, onClose, onAdded }) => {
  const session = useOverlaySession(isOpen);

  if (!session) {
    return null;
  }

  return (
    <AddMemberModalContent key={session} isOpen={isOpen} onClose={onClose} onAdded={onAdded} />
  );
};

export default AddMemberModal;
