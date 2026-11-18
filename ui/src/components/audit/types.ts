export enum AuditEntity {
  SUBJECT = "subject",
  GROUP = "group",
  BINDING = "binding",
  ROLE = "role",
  RESOURCE = "resource",
}

export interface AuditPhrase {
  noun: string;
  verb: string;
}
