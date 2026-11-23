import type { FC, ReactNode } from "react";

import Box, { BoxVariant } from "@galaxy-io/dls/layout/Box";
import Divider from "@galaxy-io/dls/layout/Divider";
import Flex, { AlignItems, FlexDirection } from "@galaxy-io/dls/layout/Flex";
import FlexItem from "@galaxy-io/dls/layout/FlexItem";
import DescriptionList, {
  type DescriptionListItem,
  DescriptionListSize,
} from "@galaxy-io/dls/lists/DescriptionList";
import Text, { TextSize, TextVariant, TextWeight } from "@galaxy-io/dls/text/Text";
import { FontFamily, Radius } from "@galaxy-io/dls/theme/enums";

const HOVER_DETAILS_MIN_WIDTH = 220;

interface HoverDetailsProps {
  type: string;
  header: string;
  subheader?: string;
  avatar?: ReactNode;
  logo?: ReactNode;
  rows?: DescriptionListItem[];
}

const HoverDetails: FC<HoverDetailsProps> = ({
  type,
  header,
  subheader,
  avatar,
  logo,
  rows = [],
}) => (
  <Flex
    direction={FlexDirection.COLUMN}
    alignItems={AlignItems.STRETCH}
    gap={8}
    minWidth={HOVER_DETAILS_MIN_WIDTH}
  >
    <Text size={TextSize.CAPTION} weight={TextWeight.MEDIUM} variant={TextVariant.SECONDARY}>
      {type}
    </Text>
    <Box hasBorder radius={Radius.MD} overflow="hidden" fillWidth>
      <Box variant={BoxVariant.SECONDARY} padding={[8, 12]} fillWidth>
        <Flex alignItems={AlignItems.CENTER} gap={8} minWidth={0}>
          {avatar}
          <FlexItem grow={1} minWidth={0}>
            <Flex direction={FlexDirection.COLUMN} minWidth={0}>
              <Text size={TextSize.BODY_SM} weight={TextWeight.MEDIUM} lineClamp={1}>
                {header}
              </Text>
              {subheader && (
                <Text
                  size={TextSize.CAPTION}
                  family={FontFamily.MONO}
                  variant={TextVariant.TERTIARY}
                  lineClamp={1}
                >
                  {subheader}
                </Text>
              )}
            </Flex>
          </FlexItem>
          {logo}
        </Flex>
      </Box>
      {rows.length > 0 && <Divider />}
      {rows.length > 0 && (
        <Box padding={[8, 12]} fillWidth>
          <DescriptionList items={rows} size={DescriptionListSize.SMALL} isValueTrailing />
        </Box>
      )}
    </Box>
  </Flex>
);

export default HoverDetails;
