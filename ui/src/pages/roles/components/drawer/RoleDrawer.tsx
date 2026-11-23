import type { FC } from "react";

import { create } from "@bufbuild/protobuf";

import Drawer, { DrawerSize } from "@galaxy-io/dls/drawer/Drawer";
import Alert, { AlertVariant } from "@galaxy-io/dls/feedback/Alert";
import PendingLayout from "@galaxy-io/dls/layout/PendingLayout";
import ConfirmDialog from "@galaxy-io/dls/modal/ConfirmDialog";

import type { Binding } from "@/gen/latchkey/v1/bindings_pb";
import { DeleteRoleRequestSchema, type Role } from "@/gen/latchkey/v1/roles_pb";

import DrawerHeader from "@/components/DrawerHeader";
import IconTile from "@/components/IconTile";
import OverlayError from "@/components/OverlayError";

import RoleDrawerActions from "@/pages/roles/components/drawer/RoleDrawerActions";
import RoleDrawerContent from "@/pages/roles/components/drawer/RoleDrawerContent";

import { useLatchkeyTenant } from "@/module/hooks";
import { LATCHKEY_NAV_ITEM_TO_ICON_MAP } from "@/module/nav";
import { LatchkeyNavItem } from "@/module/types";

import { createGetRoleInput, useDeleteRoleMutation, useGetRoleQuery } from "@/api/queries/roles";

import { useConfirm } from "@/hooks/useConfirm";

import { isNotFoundError } from "@/utils/errors";

interface RoleDrawerProps {
  roleName: Role["name"] | undefined;
  isOpen: boolean;
  onClose: () => void;
  onGrant: () => void;
  onEdit: () => void;
  onOpenBinding: (binding: Binding) => void;
}

const RoleDrawer: FC<RoleDrawerProps> = ({
  roleName,
  isOpen,
  onClose,
  onGrant,
  onEdit,
  onOpenBinding,
}) => {
  const tenant = useLatchkeyTenant();
  const { data, error, isError } = useGetRoleQuery({
    input: createGetRoleInput(tenant, roleName ?? ""),
    options: { enabled: !!roleName, retry: false },
  });
  const role = data?.role;

  const { mutate: deleteRole } = useDeleteRoleMutation();
  const confirm = useConfirm<Role>({
    entityLabel: "Role",
    onConfirm: (target, { onSuccess, onError }) =>
      deleteRole(create(DeleteRoleRequestSchema, { tenant, role: target.name }), {
        onSuccess,
        onError,
      }),
    onConfirmed: onClose,
  });

  const renderContent = () => {
    if (isError) {
      const isNotFound = isNotFoundError(error);
      return (
        <OverlayError
          header={isNotFound ? "Role not found" : "Failed to load role"}
          description={isNotFound ? "This role is not in the tenant." : "Try again in a moment."}
          error={error}
          onClose={onClose}
        />
      );
    }
    if (!role) return <PendingLayout />;
    return <RoleDrawerContent role={role} onBindingClick={onOpenBinding} />;
  };

  return (
    <>
      <Drawer
        size={DrawerSize.MEDIUM}
        isOpen={isOpen}
        onOpenChange={(next) => {
          if (!next) onClose();
        }}
        header={
          roleName ? (
            <DrawerHeader
              avatar={<IconTile icon={LATCHKEY_NAV_ITEM_TO_ICON_MAP[LatchkeyNavItem.ROLES]} />}
              title={roleName}
              subheader="Role"
              isMono
            />
          ) : (
            "Role"
          )
        }
        hasDividers
        banner={
          role?.builtin && (
            <Alert
              isBanner
              variant={AlertVariant.PRIMARY}
              header="This is a default role powered by Latchkey"
            />
          )
        }
        actions={
          role && (
            <RoleDrawerActions
              role={role}
              onGrant={onGrant}
              onEdit={onEdit}
              onDelete={confirm.handleOpen}
            />
          )
        }
      >
        {renderContent()}
      </Drawer>
      <ConfirmDialog
        isOpen={isOpen && confirm.isOpen}
        onOpenChange={(next) => {
          if (!next) confirm.handleClose();
        }}
        onConfirm={confirm.handleConfirm}
        header={`Delete ${confirm.target?.name ?? "role"}?`}
        description="Remove its bindings first. Deleting a role cannot be undone."
        confirmValue={confirm.target?.name}
        label="Delete role"
        isDestructive
      />
    </>
  );
};

export default RoleDrawer;
