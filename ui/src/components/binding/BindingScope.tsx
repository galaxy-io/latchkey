import type { FC } from "react";

import Flex, { AlignItems } from "@galaxy-io/dls/layout/Flex";
import FlexItem from "@galaxy-io/dls/layout/FlexItem";
import Text, { TextSize, TextVariant } from "@galaxy-io/dls/text/Text";
import { FontFamily } from "@galaxy-io/dls/theme/enums";

import type { Scope } from "@/gen/latchkey/v1/common_pb";

import { BINDING_SCOPE_TENANT_LABEL } from "@/components/binding/constants";
import KindMention from "@/components/kind/KindMention";

interface BindingScopeProps {
  scope: Scope | undefined;
}

const BindingScope: FC<BindingScopeProps> = ({ scope }) => {
  if (scope?.scope.case !== "resource") {
    return (
      <Text size={TextSize.BODY_SM} variant={TextVariant.SECONDARY}>
        {BINDING_SCOPE_TENANT_LABEL}
      </Text>
    );
  }
  return (
    <Flex alignItems={AlignItems.CENTER} gap={4} shrink={0}>
      <FlexItem shrink={0}>
        <KindMention name={scope.scope.value.kind} />
      </FlexItem>
      <FlexItem shrink={0}>
        <Text size={TextSize.BODY_SM} family={FontFamily.MONO}>
          {scope.scope.value.id}
        </Text>
      </FlexItem>
    </Flex>
  );
};

export default BindingScope;
