import { create } from "@bufbuild/protobuf";

import { type Subject, SubjectSchema, SubjectType } from "@/gen/latchkey/v1/common_pb";

const SUBJECT_TYPE_TO_PREFIX_MAP: Record<SubjectType, string> = {
  [SubjectType.UNSPECIFIED]: "unknown",
  [SubjectType.USER]: "user",
  [SubjectType.SERVICE]: "service",
};

export const formatSubjectKey = (subject: Subject | undefined) =>
  subject ? `${SUBJECT_TYPE_TO_PREFIX_MAP[subject.type]}:${subject.id}` : "";

const PREFIX_TO_SUBJECT_TYPE_MAP: Record<string, SubjectType | undefined> = {
  user: SubjectType.USER,
  service: SubjectType.SERVICE,
};

export const parseSubjectKey = (key: string): Subject | undefined => {
  const separator = key.indexOf(":");
  const type = PREFIX_TO_SUBJECT_TYPE_MAP[key.slice(0, separator)];
  const id = key.slice(separator + 1);
  return type && id ? create(SubjectSchema, { type, id }) : undefined;
};
