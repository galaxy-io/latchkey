import type { FC } from "react";

import type { AuditEntry } from "@/gen/latchkey/v1/audit_pb";

import { AUDIT_DOMAIN_ENTITY, AUDIT_KIND_ENTITY } from "@/components/audit/constants";
import { AuditEntity } from "@/components/audit/types";
import { readAuditPayload, readAuditString } from "@/components/audit/utils";
import BindingScope from "@/components/binding/BindingScope";
import { createResourceScope } from "@/components/binding/utils";
import DomainMention from "@/components/domain/DomainMention";
import KindMention from "@/components/kind/KindMention";
import Mention from "@/components/Mention";
import MemberMention from "@/components/member/MemberMention";
import RoleName from "@/components/role/RoleName";

import { createGroupMember, parseMemberKey } from "@/utils/members";

interface AuditTargetProps {
  entry: AuditEntry;
}

const AuditTarget: FC<AuditTargetProps> = ({ entry }) => {
  const payload = readAuditPayload(entry);
  const read = (key: string) => readAuditString(payload, key);
  const [entity] = entry.operation.split(".");

  if (entity === AuditEntity.SUBJECT) {
    const member = parseMemberKey(`${read("type")}:${read("id")}`);
    return member ? <MemberMention member={member} /> : null;
  }

  if (entity === AuditEntity.GROUP) {
    const groupId = read("group_id") || read("id");
    return groupId ? <MemberMention member={createGroupMember(groupId)} /> : null;
  }

  if (entity === AuditEntity.ROLE) {
    return <RoleName name={read("name")} />;
  }

  if (entity === AuditEntity.RESOURCE) {
    return <BindingScope scope={createResourceScope(read("kind"), read("resource_id"))} />;
  }

  if (entity === AUDIT_DOMAIN_ENTITY) {
    return <DomainMention domain={read("name")} />;
  }

  if (entity === AUDIT_KIND_ENTITY) {
    return <KindMention name={read("name")} />;
  }

  return <Mention label={read("name") || read("id")} />;
};

export default AuditTarget;
