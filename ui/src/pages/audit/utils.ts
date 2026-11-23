import { timestampFromMs } from "@bufbuild/protobuf/wkt";

import { AUDIT_SINCE_ROUNDING_MS, AUDIT_TIMEFRAME_TO_MS_MAP } from "@/pages/audit/constants";
import type { AuditTimeframe } from "@/pages/audit/types";

export const getAuditSince = (timeframe: AuditTimeframe) => {
  const durationMs = AUDIT_TIMEFRAME_TO_MS_MAP[timeframe];
  if (durationMs === undefined) return undefined;
  const since = Date.now() - durationMs;
  return timestampFromMs(Math.floor(since / AUDIT_SINCE_ROUNDING_MS) * AUDIT_SINCE_ROUNDING_MS);
};
