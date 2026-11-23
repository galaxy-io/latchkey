import type { TableColumn } from "@galaxy-io/dls/table/types";
import Text, { TextSize } from "@galaxy-io/dls/text/Text";
import { FontFamily } from "@galaxy-io/dls/theme/enums";

import type { AuditEntry } from "@/gen/latchkey/v1/audit_pb";

import AuditSentence from "@/components/audit/AuditSentence";
import type { AuditPhrase } from "@/components/audit/types";

import { formatTimestamp } from "@/utils/format";

export const AUDIT_MEMBERS_OPERATION = "group.members";
export const AUDIT_RENAME_OPERATION = "group.rename";
export const AUDIT_KIND_ENTITY = "kind";
export const AUDIT_DOMAIN_ENTITY = "domain";

export const AUDIT_OPERATION_TO_PHRASE_MAP: Record<string, AuditPhrase> = {
  "subject.create": { noun: "Member", verb: "added" },
  "subject.update": { noun: "Member", verb: "changed" },
  "group.create": { noun: "Group", verb: "created" },
  "group.rename": { noun: "Group", verb: "renamed" },
  "group.delete": { noun: "Group", verb: "deleted" },
  "group.restore": { noun: "Group", verb: "restored" },
  "binding.create": { noun: "Access", verb: "granted to" },
  "binding.delete": { noun: "Access", verb: "removed from" },
  "resource.purge": { noun: "Resource", verb: "purged" },
  "role.create": { noun: "Role", verb: "created" },
  "role.update": { noun: "Role", verb: "changed" },
  "role.delete": { noun: "Role", verb: "deleted" },
  "domain.owner": { noun: "Domain", verb: "owner set" },
  "domain.display": { noun: "Domain", verb: "updated" },
  "kind.upsert": { noun: "Kind", verb: "registered" },
};

export const AUDIT_SYSTEM_ACTOR_TO_SENTENCE_MAP: Record<string, string | undefined> = {
  directory: "Directory sync applies the members and groups your identity provider sends",
  config: "The server applies what its environment sets each time it starts",
  bootstrap: "Bootstrap provisioned the first tenant and its first Admin",
};

const AUDIT_COLUMN_WIDTH_REVISION = 88;
const AUDIT_COLUMN_WIDTH_CREATED_AT = 176;
const AUDIT_COLUMN_MIN_WIDTH_CHANGE = 720;

export const AUDIT_COLUMNS: TableColumn<AuditEntry>[] = [
  {
    id: "revision",
    header: "Revision",
    width: AUDIT_COLUMN_WIDTH_REVISION,
    cell: ({ row }) => (
      <Text size={TextSize.BODY_SM} family={FontFamily.MONO}>
        {String(row.revision)}
      </Text>
    ),
  },
  {
    id: "createdAt",
    header: "Time",
    width: AUDIT_COLUMN_WIDTH_CREATED_AT,
    cell: ({ row }) => (
      <Text size={TextSize.BODY_SM} lineClamp={1}>
        {formatTimestamp(row.createdAt)}
      </Text>
    ),
  },
  {
    id: "change",
    header: "Change",
    isRowHeader: true,
    minWidth: AUDIT_COLUMN_MIN_WIDTH_CHANGE,
    cell: ({ row }) => <AuditSentence entry={row} />,
  },
];
