import type { FC } from "react";

import PendingLayout from "@galaxy-io/dls/layout/PendingLayout";
import Modal, { ModalSize } from "@galaxy-io/dls/modal/Modal";

import type { Role } from "@/gen/latchkey/v1/roles_pb";

import OverlayError from "@/components/OverlayError";

import { ROLE_MODAL_MODE_TO_HEADER_MAP } from "@/pages/roles/components/modal/constants";
import RoleModalContent from "@/pages/roles/components/modal/RoleModalContent";
import { RoleModalMode } from "@/pages/roles/components/modal/types";

import { useLatchkeyTenant } from "@/module/hooks";

import { createListKindsInput, useListKindsQuery } from "@/api/queries/kinds";
import { createGetRoleInput, useGetRoleQuery } from "@/api/queries/roles";

import { useOverlaySession } from "@/hooks/useOverlaySession";

import { isNotFoundError } from "@/utils/errors";

interface RoleModalProps {
  isOpen: boolean;
  roleName?: Role["name"];
  onClose: () => void;
  onSaved: (role: Role) => void;
}

const RoleModal: FC<RoleModalProps> = ({ isOpen, roleName, onClose, onSaved }) => {
  const tenant = useLatchkeyTenant();
  const session = useOverlaySession(isOpen);
  const mode = roleName === undefined ? RoleModalMode.CREATE : RoleModalMode.EDIT;
  const roleQuery = useGetRoleQuery({
    input: createGetRoleInput(tenant, roleName ?? ""),
    options: { enabled: !!session && mode === RoleModalMode.EDIT, retry: false },
  });
  const kindsQuery = useListKindsQuery({
    input: createListKindsInput(),
    options: { enabled: !!session, retry: false },
  });

  if (!session) {
    return null;
  }

  const role = roleQuery.data?.role;
  const kinds = kindsQuery.data?.kinds;
  const error = roleQuery.error ?? kindsQuery.error;

  if (error || !kinds || (mode === RoleModalMode.EDIT && !role)) {
    const isNotFound = isNotFoundError(error);
    return (
      <Modal
        header={ROLE_MODAL_MODE_TO_HEADER_MAP[mode]}
        size={ModalSize.LARGE}
        isOpen={isOpen}
        onOpenChange={(next) => {
          if (!next) onClose();
        }}
      >
        {error ? (
          <OverlayError
            header={isNotFound ? "Role not found" : "Failed to load role"}
            description={isNotFound ? "This role is not in the tenant." : "Try again in a moment."}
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
    <RoleModalContent
      key={session}
      isOpen={isOpen}
      mode={mode}
      role={role}
      kinds={kinds}
      onClose={onClose}
      onSaved={onSaved}
    />
  );
};

export default RoleModal;
