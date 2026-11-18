import type { FC } from "react";

import type { AuditEntry } from "@/gen/latchkey/v1/audit_pb";

import { AUDIT_SYSTEM_ACTOR_TO_SENTENCE_MAP } from "@/components/audit/constants";
import Mention from "@/components/Mention";
import MemberMention from "@/components/member/MemberMention";

import { parseMemberKey } from "@/utils/members";

interface AuditActorProps {
  actor: AuditEntry["actor"];
}

const AuditActor: FC<AuditActorProps> = ({ actor }) => {
  const member = parseMemberKey(actor);
  if (member) return <MemberMention member={member} />;

  return <Mention label={actor} details={AUDIT_SYSTEM_ACTOR_TO_SENTENCE_MAP[actor]} />;
};

export default AuditActor;
