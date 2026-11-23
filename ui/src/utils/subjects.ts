import { create } from "@bufbuild/protobuf";

import { type Subject, SubjectSchema, SubjectType } from "@/gen/latchkey/v1/common_pb";

const SUBJECT_TYPE_TO_PREFIX_MAP: Record<SubjectType, string> = {
  [SubjectType.UNSPECIFIED]: "unknown",
  [SubjectType.USER]: "user",
  [SubjectType.SERVICE]: "service",
};

export const formatSubjectKey = (subject: Subject | undefined) =>
  subject ? `${SUBJECT_TYPE_TO_PREFIX_MAP[subject.type]}:${subject.id}` : "";

const PREFIX_TO_SUBJECT_TYPE_MAP = new Map<string, SubjectType>([
  ["user", SubjectType.USER],
  ["service", SubjectType.SERVICE],
]);

export const parseSubjectKey = (key: string): Subject | undefined => {
  const separator = key.indexOf(":");
  if (separator < 0) return undefined;
  const type = PREFIX_TO_SUBJECT_TYPE_MAP.get(key.slice(0, separator));
  const id = key.slice(separator + 1);
  return type && id ? create(SubjectSchema, { type, id }) : undefined;
};
