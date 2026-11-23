import { isSearchMatch } from "@galaxy-io/dls/utils/search";

import type { Binding } from "@/gen/latchkey/v1/bindings_pb";
import { type Group, GroupSource } from "@/gen/latchkey/v1/groups_pb";

import { formatBindingScope } from "@/components/binding/utils";

import {
  BINDINGS_DEFAULT_VIEWER_ROLE,
  BINDINGS_SCOPE_CASE_TO_FILTER_MAP,
} from "@/pages/bindings/constants";
import type { BindingsScopeFilter } from "@/pages/bindings/types";

import { formatMemberKey } from "@/utils/members";

interface BindingsFilter {
  q?: string;
  roleFilter?: string;
  scopeFilter?: BindingsScopeFilter;
  getMemberName: (binding: Binding) => string;
}

export const filterBindings = (
  bindings: Binding[],
  { q, roleFilter, scopeFilter, getMemberName }: BindingsFilter,
) =>
  bindings.filter(
    (binding) =>
      (!roleFilter || binding.role === roleFilter) &&
      (!scopeFilter ||
        BINDINGS_SCOPE_CASE_TO_FILTER_MAP[binding.scope?.scope.case ?? ""] === scopeFilter) &&
      isSearchMatch(
        q ?? "",
        binding.role,
        formatBindingScope(binding.scope),
        formatMemberKey(binding.member),
        getMemberName(binding),
      ),
  );

export const isDefaultViewerBinding = (binding: Binding | undefined, groups: Group[]) => {
  const member = binding?.member?.member;
  return (
    binding?.role === BINDINGS_DEFAULT_VIEWER_ROLE &&
    member?.case === "groupId" &&
    groups.some((group) => group.id === member.value && group.source === GroupSource.BUILTIN)
  );
};

export const filterMemberRoleBindings = (bindings: Binding[], binding: Binding) => {
  const memberKey = formatMemberKey(binding.member);
  return bindings.filter(
    (candidate) =>
      candidate.role === binding.role && formatMemberKey(candidate.member) === memberKey,
  );
};
