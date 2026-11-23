import type { FC } from "react";

import Field from "@galaxy-io/dls/inputs/Field";
import Flex, { AlignItems, FlexDirection } from "@galaxy-io/dls/layout/Flex";
import Text, { TextSize, TextVariant, TextWeight } from "@galaxy-io/dls/text/Text";

import {
  GRANT_ACCESS_SCOPE_TOOLTIP_MAX_WIDTH,
  GRANT_ACCESS_SCOPE_TYPE_TO_DETAILS_MAP,
  GRANT_ACCESS_SCOPE_TYPE_TO_LABEL_MAP,
  GRANT_ACCESS_SCOPE_TYPES,
} from "@/pages/bindings/components/grant/constants";
import GrantAccessScopeOption from "@/pages/bindings/components/grant/GrantAccessScopeOption";
import type { GrantAccessScopeType } from "@/pages/bindings/components/grant/types";

interface GrantAccessScopeProps {
  value: GrantAccessScopeType;
  onChange: (scopeType: GrantAccessScopeType) => void;
}

const GrantAccessScope: FC<GrantAccessScopeProps> = ({ value, onChange }) => (
  <Field
    label="Scope"
    labelTooltip={
      <Flex
        alignItems={AlignItems.START}
        direction={FlexDirection.COLUMN}
        gap={8}
        maxWidth={GRANT_ACCESS_SCOPE_TOOLTIP_MAX_WIDTH}
      >
        {GRANT_ACCESS_SCOPE_TYPES.map((scopeType) => (
          <Flex
            key={scopeType}
            alignItems={AlignItems.START}
            direction={FlexDirection.COLUMN}
            gap={2}
          >
            <Text size={TextSize.BODY_SM} weight={TextWeight.MEDIUM}>
              {GRANT_ACCESS_SCOPE_TYPE_TO_LABEL_MAP[scopeType]}
            </Text>
            <Text size={TextSize.BODY_SM} variant={TextVariant.SECONDARY}>
              {GRANT_ACCESS_SCOPE_TYPE_TO_DETAILS_MAP[scopeType]}
            </Text>
          </Flex>
        ))}
      </Flex>
    }
  >
    <Flex alignItems={AlignItems.STRETCH} gap={12} fillWidth>
      {GRANT_ACCESS_SCOPE_TYPES.map((scopeType) => (
        <GrantAccessScopeOption
          key={scopeType}
          scopeType={scopeType}
          isSelected={value === scopeType}
          onSelect={() => onChange(scopeType)}
        />
      ))}
    </Flex>
  </Field>
);

export default GrantAccessScope;
