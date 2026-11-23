import type { FC } from "react";

import { type Timestamp, timestampMs } from "@bufbuild/protobuf/wkt";

import Text, { TextSize, TextVariant } from "@galaxy-io/dls/text/Text";
import Tooltip from "@galaxy-io/dls/tooltip/Tooltip";
import { EMPTY_VALUE, formatRelativeTime } from "@galaxy-io/dls/utils/format";

import { formatTimestamp } from "@/utils/format";

interface RelativeTimeProps {
  timestamp: Timestamp | undefined;
}

const RelativeTime: FC<RelativeTimeProps> = ({ timestamp }) => {
  if (!timestamp) {
    return (
      <Text size={TextSize.BODY_SM} variant={TextVariant.TERTIARY}>
        {EMPTY_VALUE}
      </Text>
    );
  }

  return (
    <Tooltip body={formatTimestamp(timestamp)}>
      <Text size={TextSize.BODY_SM} lineClamp={1} hasTooltip>
        {formatRelativeTime(timestampMs(timestamp))}
      </Text>
    </Tooltip>
  );
};

export default RelativeTime;
