import { type Timestamp, timestampMs } from "@bufbuild/protobuf/wkt";

import { EMPTY_VALUE, formatDate } from "@galaxy-io/dls/utils/format";

export const formatTimestamp = (timestamp: Timestamp | undefined) =>
  timestamp ? formatDate(timestampMs(timestamp), { style: "dateTime" }) : EMPTY_VALUE;
