import type { FC } from "react";

import { create } from "@bufbuild/protobuf";

import { AvatarSize } from "@galaxy-io/dls/avatar/Avatar";
import Drawer, { DrawerSize } from "@galaxy-io/dls/drawer/Drawer";
import Alert, { AlertVariant } from "@galaxy-io/dls/feedback/Alert";
import Flex, { AlignItems, FlexDirection } from "@galaxy-io/dls/layout/Flex";
import PendingLayout from "@galaxy-io/dls/layout/PendingLayout";
import ConfirmDialog from "@galaxy-io/dls/modal/ConfirmDialog";
import { ToastVariant } from "@galaxy-io/dls/toast/Toast";
import { useToast } from "@galaxy-io/dls/toast/useToast";
import { EMPTY_VALUE } from "@galaxy-io/dls/utils/format";

import type { Group } from "@/gen/latchkey/v1/groups_pb";
import { SetSubjectActiveRequestSchema, type SubjectRecord } from "@/gen/latchkey/v1/subjects_pb";

import CopyableId from "@/components/CopyableId";
import DrawerHeader from "@/components/DrawerHeader";
import KeyValueList from "@/components/KeyValueList";
import KeyValueListRow from "@/components/KeyValueListRow";
import {
  SUBJECT_SOURCE_TO_LABEL_MAP,
  SUBJECT_SOURCE_TO_READ_ONLY_REASON_MAP,
  SUBJECT_TYPE_TO_LABEL_MAP,
} from "@/components/member/constants";
import MemberAvatar from "@/components/member/MemberAvatar";
import MemberStatus from "@/components/member/MemberStatus";
import { formatMemberName } from "@/components/member/utils";
import OverlayError from "@/components/OverlayError";

import MemberDrawerAccess from "@/pages/members/components/drawer/MemberDrawerAccess";
import MemberDrawerActions from "@/pages/members/components/drawer/MemberDrawerActions";
import MemberDrawerCheck from "@/pages/members/components/drawer/MemberDrawerCheck";

import { useLatchkeyTenant } from "@/module/hooks";

import { createExplainAccessInput, useExplainAccessQuery } from "@/api/queries/authorization";
import { createListGroupsInput, useListGroupsQuery } from "@/api/queries/groups";
import { createListKindsInput, useListKindsQuery } from "@/api/queries/kinds";
import {
  createGetSubjectInput,
  useGetSubjectQuery,
  useSetSubjectActiveMutation,
} from "@/api/queries/subjects";

import { useConfirm } from "@/hooks/useConfirm";

import { getErrorMessage, isNotFoundError } from "@/utils/errors";
import { parseSubjectKey } from "@/utils/subjects";

interface MemberDrawerProps {
  memberKey: string | undefined;
  isOpen: boolean;
  onClose: () => void;
  onGrantAccess: () => void;
  onEdit: () => void;
  onOpenGroup: (group: Group) => void;
}

