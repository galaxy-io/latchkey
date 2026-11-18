import type { FC } from "react";

import { styled } from "@linaria/react";

import { IconVariant } from "@galaxy-io/dls/icons/Icon";
import RadioInput from "@galaxy-io/dls/inputs/RadioInput";
import Flex, { AlignItems, FlexDirection } from "@galaxy-io/dls/layout/Flex";
import FlexItem from "@galaxy-io/dls/layout/FlexItem";
import Text, { TextSize, TextVariant } from "@galaxy-io/dls/text/Text";
import { t } from "@galaxy-io/dls/theme/tokens/t";
import Widget, { WidgetVariant } from "@galaxy-io/dls/widget/Widget";

import IconTile from "@/components/IconTile";

import {
  GRANT_ACCESS_SCOPE_NAME,
  GRANT_ACCESS_SCOPE_TYPE_TO_DESCRIPTION_MAP,
  GRANT_ACCESS_SCOPE_TYPE_TO_ICON_MAP,
  GRANT_ACCESS_SCOPE_TYPE_TO_LABEL_MAP,
} from "@/pages/bindings/components/grant/constants";
import type { GrantAccessScopeType } from "@/pages/bindings/components/grant/types";

const GrantAccessScopeOptionTarget = styled.div`
  display: flex;
  align-items: center;
  gap: ${t.space[12]};
  min-width: 0;
  padding: ${t.space[12]} ${t.space[16]};
  cursor: pointer;
`;

interface GrantAccessScopeOptionProps {
  scopeType: GrantAccessScopeType;
  isSelected: boolean;
  onSelect: () => void;
}

const GrantAccessScopeOption: FC<GrantAccessScopeOptionProps> = ({
  scopeType,
  isSelected,
  onSelect,
}) => (
  <FlexItem grow={1} basis={0} minWidth={0}>
    <Widget
      variant={isSelected ? WidgetVariant.SECONDARY : WidgetVariant.PRIMARY}
      isSelected={isSelected}
      isFlush
    >
      <GrantAccessScopeOptionTarget onClick={onSelect}>
        <RadioInput
          name={GRANT_ACCESS_SCOPE_NAME}
          isSelected={isSelected}
          onChange={onSelect}
          ariaLabel={GRANT_ACCESS_SCOPE_TYPE_TO_LABEL_MAP[scopeType]}
        />
        <IconTile
          icon={GRANT_ACCESS_SCOPE_TYPE_TO_ICON_MAP[scopeType]}
          variant={IconVariant.SECONDARY}
        />
        <FlexItem grow={1} minWidth={0}>
          <Flex alignItems={AlignItems.START} direction={FlexDirection.COLUMN} gap={2}>
            <Text>{GRANT_ACCESS_SCOPE_TYPE_TO_LABEL_MAP[scopeType]}</Text>
            <Text size={TextSize.BODY_SM} variant={TextVariant.SECONDARY}>
              {GRANT_ACCESS_SCOPE_TYPE_TO_DESCRIPTION_MAP[scopeType]}
            </Text>
          </Flex>
        </FlexItem>
      </GrantAccessScopeOptionTarget>
    </Widget>
  </FlexItem>
);

export default GrantAccessScopeOption;
