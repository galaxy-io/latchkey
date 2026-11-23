import { type FC, useMemo, useState } from "react";

import { create } from "@bufbuild/protobuf";

import Button, { ButtonVariant } from "@galaxy-io/dls/buttons/Button";
import SelectInput from "@galaxy-io/dls/inputs/SelectInput";
import TextInput from "@galaxy-io/dls/inputs/TextInput";
import Flex, { FlexDirection } from "@galaxy-io/dls/layout/Flex";
import Grid from "@galaxy-io/dls/layout/Grid";
import Modal, { ModalSize } from "@galaxy-io/dls/modal/Modal";
import { FontFamily } from "@galaxy-io/dls/theme/enums";
import { ToastVariant } from "@galaxy-io/dls/toast/Toast";
import { useToast } from "@galaxy-io/dls/toast/useToast";
import Widget from "@galaxy-io/dls/widget/Widget";

import { type Binding, CreateBindingRequestSchema } from "@/gen/latchkey/v1/bindings_pb";
import type { Kind } from "@/gen/latchkey/v1/common_pb";
import type { Group } from "@/gen/latchkey/v1/groups_pb";
import type { Role } from "@/gen/latchkey/v1/roles_pb";
import type { SubjectRecord } from "@/gen/latchkey/v1/subjects_pb";

import { GRANT_ACCESS_TITLE } from "@/components/binding/constants";
import { createResourceScope, createTenantScope } from "@/components/binding/utils";
import { createKindOptions } from "@/components/domain/utils";
import { createRoleOptions } from "@/components/role/utils";

import GrantAccessScope from "@/pages/bindings/components/grant/GrantAccessScope";
import {
  type GrantAccessModalState,
  GrantAccessScopeType,
} from "@/pages/bindings/components/grant/types";
import {
  createGrantAccessMemberOptions,
  createGrantAccessModalState,
} from "@/pages/bindings/components/grant/utils";

import { useLatchkeyTenant } from "@/module/hooks";

import { useCreateBindingMutation } from "@/api/queries/bindings";
import { createListDomainsInput, useListDomainsQuery } from "@/api/queries/domains";

import { getErrorMessage } from "@/utils/errors";
import { parseMemberKey } from "@/utils/members";

interface GrantAccessModalContentProps {
  isOpen: boolean;
  memberKey?: string;
  groupId?: Group["id"];
  roleName?: Role["name"];
  binding?: Binding;
  groups: Group[];
  subjects: SubjectRecord[];
  roles: Role[];
  resourceKinds: Kind[];
  onClose: () => void;
}

const GrantAccessModalContent: FC<GrantAccessModalContentProps> = ({
  isOpen,
  memberKey,
  groupId,
  roleName,
  binding,
  groups,
  subjects,
  roles,
  resourceKinds,
  onClose,
}) => {
  const { toast } = useToast();
  const tenant = useLatchkeyTenant();
  const { data: domainsData } = useListDomainsQuery({ input: createListDomainsInput() });
  const [state, setState] = useState<GrantAccessModalState>(() =>
    createGrantAccessModalState({ memberKey, groupId, roleName, binding }),
  );
  const { mutate: createBinding, isPending: isGranting } = useCreateBindingMutation();
  const memberOptions = useMemo(
    () => createGrantAccessMemberOptions(groups, subjects),
    [groups, subjects],
  );
  const kindOptions = useMemo(
    () => createKindOptions(resourceKinds, domainsData?.domains ?? []),
    [resourceKinds, domainsData?.domains],
  );
  const roleOptions = useMemo(() => createRoleOptions(roles), [roles]);

  const isResource = state.scopeType === GrantAccessScopeType.RESOURCE;
  const member = state.memberKey ? parseMemberKey(state.memberKey) : undefined;
  const canGrant =
    !!member && !!state.role && (!isResource || (!!state.kind && state.resourceId.trim() !== ""));

  const handleChange = (partial: Partial<GrantAccessModalState>) => {
    setState((prev) => ({ ...prev, ...partial }));
  };

  const handleGrant = () => {
    if (!member || !state.role) return;
    const scope =
      isResource && state.kind
        ? createResourceScope(state.kind, state.resourceId.trim())
        : createTenantScope();
    createBinding(create(CreateBindingRequestSchema, { tenant, role: state.role, member, scope }), {
      onSuccess: () => {
        toast({ header: "Access granted", variant: ToastVariant.SUCCESS });
        onClose();
      },
      onError: (error) => {
        toast({
          header: "Grant failed",
          description: getErrorMessage(error, "Failed to grant access"),
          variant: ToastVariant.ERROR,
        });
      },
    });
  };

  return (
    <Modal
      header={GRANT_ACCESS_TITLE}
      size={ModalSize.MEDIUM}
      isOpen={isOpen}
      isDismissable={!isGranting}
      onOpenChange={(next) => {
        if (!next) onClose();
      }}
      footer={
        <>
          <Button
            label="Cancel"
            variant={ButtonVariant.SECONDARY}
            isDisabled={isGranting}
            onClick={onClose}
          />
          <Button
            label={GRANT_ACCESS_TITLE}
            variant={ButtonVariant.PRIMARY}
            hotKeys={["mod", "enter"]}
            shouldBindHotKey
            isDisabled={!canGrant}
            isLoading={isGranting}
            onClick={handleGrant}
          />
        </>
      }
    >
      <Flex direction={FlexDirection.COLUMN} gap={16}>
        <SelectInput
          label="Member"
          placeholder="Select a member..."
          options={memberOptions}
          value={state.memberKey}
          onChange={(next) => handleChange({ memberKey: next })}
          isSearchable
          isRequired
          fillWidth
        />
        <GrantAccessScope
          value={state.scopeType}
          onChange={(scopeType) => handleChange({ scopeType })}
        />
        <Widget gap={16}>
          {isResource && (
            <Grid columns={2} gap={12}>
              <SelectInput
                label="Kind"
                placeholder="Select a kind..."
                options={kindOptions}
                value={state.kind}
                onChange={(next) => handleChange({ kind: next })}
                isSearchable
                isRequired
                fillWidth
              />
              <TextInput
                label="Resource ID"
                placeholder="orders_daily..."
                family={FontFamily.MONO}
                value={state.resourceId}
                onChange={(resourceId) => handleChange({ resourceId })}
                isRequired
                fillWidth
              />
            </Grid>
          )}
          <SelectInput
            label="Role"
            placeholder="Select a role..."
            options={roleOptions}
            value={state.role}
            onChange={(next) => handleChange({ role: next })}
            isSearchable
            isRequired
            fillWidth
          />
        </Widget>
      </Flex>
    </Modal>
  );
};

export default GrantAccessModalContent;
