import type { FC } from "react";

import PendingLayout from "@galaxy-io/dls/layout/PendingLayout";
import Modal, { ModalSize } from "@galaxy-io/dls/modal/Modal";

import type { Binding } from "@/gen/latchkey/v1/bindings_pb";
import type { Group } from "@/gen/latchkey/v1/groups_pb";
import type { Role } from "@/gen/latchkey/v1/roles_pb";

import { GRANT_ACCESS_TITLE } from "@/components/binding/constants";
import OverlayError from "@/components/OverlayError";

import GrantAccessModalContent from "@/pages/bindings/components/grant/GrantAccessModalContent";

import { useLatchkeyTenant } from "@/module/hooks";

import { createListBindingsInput, useListBindingsQuery } from "@/api/queries/bindings";
import { createListGroupsInput, useListGroupsQuery } from "@/api/queries/groups";
import { createListKindsInput, useListKindsQuery } from "@/api/queries/kinds";
import { createListRolesInput, useListRolesQuery } from "@/api/queries/roles";
import { createListSubjectsInput, useListSubjectsQuery } from "@/api/queries/subjects";

import { useOverlaySession } from "@/hooks/useOverlaySession";

interface GrantAccessModalProps {
  isOpen: boolean;
  memberKey?: string;
  groupId?: Group["id"];
  roleName?: Role["name"];
  bindingId?: Binding["id"];
  onClose: () => void;
}

const GrantAccessModal: FC<GrantAccessModalProps> = ({
  isOpen,
  memberKey,
  groupId,
  roleName,
  bindingId,
  onClose,
}) => {
  const tenant = useLatchkeyTenant();
  const session = useOverlaySession(isOpen);
  const options = { enabled: !!session, retry: false };

  const groupsQuery = useListGroupsQuery({ input: createListGroupsInput(tenant), options });
  const subjectsQuery = useListSubjectsQuery({ input: createListSubjectsInput(tenant), options });
  const rolesQuery = useListRolesQuery({ input: createListRolesInput(tenant), options });
  const kindsQuery = useListKindsQuery({ input: createListKindsInput(), options });
  const bindingsQuery = useListBindingsQuery({
    input: createListBindingsInput(tenant),
    options: { ...options, enabled: !!session && !!bindingId },
  });

  if (!session) {
    return null;
  }

  const error =
    groupsQuery.error ??
    subjectsQuery.error ??
    rolesQuery.error ??
    kindsQuery.error ??
    (bindingId ? bindingsQuery.error : null);
  const groups = groupsQuery.data?.groups;
  const subjects = subjectsQuery.data?.subjects;
  const roles = rolesQuery.data?.roles;
  const kinds = kindsQuery.data?.kinds;
  const isBindingLoading = !!bindingId && !bindingsQuery.data;

  if (error || !groups || !subjects || !roles || !kinds || isBindingLoading) {
    return (
      <Modal
        header={GRANT_ACCESS_TITLE}
        size={ModalSize.MEDIUM}
        isOpen={isOpen}
        onOpenChange={(next) => {
          if (!next) onClose();
        }}
      >
        {error ? (
          <OverlayError
            header="Failed to load access options"
            description="Try again in a moment."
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
    <GrantAccessModalContent
      key={session}
      isOpen={isOpen}
      memberKey={memberKey}
      groupId={groupId}
      roleName={roleName}
      binding={bindingsQuery.data?.bindings.find((candidate) => candidate.id === bindingId)}
      groups={groups}
      subjects={subjects}
      roles={roles}
      resourceKinds={kinds.filter((kind) => kind.resourceScoped && !kind.retired)}
      onClose={onClose}
    />
  );
};

export default GrantAccessModal;
