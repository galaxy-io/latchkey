import type { FC } from "react";

import Flex, { AlignItems } from "@galaxy-io/dls/layout/Flex";
import Square, { SquareSize } from "@galaxy-io/dls/shapes/Square";
import Text, { TextSize, TextVariant } from "@galaxy-io/dls/text/Text";
import type { RoleColor } from "@galaxy-io/dls/theme/tokens/types";

interface StatusMarkProps {
  label: string;
  hue: RoleColor | undefined;
}

const StatusMark: FC<StatusMarkProps> = ({ label, hue }) => (
  <Flex alignItems={AlignItems.CENTER} gap={8}>
    {hue ? <Square size={SquareSize.SMALL} color={hue} /> : <Square size={SquareSize.SMALL} />}
    <Text
      size={TextSize.BODY_SM}
      variant={hue ? TextVariant.PRIMARY : TextVariant.SECONDARY}
      lineClamp={1}
    >
      {label}
    </Text>
  </Flex>
);

export default StatusMark;
