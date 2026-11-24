import type { FC } from "react";

import { AvatarSize } from "@galaxy-io/dls/avatar/Avatar";
import Drawer, { DrawerSize } from "@galaxy-io/dls/drawer/Drawer";
import PendingLayout from "@galaxy-io/dls/layout/PendingLayout";

import type { Binding } from "@/gen/latchkey/v1/bindings_pb";
import type { Subject } from "@/gen/latchkey/v1/common_pb";

import DrawerHeader from "@/components/DrawerHeader";
import GroupAvatar from "@/components/group/GroupAvatar";
import { useMemberEntity } from "@/components/member/hooks/useMemberEntity";
import MemberAvatar from "@/components/member/MemberAvatar";
import { formatMemberName } from "@/components/member/utils";
import OverlayError from "@/components/OverlayError";

import BindingRemoveDialog from "@/pages/bindings/components/BindingRemoveDialog";
import BindingDrawerActions from "@/pages/bindings/components/drawer/BindingDrawerActions";
import BindingDrawerContent from "@/pages/bindings/components/drawer/BindingDrawerContent";
import { useBindingRemove } from "@/pages/bindings/hooks/useBindingRemove";
import { filterMemberRoleBindings } from "@/pages/bindings/utils";

import { useLatchkeyTenant } from "@/module/hooks";

import { createListBindingsInput, useListBindingsQuery } from "@/api/queries/bindings";
import { createListGroupsInput, useListGroupsQuery } from "@/api/queries/groups";
import { createListKindsInput, useListKindsQuery } from "@/api/queries/kinds";
import { createGetRoleInput, useGetRoleQuery } from "@/api/queries/roles";
import { createListSubjectsInput, useListSubjectsQuery } from "@/api/queries/subjects";

interface BindingDrawerProps {
  bindingId: Binding["id"] | undefined;
  isOpen: boolean;
  onClose: () => void;
  onAddResource: () => void;
  onOpenBinding: (binding: Binding) => void;
  onOpenMember: (subject: Subject) => void;
}

const BindingDrawer: FC<BindingDrawerProps> = ({
  bindingId,
  isOpen,
  onClose,
  onAddResource,
  onOpenBinding,
  onOpenMember,
}) => {
  const tenant = useLatchkeyTenant();
  const options = { enabled: !!bindingId, retry: false };
  const bindingsQuery = useListBindingsQuery({ input: createListBindingsInput(tenant), options });
  const groupsQuery = useListGroupsQuery({ input: createListGroupsInput(tenant), options });
  const subjectsQuery = useListSubjectsQuery({ input: createListSubjectsInput(tenant), options });
  const kindsQuery = useListKindsQuery({ input: createListKindsInput(), options });

  const bindings = bindingsQuery.data?.bindings;
  const binding = bindings?.find((candidate) => candidate.id === bindingId);
  const roleQuery = useGetRoleQuery({
    input: createGetRoleInput(tenant, binding?.role ?? ""),
    options: { enabled: !!binding, retry: false },
  });

  const remove = useBindingRemove(onClose);
  const { group, record } = useMemberEntity(binding?.member);

  const error = bindingsQuery.error ?? groupsQuery.error ?? subjectsQuery.error;
  const isNotFound = !!bindings && !binding;

  const renderContent = () => {
    if (error || isNotFound) {
      return (
        <OverlayError
          header={isNotFound ? "Binding not found" : "Failed to load binding"}
          description={isNotFound ? "This binding is not in the tenant." : "Try again in a moment."}
          error={error}
          onClose={onClose}
        />
      );
    }
    if (!binding || !bindings) return <PendingLayout />;
    return (
      <BindingDrawerContent
        binding={binding}
        role={roleQuery.data?.role}
        kinds={kindsQuery.data?.kinds}
        isAccessError={roleQuery.isError || kindsQuery.isError}
        memberRoleBindings={filterMemberRoleBindings(bindings, binding)}
        onBindingClick={onOpenBinding}
        onMemberClick={onOpenMember}
      />
    );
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
          binding ? (
            <DrawerHeader
              avatar={
                group ? (
                  <GroupAvatar group={group} size={AvatarSize.MEDIUM} />
                ) : (
                  record && <MemberAvatar record={record} size={AvatarSize.MEDIUM} />
                )
              }
              title={group?.name ?? (record ? formatMemberName(record) : "")}
              subheader="Binding"
            />
          ) : (
            "Binding"
          )
        }
        hasDividers
        actions={
          binding &&
          groupsQuery.data && (
            <BindingDrawerActions
              binding={binding}
              onAddResource={onAddResource}
              onRemove={remove.open}
            />
          )
        }
      >
        {renderContent()}
      </Drawer>
      <BindingRemoveDialog {...remove.dialogProps} isOpen={isOpen && remove.dialogProps.isOpen} />
    </>
  );
};

export default BindingDrawer;