const MemberDrawer: FC<MemberDrawerProps> = ({
  memberKey,
  isOpen,
  onClose,
  onGrantAccess,
  onEdit,
  onOpenGroup,
}) => {
  const { toast } = useToast();
  const tenant = useLatchkeyTenant();
  const subject = memberKey ? parseSubjectKey(memberKey) : undefined;
  const options = { enabled: !!subject, retry: false };

  const subjectQuery = useGetSubjectQuery({
    input: createGetSubjectInput(tenant, subject),
    options,
  });
  const explainQuery = useExplainAccessQuery({
    input: createExplainAccessInput(tenant, subject),
    options,
  });
  const groupsQuery = useListGroupsQuery({ input: createListGroupsInput(tenant), options });
  const kindsQuery = useListKindsQuery({ input: createListKindsInput(), options });
  const { mutate: setSubjectActive } = useSetSubjectActiveMutation();
  const confirm = useConfirm<SubjectRecord>({
    entityLabel: "Member",
    messages: {
      successHeader: "Member deactivated",
      errorHeader: "Deactivate failed",
      errorFallback: "Failed to deactivate member",
    },
    onConfirm: (target, callbacks) =>
      setSubjectActive(
        create(SetSubjectActiveRequestSchema, { tenant, subject: target.subject, active: false }),
        callbacks,
      ),
  });

  const record = subjectQuery.data?.subject;
  const explanation = explainQuery.data;
  const error = subjectQuery.error ?? explainQuery.error;
  const readOnlyReason = record ? SUBJECT_SOURCE_TO_READ_ONLY_REASON_MAP[record.source] : null;

  const handleActivate = (target: SubjectRecord) => {
    setSubjectActive(
      create(SetSubjectActiveRequestSchema, { tenant, subject: target.subject, active: true }),
      {
        onSuccess: () => toast({ header: "Member activated", variant: ToastVariant.SUCCESS }),
        onError: (err) =>
          toast({
            header: "Activate failed",
            description: getErrorMessage(err, "Failed to activate member"),
            variant: ToastVariant.ERROR,
          }),
      },
    );
  };

  const renderContent = () => {
    if (error) {
      const isNotFound = isNotFoundError(error);
      return (
        <OverlayError
          header={isNotFound ? "Member not found" : "Failed to load member"}
          description={isNotFound ? "This member is not in the tenant." : "Try again in a moment."}
          error={error}
          onClose={onClose}
        />
      );
    }

    if (!record || !subject || !explanation) {
      return <PendingLayout />;
    }

    return (
      <Flex direction={FlexDirection.COLUMN} alignItems={AlignItems.STRETCH} gap={12}>
        <KeyValueList>
          <KeyValueListRow
            label="ID"
            value={<CopyableId value={subject.id} ariaLabel="Copy member ID" />}
          />
          <KeyValueListRow label="Status" value={<MemberStatus isActive={record.active} />} />
          <KeyValueListRow label="Type" value={SUBJECT_TYPE_TO_LABEL_MAP[subject.type]} />
          <KeyValueListRow label="Email" value={record.email || EMPTY_VALUE} />
          <KeyValueListRow label="Source" value={SUBJECT_SOURCE_TO_LABEL_MAP[record.source]} />
        </KeyValueList>
        <MemberDrawerAccess
          bindings={explanation.bindings}
          groupIds={explanation.groupIds}
          groups={groupsQuery.data?.groups ?? []}
          onGroupClick={onOpenGroup}
        />
        <MemberDrawerCheck
          key={memberKey}
          subject={subject}
          kinds={(kindsQuery.data?.kinds ?? []).filter((kind) => !kind.retired)}
          groups={groupsQuery.data?.groups ?? []}
        />
      </Flex>
    );
  };

  const renderBanner = () => {
    if (record && !record.active) {
      return (
        <Alert
          isBanner
          variant={AlertVariant.WARNING}
          header="This member is inactive and every check for them is denied"
        />
      );
    }
    return (
      readOnlyReason && <Alert isBanner variant={AlertVariant.PRIMARY} header={readOnlyReason} />
    );
  };

  return (
    <>
      <Drawer
        size={DrawerSize.LARGE}
        isOpen={isOpen}
        hasDividers
        onOpenChange={(next) => {
          if (!next) onClose();
        }}
        header={
          record ? (
            <DrawerHeader
              avatar={<MemberAvatar record={record} size={AvatarSize.MEDIUM} />}
              title={formatMemberName(record)}
              subheader="Member"
            />
          ) : (
            "Member"
          )
        }
        banner={renderBanner()}
        actions={
          record && (
            <MemberDrawerActions
              isEditable={!readOnlyReason}
              isActive={record.active}
              onGrantAccess={onGrantAccess}
              onEdit={onEdit}
              onActivate={() => handleActivate(record)}
              onDeactivate={() => confirm.handleOpen(record)}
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
        header={`Deactivate ${confirm.target ? formatMemberName(confirm.target) : "member"}?`}
        description="They are denied every check at once. Their bindings stay, and activating them restores their access."
        label="Deactivate member"
        isDestructive
      />
    </>
  );
};

export default MemberDrawer;
