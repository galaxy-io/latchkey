import type { ToggleOption } from "@galaxy-io/dls/inputs/ToggleInput";

import { SubjectType } from "@/gen/latchkey/v1/common_pb";

import { SUBJECT_TYPE_TO_LABEL_MAP } from "@/components/member/constants";

export const ADD_MEMBER_MODAL_TYPE_OPTIONS: ToggleOption[] = [
  SubjectType.USER,
  SubjectType.SERVICE,
].map((type) => ({ id: String(type), label: SUBJECT_TYPE_TO_LABEL_MAP[type] }));

export const ADD_MEMBER_MODAL_TYPE_TO_ID_LABEL_MAP: Record<SubjectType, string> = {
  [SubjectType.UNSPECIFIED]: "ID",
  [SubjectType.USER]: "Identity provider ID",
  [SubjectType.SERVICE]: "Service ID",
};

export const ADD_MEMBER_MODAL_TYPE_TO_ID_TOOLTIP_MAP: Record<SubjectType, string | undefined> = {
  [SubjectType.UNSPECIFIED]: undefined,
  [SubjectType.USER]:
    "The immutable ID your identity provider puts in the subject claim, not an email address.",
  [SubjectType.SERVICE]: "The identity the service's token names.",
};

export const ADD_MEMBER_MODAL_TYPE_TO_ID_PLACEHOLDER_MAP: Record<SubjectType, string> = {
  [SubjectType.UNSPECIFIED]: "",
  [SubjectType.USER]: "00u1a2b3c4...",
  [SubjectType.SERVICE]: "system:serviceaccount:prod:ci...",
};

export const ADD_MEMBER_MODAL_TYPE_TO_NAME_PLACEHOLDER_MAP: Record<SubjectType, string> = {
  [SubjectType.UNSPECIFIED]: "",
  [SubjectType.USER]: "Erin Walsh...",
  [SubjectType.SERVICE]: "CI deployer...",
};
