import type { FC, ReactNode } from "react";

import Flex, { AlignItems, FlexDirection } from "@galaxy-io/dls/layout/Flex";
import Text, { TextSize, TextVariant, TextWeight } from "@galaxy-io/dls/text/Text";
import { FontFamily } from "@galaxy-io/dls/theme/enums";

interface DrawerHeaderProps {
  avatar: ReactNode;
  title: string;
  subheader: string;
  isMono?: boolean;
}

const DrawerHeader: FC<DrawerHeaderProps> = ({ avatar, title, subheader, isMono = false }) => (
  <Flex alignItems={AlignItems.CENTER} gap={12} minWidth={0}>
    {avatar}
    <Flex direction={FlexDirection.COLUMN} minWidth={0}>
      <Text
        as="h2"
        size={TextSize.BODY_LG}
        weight={TextWeight.MEDIUM}
        family={isMono ? FontFamily.MONO : FontFamily.SANS}
        lineClamp={1}
      >
        {title}
      </Text>
      <Text size={TextSize.BODY_SM} variant={TextVariant.SECONDARY} lineClamp={1}>
        {subheader}
      </Text>
    </Flex>
  </Flex>
);

export default DrawerHeader;
