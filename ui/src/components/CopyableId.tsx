import type { FC } from "react";

import { ButtonSize, ButtonVariant } from "@galaxy-io/dls/buttons/Button";
import CopyButton from "@galaxy-io/dls/buttons/CopyButton";
import Flex, { AlignItems } from "@galaxy-io/dls/layout/Flex";
import Text, { TextSize, TextVariant } from "@galaxy-io/dls/text/Text";
import { FontFamily } from "@galaxy-io/dls/theme/enums";

interface CopyableIdProps {
  value: string;
  ariaLabel: string;
}

const CopyableId: FC<CopyableIdProps> = ({ value, ariaLabel }) => (
  <Flex alignItems={AlignItems.CENTER} gap={4} minWidth={0}>
    <Text
      size={TextSize.BODY_SM}
      variant={TextVariant.SECONDARY}
      family={FontFamily.MONO}
      lineClamp={1}
    >
      {value}
    </Text>
    <CopyButton
      value={value}
      ariaLabel={ariaLabel}
      variant={ButtonVariant.TERTIARY}
      size={ButtonSize.SMALL}
    />
  </Flex>
);

export default CopyableId;
