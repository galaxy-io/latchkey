import type { SubjectRecord } from "@/gen/latchkey/v1/subjects_pb";

import { MEMBER_ACTIVE_STATUS, MEMBER_INACTIVE_STATUS } from "@/components/member/constants";

export const getMemberStatus = (isActive: SubjectRecord["active"]) =>
  isActive ? MEMBER_ACTIVE_STATUS : MEMBER_INACTIVE_STATUS;

export const formatMemberName = (record: SubjectRecord) =>
  record.displayName || record.subject?.id || "";
