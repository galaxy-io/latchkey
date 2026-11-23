import { type FC, useMemo, useState } from "react";

import Button, { ButtonSize, ButtonVariant } from "@galaxy-io/dls/buttons/Button";
import { InputSize } from "@galaxy-io/dls/inputs/Input";
import SelectInput, { SelectInputSize } from "@galaxy-io/dls/inputs/SelectInput";
import TextInput from "@galaxy-io/dls/inputs/TextInput";
import Flex, { AlignItems, FlexDirection } from "@galaxy-io/dls/layout/Flex";
import FlexItem from "@galaxy-io/dls/layout/FlexItem";
import Text, { TextSize, TextVariant } from "@galaxy-io/dls/text/Text";
import { FontFamily } from "@galaxy-io/dls/theme/enums";
import Widget from "@galaxy-io/dls/widget/Widget";

import { Action, type Kind, type Subject } from "@/gen/latchkey/v1/common_pb";
import type { Group } from "@/gen/latchkey/v1/groups_pb";

import { ACTION_TO_LABEL_MAP, TENANT_ONLY_ACTIONS } from "@/components/action/constants";
import { createKindOptions } from "@/components/domain/utils";
import GroupMention from "@/components/group/GroupMention";
import RoleName from "@/components/role/RoleName";
import StatusMark from "@/components/StatusMark";

import { MEMBER_DRAWER_DENY_REASON_TO_LABEL_MAP } from "@/pages/members/components/drawer/constants";

import { useLatchkeyTenant } from "@/module/hooks";

import {
  createExplainAccessInput,
  type ExplainAccessCheck,
  useExplainAccessQuery,
} from "@/api/queries/authorization";
import { createListDomainsInput, useListDomainsQuery } from "@/api/queries/domains";

import { getErrorMessage } from "@/utils/errors";
import { mapOptionIdToEnum } from "@/utils/select";

interface MemberDrawerCheckState {
  kind: string | null;
  action: Action | null;
  resourceId: string;
  submitted?: ExplainAccessCheck;
}

const DEFAULT_STATE: MemberDrawerCheckState = {
  kind: null,
  action: null,
  resourceId: "",
};

interface MemberDrawerCheckProps {
  subject: Subject;
  kinds: Kind[];
  groups: Group[];
}

const MemberDrawerCheck: FC<MemberDrawerCheckProps> = ({ subject, kinds, groups }) => {
  const tenant = useLatchkeyTenant();
  const { data: domainsData } = useListDomainsQuery({ input: createListDomainsInput() });
  const [state, setState] = useState<MemberDrawerCheckState>(DEFAULT_STATE);
  const kind = kinds.find((candidate) => candidate.name === state.kind);
  const needsResource = state.action !== null && !TENANT_ONLY_ACTIONS.has(state.action);
  const canCheck =
    !!state.kind && state.action !== null && (!needsResource || state.resourceId.trim() !== "");

  const kindOptions = useMemo(
    () => createKindOptions(kinds, domainsData?.domains ?? []),
    [kinds, domainsData?.domains],
  );

  const { data, error, isLoading, refetch } = useExplainAccessQuery({
    input: createExplainAccessInput(tenant, subject, state.submitted),
    options: { enabled: !!state.submitted, retry: false },
  });
  const decision = state.submitted ? data?.decision : undefined;
  const granting = data?.bindings.find(({ binding }) => binding?.id === decision?.bindingId);
  const viaGroup = groups.find((group) => group.id === granting?.viaGroupId);

  const handleChange = (patch: Partial<MemberDrawerCheckState>) =>
    setState((prev) => ({ ...prev, ...patch, submitted: undefined }));

  const handleCheck = () => {
    if (!state.kind || state.action === null) return;
    if (state.submitted) {
      void refetch();
      return;
    }
    setState((prev) => ({
      ...prev,
      submitted: {
        kind: state.kind ?? "",
        action: state.action ?? Action.UNSPECIFIED,
        resourceId: needsResource ? state.resourceId.trim() : "",
      },
    }));
  };

  const renderResult = () => {
    if (!state.submitted || isLoading) return null;
    if (error) {
      return (
        <Flex alignItems={AlignItems.CENTER} gap={8} minWidth={0}>
          <StatusMark label="Check failed" hue="error" />
          <Text
            size={TextSize.BODY_SM}
            variant={TextVariant.SECONDARY}
            lineClamp={1}
            shouldTooltipOnOverflow
          >
            {getErrorMessage(error, "Failed to check access")}
          </Text>
        </Flex>
      );
    }
    if (!decision) return null;
    if (!decision.allowed) {
      return (
        <Flex alignItems={AlignItems.CENTER} gap={8} minWidth={0}>
          <StatusMark label="Denied" hue="error" />
          <Text
            size={TextSize.BODY_SM}
            variant={TextVariant.SECONDARY}
            lineClamp={1}
            shouldTooltipOnOverflow
          >
            {MEMBER_DRAWER_DENY_REASON_TO_LABEL_MAP[decision.reason]}
          </Text>
        </Flex>
      );
    }
    return (
      <Flex alignItems={AlignItems.CENTER} gap={4} minWidth={0}>
        <StatusMark label="Allowed" hue="success" />
        {granting?.binding?.role && (
          <>
            <Text size={TextSize.BODY_SM} variant={TextVariant.SECONDARY}>
              via
            </Text>
            <RoleName name={granting.binding.role} />
          </>
        )}
        {viaGroup && (
          <>
            <Text size={TextSize.BODY_SM} variant={TextVariant.SECONDARY}>
              through
            </Text>
            <GroupMention group={viaGroup} />
          </>
        )}
      </Flex>
    );
  };

  return (
    <Widget isCollapsible defaultIsOpen header="Check access">
      <Flex direction={FlexDirection.COLUMN} gap={12}>
        <Flex alignItems={AlignItems.END} gap={8}>
          <FlexItem grow={3} basis={0} minWidth={0}>
            <SelectInput
              label="Kind"
              placeholder="Select a kind..."
              options={kindOptions}
              value={state.kind}
              onChange={(next) => handleChange({ kind: next, action: null })}
              size={SelectInputSize.SMALL}
              isSearchable
              fillWidth
            />
          </FlexItem>
          <FlexItem grow={2} basis={0} minWidth={0}>
            <SelectInput
              label="Action"
              placeholder="Select an action..."
              options={(kind?.actions ?? []).map((action) => ({
                id: String(action),
                label: ACTION_TO_LABEL_MAP[action],
              }))}
              value={state.action === null ? null : String(state.action)}
              onChange={(next) =>
                handleChange({ action: next === null ? null : mapOptionIdToEnum(Action, next) })
              }
              isDisabled={!kind}
              size={SelectInputSize.SMALL}
              fillWidth
            />
          </FlexItem>
          {needsResource && (
            <FlexItem grow={3} basis={0} minWidth={0}>
              <TextInput
                label="Resource ID"
                placeholder="orders_daily..."
                family={FontFamily.MONO}
                value={state.resourceId}
                onChange={(resourceId) => handleChange({ resourceId })}
                onEnter={handleCheck}
                size={InputSize.SMALL}
                fillWidth
              />
            </FlexItem>
          )}
          <Button
            label="Check"
            variant={ButtonVariant.SECONDARY}
            size={ButtonSize.SMALL}
            isDisabled={!canCheck}
            isLoading={!!state.submitted && isLoading}
            onClick={handleCheck}
          />
        </Flex>
        {renderResult()}
      </Flex>
    </Widget>
  );
};

export default MemberDrawerCheck;
