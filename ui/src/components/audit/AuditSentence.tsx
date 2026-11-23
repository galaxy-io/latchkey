import type { FC } from "react";

import { styled } from "@linaria/react";
import pluralize from "pluralize";

import { t } from "@galaxy-io/dls/theme/tokens/t";

import type { AuditEntry } from "@/gen/latchkey/v1/audit_pb";

import AuditActor from "@/components/audit/AuditActor";
import AuditTarget from "@/components/audit/AuditTarget";
import AuditWord from "@/components/audit/AuditWord";
import {
  AUDIT_MEMBERS_OPERATION,
  AUDIT_OPERATION_TO_PHRASE_MAP,
  AUDIT_RENAME_OPERATION,
} from "@/components/audit/constants";
import { AuditEntity } from "@/components/audit/types";
import { readAuditCount, readAuditPayload, readAuditString } from "@/components/audit/utils";
import BindingScope from "@/components/binding/BindingScope";
import {
  createResourceScope,
  createTenantScope,
  formatBindingScopePhrase,
} from "@/components/binding/utils";
import MemberMention from "@/components/member/MemberMention";

import { createGroupMember, parseMemberKey } from "@/utils/members";

const AuditSentenceLine = styled.div`
  display: flex;
  align-items: center;
  gap: ${t.space[4]};
  white-space: nowrap;

  & > * {
    flex-shrink: 0;
  }
`;

interface AuditSentenceProps {
  entry: AuditEntry;
}

const AuditSentence: FC<AuditSentenceProps> = ({ entry }) => {
  const payload = readAuditPayload(entry);
  const read = (key: string) => readAuditString(payload, key);
  const phrase = AUDIT_OPERATION_TO_PHRASE_MAP[entry.operation];
  const [entity] = entry.operation.split(".");

  const renderMembersChange = () => {
    const added = readAuditCount(payload, "added");
    const removed = readAuditCount(payload, "removed");
    const group = <MemberMention member={createGroupMember(read("group_id"))} />;
    if (added && removed) {
      return (
        <>
          <AuditWord>{`${pluralize("member", added, true)} added and ${removed} removed in`}</AuditWord>
          {group}
        </>
      );
    }
    return (
      <>
        <AuditWord>
          {removed
            ? `${pluralize("member", removed, true)} removed from`
            : `${pluralize("member", added, true)} added to`}
        </AuditWord>
        {group}
      </>
    );
  };

  const renderBinding = () => {
    const member = parseMemberKey(`${read("member_type")}:${read("member_id")}`);
    const kind = read("kind");
    const scope = kind ? createResourceScope(kind, read("resource_id")) : createTenantScope();
    return (
      <>
        <AuditWord>{phrase ? `${phrase.noun} ${phrase.verb}` : entry.operation}</AuditWord>
        {member && <MemberMention member={member} />}
        <AuditWord>on</AuditWord>
        {kind ? (
          <BindingScope scope={scope} />
        ) : (
          <AuditWord>{formatBindingScopePhrase(scope)}</AuditWord>
        )}
      </>
    );
  };

  const renderStatement = () => {
    if (entry.operation === AUDIT_MEMBERS_OPERATION) return renderMembersChange();
    if (entity === AuditEntity.BINDING) return renderBinding();
    if (!phrase) return <AuditWord>{entry.operation}</AuditWord>;

    const previousName = readAuditString(readAuditPayload(entry, "before"), "name");
    const verb =
      entry.operation === AUDIT_RENAME_OPERATION && previousName
        ? `${phrase.verb} from ${previousName}`
        : phrase.verb;
    return (
      <>
        <AuditWord>{phrase.noun}</AuditWord>
        <AuditTarget entry={entry} />
        <AuditWord>{verb}</AuditWord>
      </>
    );
  };

  return (
    <AuditSentenceLine>
      {renderStatement()}
      <AuditWord>by</AuditWord>
      <AuditActor actor={entry.actor} />
    </AuditSentenceLine>
  );
};

export default AuditSentence;
