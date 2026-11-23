import type { FC } from "react";

import PendingLayout from "@galaxy-io/dls/layout/PendingLayout";
import Modal, { ModalSize } from "@galaxy-io/dls/modal/Modal";

import type { Group } from "@/gen/latchkey/v1/groups_pb";

import OverlayError from "@/components/OverlayError";

import GroupModalContent from "@/pages/groups/components/modal/GroupModalContent";

import { useLatchkeyTenant } from "@/module/hooks";

import { createListGroupsInput, useListGroupsQuery } from "@/api/queries/groups";

import { useOverlaySession } from "@/hooks/useOverlaySession";

interface GroupModalProps {
  isOpen: boolean;
  groupId?: Group["id"];
  onClose: () => void;
  onSaved: (group: Group) => void;
}

const GroupModal: FC<GroupModalProps> = ({ isOpen, groupId, onClose, onSaved }) => {
  const tenant = useLatchkeyTenant();
  const session = useOverlaySession(isOpen);
  const { data, error } = useListGroupsQuery({
    input: createListGroupsInput(tenant),
    options: { enabled: !!session && !!groupId, retry: false },
  });

  if (!session) {
    return null;
  }

  const group = data?.groups.find((candidate) => candidate.id === groupId);

  if (groupId && !group) {
    return (
      <Modal
        header="Rename group"
        size={ModalSize.MEDIUM}
        isOpen={isOpen}
        onOpenChange={(next) => {
          if (!next) onClose();
        }}
      >
        {error || data ? (
          <OverlayError
            header={error ? "Failed to load group" : "Group not found"}
            description={error ? "Try again in a moment." : "This group is not in the tenant."}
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
    <GroupModalContent
      key={session}
      isOpen={isOpen}
      group={group}
      onClose={onClose}
      onSaved={onSaved}
    />
  );
};

export default GroupModal;
