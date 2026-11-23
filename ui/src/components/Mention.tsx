import type { FC, ReactNode } from "react";

import FlexItem from "@galaxy-io/dls/layout/FlexItem";
import Span from "@galaxy-io/dls/text/Span";
import Text, { TextSize, TextWeight } from "@galaxy-io/dls/text/Text";
import type { FontFamily } from "@galaxy-io/dls/theme/enums";
import Tooltip from "@galaxy-io/dls/tooltip/Tooltip";

interface MentionProps {
  label: string;
  details?: ReactNode;
  family?: FontFamily;
}

const Mention: FC<MentionProps> = ({ label, details, family }) => (
  <FlexItem minWidth={0}>
    <Text size={TextSize.BODY_SM} lineClamp={1}>
      <Tooltip body={details} isDisabled={!details}>
        <Span weight={TextWeight.MEDIUM} family={family} hasTooltip={!!details}>
          {label}
        </Span>
      </Tooltip>
    </Text>
  </FlexItem>
);

export default Mention;
