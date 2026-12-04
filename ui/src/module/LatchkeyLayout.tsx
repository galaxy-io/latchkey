import { type FC, type ReactNode, useCallback } from "react";

import { Outlet } from "@tanstack/react-router";

import type { Binding } from "@/gen/latchkey/v1/bindings_pb";
import type { Subject } from "@/gen/latchkey/v1/common_pb";
import type { Group } from "@/gen/latchkey/v1/groups_pb";
import type { Role } from "@/gen/latchkey/v1/roles_pb";
import type { SubjectRecord } from "@/gen/latchkey/v1/subjects_pb";

import MainLayout from "@/layouts/main/MainLayout";

import BindingDrawer from "@/pages/bindings/components/drawer/BindingDrawer";
import GrantAccessModal from "@/pages/bindings/components/grant/GrantAccessModal";
import GroupDrawer from "@/pages/groups/components/drawer/GroupDrawer";
import GroupModal from "@/pages/groups/components/modal/GroupModal";
import MemberDrawer from "@/pages/members/components/drawer/MemberDrawer";
import MemberModal from "@/pages/members/components/modal/MemberModal";
import RoleDrawer from "@/pages/roles/components/drawer/RoleDrawer";
import RoleModal from "@/pages/roles/components/modal/RoleModal";

import { LatchkeyTenantContext } from "@/module/context";
import {
  useLatchkeyDrawerOpen,
  useLatchkeyFlowOpen,
  useLatchkeyLayoutSearch,
  useLatchkeySearchUpdate,
} from "@/module/hooks";
import type { LatchkeyLayoutSearch } from "@/module/schemas";
import { Flow } from "@/module/types";

import { formatSubjectKey } from "@/utils/subjects";

export interface LatchkeyLayoutProps {
  tenant: string;
  sidebarFooter?: ReactNode;
}

const LatchkeyLayout: FC<LatchkeyLayoutProps> = ({ tenant, sidebarFooter }) => {
  const updateSearch = useLatchkeySearchUpdate<LatchkeyLayoutSearch>();
  const openFlow = useLatchkeyFlowOpen();
  const openDrawer = useLatchkeyDrawerOpen();
  const { flow, role, member, group, binding } = useLatchkeyLayoutSearch();

  const handleCloseFlow = useCallback(() => {
    void updateSearch(({ flow: _, ...rest }) => rest, { replace: true });
  }, [updateSearch]);

  const handleCloseDrawer = useCallback(() => openDrawer({}, { replace: true }), [openDrawer]);

  const handleOpenBinding = useCallback(
    (target: Binding) => openDrawer({ binding: target.id }, { replace: true }),
    [openDrawer],
  );

  const handleOpenSubject = useCallback(
    (subject: Subject | undefined) => openDrawer({ member: formatSubjectKey(subject) }),
    [openDrawer],
  );

  const handleOpenMember = useCallback(
    (record: SubjectRecord) => handleOpenSubject(record.subject),
    [handleOpenSubject],
  );

  const handleOpenGroup = useCallback(
    (target: Group) => openDrawer({ group: target.id }),
    [openDrawer],
  );

  const handleMemberSaved = useCallback(
    (record: SubjectRecord) =>
      openDrawer({ member: formatSubjectKey(record.subject) }, { replace: true }),
    [openDrawer],
  );

  const handleGroupSaved = useCallback(
    (saved: Group) => openDrawer({ group: saved.id }, { replace: true }),
    [openDrawer],
  );

  const handleRoleSaved = useCallback(
    (saved: Role) => openDrawer({ role: saved.name }, { replace: true }),
    [openDrawer],
  );

  return (
    <LatchkeyTenantContext.Provider value={tenant}>
      <MainLayout sidebarFooter={sidebarFooter}>
        <Outlet />
      </MainLayout>
      <RoleDrawer
        roleName={role}
        isOpen={!!role && flow === undefined}
        onClose={handleCloseDrawer}
        onGrant={() => openFlow(Flow.GRANT_ACCESS, { role })}
        onEdit={() => openFlow(Flow.EDIT_ROLE, { role })}
        onOpenBinding={handleOpenBinding}
      />
      <MemberDrawer
        memberKey={member}
        isOpen={!!member && flow === undefined}
        onClose={handleCloseDrawer}
        onGrantAccess={() => openFlow(Flow.GRANT_ACCESS, { member })}
        onEdit={() => openFlow(Flow.EDIT_MEMBER, { member })}
        onOpenGroup={handleOpenGroup}
      />
      <GroupDrawer
        groupId={group}
        isOpen={!!group && flow === undefined}
        onClose={handleCloseDrawer}
        onGrantAccess={() => openFlow(Flow.GRANT_ACCESS, { group })}
        onRename={() => openFlow(Flow.RENAME_GROUP, { group })}
        onOpenMember={handleOpenMember}
        onOpenBinding={handleOpenBinding}
      />
      <BindingDrawer
        bindingId={binding}
        isOpen={!!binding && flow === undefined}
        onClose={handleCloseDrawer}
        onAddResource={() => openFlow(Flow.GRANT_ACCESS, { binding })}
        onOpenBinding={handleOpenBinding}
        onOpenMember={handleOpenSubject}
      />
      <MemberModal
        isOpen={flow === Flow.ADD_MEMBER || flow === Flow.EDIT_MEMBER}
        memberKey={flow === Flow.EDIT_MEMBER ? member : undefined}
        onClose={handleCloseFlow}
        onSaved={handleMemberSaved}
      />
      <GroupModal
        isOpen={flow === Flow.CREATE_GROUP || flow === Flow.RENAME_GROUP}
        groupId={flow === Flow.RENAME_GROUP ? group : undefined}
        onClose={handleCloseFlow}
        onSaved={handleGroupSaved}
      />
      <RoleModal
        isOpen={flow === Flow.CREATE_ROLE || flow === Flow.EDIT_ROLE}
        roleName={flow === Flow.EDIT_ROLE ? role : undefined}
        onClose={handleCloseFlow}
        onSaved={handleRoleSaved}
      />
      <GrantAccessModal
        isOpen={flow === Flow.GRANT_ACCESS}
        memberKey={member}
        groupId={group}
        roleName={role}
        bindingId={binding}
        onClose={handleCloseFlow}
      />
    </LatchkeyTenantContext.Provider>
  );
};

export default LatchkeyLayout;
