import type { FC } from "react";

import type { SubjectRecord } from "@/gen/latchkey/v1/subjects_pb";

import { getMemberStatus } from "@/components/member/utils";
import StatusMark from "@/components/StatusMark";

interface MemberStatusProps {
  isActive: SubjectRecord["active"];
}

const MemberStatus: FC<MemberStatusProps> = ({ isActive }) => (
  <StatusMark {...getMemberStatus(isActive)} />
);

export default MemberStatus;
