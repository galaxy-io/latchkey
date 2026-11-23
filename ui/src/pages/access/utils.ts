import { isSearchMatch } from "@galaxy-io/dls/utils/search";

import type { Binding } from "@/gen/latchkey/v1/bindings_pb";
import { type Domain, type Kind, type Member, SubjectType } from "@/gen/latchkey/v1/common_pb";
import type { Role } from "@/gen/latchkey/v1/roles_pb";

import {
  bindingAppliesToKind,
  formatBindingScope,
  readRoleKindActions,
} from "@/components/binding/utils";
import { formatDomainLabel, groupKindsByDomain } from "@/components/domain/utils";
import { formatKindLabel } from "@/components/kind/utils";

import {
  ACCESS_SHAPE_FILTER_TO_LABEL_MAP,
  ACCESS_SHAPE_SECTIONS,
} from "@/pages/access/components/shape/constants";
import { ACCESS_SCROLL_END_TOLERANCE_PX, ACCESS_WHEEL_LINE_PX } from "@/pages/access/constants";
import {
  type AccessNode,
  AccessNodeType,
  type AccessRow,
  AccessShapeFilter,
  type AccessShapeSection,
  AccessView,
} from "@/pages/access/types";

import { createIndexer } from "@/utils/lookups";
import { formatMemberKey } from "@/utils/members";

const ACCESS_MEMBER_NOUN = "member";
const ACCESS_BINDING_NOUN = "binding";

const collectBindings = (nodes: AccessNode[]): Binding[] =>
  nodes.flatMap((node) => (node.binding ? [node.binding] : collectBindings(node.children)));

const countMembers = (nodes: AccessNode[]) =>
  new Set(collectBindings(nodes).map((binding) => formatMemberKey(binding.member))).size;

const countBindings = (nodes: AccessNode[]) =>
  new Set(collectBindings(nodes).map((binding) => binding.id)).size;

const indexRolesByName = createIndexer((role: Role) => role.name);

const groupBindingsByRole = (bindings: Binding[]) => {
  const byRole = new Map<Role["name"], Binding[]>();
  for (const binding of bindings) {
    byRole.set(binding.role, [...(byRole.get(binding.role) ?? []), binding]);
  }
  return byRole;
};

const activeKindsByDomain = (kinds: Kind[]) =>
  groupKindsByDomain(kinds.filter((kind) => !kind.retired));

const createDomainRoleNodes = (
  domain: string,
  kind: Kind,
  roles: Role[],
  bindingsByRole: Map<Role["name"], Binding[]>,
): AccessNode[] =>
  roles.flatMap((role) => {
    const actions = readRoleKindActions(role, kind);
    if (actions.length === 0) return [];
    const id = `${kind.name}/${role.name}`;
    const children = (bindingsByRole.get(role.name) ?? [])
      .filter((binding) => bindingAppliesToKind(binding, kind))
      .sort((a, b) => formatMemberKey(a.member).localeCompare(formatMemberKey(b.member)))
      .map(
        (binding): AccessNode => ({
          id: `${id}/${binding.id}`,
          type: AccessNodeType.BINDING,
          depth: 3,
          domain,
          kind,
          role,
          actions,
          binding,
          appliesCount: 1,
          appliesNoun: ACCESS_MEMBER_NOUN,
          children: [],
        }),
      );
    return [
      {
        id,
        type: AccessNodeType.ROLE,
        depth: 2,
        domain,
        kind,
        role,
        actions,
        appliesCount: countMembers(children),
        appliesNoun: ACCESS_MEMBER_NOUN,
        children,
      },
    ];
  });

export const buildAccessTreeByDomain = (kinds: Kind[], roles: Role[], bindings: Binding[]) => {
  const bindingsByRole = groupBindingsByRole(bindings);
  return activeKindsByDomain(kinds).map(([domain, domainKinds]): AccessNode => {
    const children = domainKinds.map((kind): AccessNode => {
      const roleNodes = createDomainRoleNodes(domain, kind, roles, bindingsByRole);
      return {
        id: kind.name,
        type: AccessNodeType.KIND,
        depth: 1,
        domain,
        kind,
        actions: [],
        appliesCount: countMembers(roleNodes),
        appliesNoun: ACCESS_MEMBER_NOUN,
        children: roleNodes,
      };
    });
    return {
      id: domain,
      type: AccessNodeType.DOMAIN,
      depth: 0,
      domain,
      actions: [],
      appliesCount: countMembers(children),
      appliesNoun: ACCESS_MEMBER_NOUN,
      children,
    };
  });
};

const createMemberKindNodes = (
  memberKey: string,
  domain: string,
  kinds: Kind[],
  rolesByName: Map<Role["name"], Role>,
  bindings: Binding[],
): AccessNode[] =>
  kinds.flatMap((kind) => {
    const id = `${memberKey}/${kind.name}`;
    const children = bindings
      .filter((binding) => bindingAppliesToKind(binding, kind))
      .flatMap((binding): AccessNode[] => {
        const role = rolesByName.get(binding.role);
        const actions = readRoleKindActions(role, kind);
        if (actions.length === 0) return [];
        return [
          {
            id: `${id}/${binding.id}`,
            type: AccessNodeType.ROLE,
            depth: 3,
            domain,
            kind,
            role,
            actions,
            binding,
            appliesCount: 1,
            appliesNoun: ACCESS_BINDING_NOUN,
            children: [],
          },
        ];
      });
    if (children.length === 0) return [];
    return [
      {
        id,
        type: AccessNodeType.KIND,
        depth: 2,
        domain,
        kind,
        actions: [],
        appliesCount: children.length,
        appliesNoun: ACCESS_BINDING_NOUN,
        children,
      },
    ];
  });

export const buildAccessTreeByMember = (kinds: Kind[], roles: Role[], bindings: Binding[]) => {
  const byMember = new Map<string, Binding[]>();
  for (const binding of bindings) {
    const key = formatMemberKey(binding.member);
    byMember.set(key, [...(byMember.get(key) ?? []), binding]);
  }
  const kindsByDomain = activeKindsByDomain(kinds);
  const rolesByName = indexRolesByName(roles);
  return [...byMember.entries()]
    .sort(([a], [b]) => a.localeCompare(b))
    .flatMap(([memberKey, memberBindings]): AccessNode[] => {
      const children = kindsByDomain.flatMap(([domain, domainKinds]): AccessNode[] => {
        const kindNodes = createMemberKindNodes(
          memberKey,
          domain,
          domainKinds,
          rolesByName,
          memberBindings,
        );
        if (kindNodes.length === 0) return [];
        return [
          {
            id: `${memberKey}/${domain}`,
            type: AccessNodeType.DOMAIN,
            depth: 1,
            domain,
            actions: [],
            appliesCount: countBindings(kindNodes),
            appliesNoun: ACCESS_BINDING_NOUN,
            children: kindNodes,
          },
        ];
      });
      if (children.length === 0) return [];
      return [
        {
          id: memberKey,
          type: AccessNodeType.MEMBER,
          depth: 0,
          domain: "",
          member: memberBindings[0]?.member,
          actions: [],
          appliesCount: countBindings(children),
          appliesNoun: ACCESS_BINDING_NOUN,
          children,
        },
      ];
    });
};

const readNodeTerms = (
  node: AccessNode,
  getMemberName: (member?: Member) => string,
  domains: readonly Domain[],
) => {
  if (node.binding) {
    return [
      formatMemberKey(node.binding.member),
      getMemberName(node.binding.member),
      node.binding.role,
      formatBindingScope(node.binding.scope),
    ];
  }
  if (node.type === AccessNodeType.MEMBER) {
    return [formatMemberKey(node.member), getMemberName(node.member)];
  }
  if (node.type === AccessNodeType.ROLE) return [node.role?.name];
  if (node.type === AccessNodeType.KIND) {
    return node.kind ? [node.kind.name, formatKindLabel(node.kind)] : [];
  }
  return [node.domain, formatDomainLabel(node.domain, domains)];
};

export const filterAccessTree = (
  nodes: AccessNode[],
  query: string,
  getMemberName: (member?: Member) => string,
  domains: readonly Domain[],
): AccessNode[] =>
  nodes.flatMap((node) => {
    if (isSearchMatch(query, ...readNodeTerms(node, getMemberName, domains))) return [node];
    const children = filterAccessTree(node.children, query, getMemberName, domains);
    return children.length > 0 ? [{ ...node, children }] : [];
  });

export const flattenAccessTree = (
  nodes: AccessNode[],
  expandedIds: ReadonlySet<string>,
  isAllExpanded: boolean,
): AccessRow[] =>
  nodes.flatMap(({ children, ...node }) => {
    const isExpanded = children.length > 0 && (isAllExpanded || expandedIds.has(node.id));
    return [
      { ...node, childCount: children.length, isExpanded },
      ...(isExpanded ? flattenAccessTree(children, expandedIds, isAllExpanded) : []),
    ];
  });

export const isAccessScrolledToEnd = (scroll: HTMLElement) =>
  scroll.scrollTop + scroll.clientHeight >= scroll.scrollHeight - ACCESS_SCROLL_END_TOLERANCE_PX;

const ACCESS_WHEEL_DELTA_MODE_TO_SCALE_MAP: Record<number, (pageHeight: number) => number> = {
  [WheelEvent.DOM_DELTA_PIXEL]: () => 1,
  [WheelEvent.DOM_DELTA_LINE]: () => ACCESS_WHEEL_LINE_PX,
  [WheelEvent.DOM_DELTA_PAGE]: (pageHeight) => pageHeight,
};

export const getAccessWheelDeltaPx = (event: WheelEvent, pageHeight: number) =>
  event.deltaY * (ACCESS_WHEEL_DELTA_MODE_TO_SCALE_MAP[event.deltaMode]?.(pageHeight) ?? 1);

const isSubjectOf = (binding: Binding, type: SubjectType) =>
  binding.member?.member.case === "subject" && binding.member.member.value.type === type;

const ACCESS_SHAPE_FILTER_TO_PREDICATE_MAP: Record<
  AccessShapeFilter,
  (binding: Binding, builtinRoles: Set<Role["name"]>) => boolean
> = {
  [AccessShapeFilter.TENANT]: (binding) => binding.scope?.scope.case !== "resource",
  [AccessShapeFilter.RESOURCE]: (binding) => binding.scope?.scope.case === "resource",
  [AccessShapeFilter.GROUPS]: (binding) => binding.member?.member.case === "groupId",
  [AccessShapeFilter.USERS]: (binding) => isSubjectOf(binding, SubjectType.USER),
  [AccessShapeFilter.SERVICES]: (binding) => isSubjectOf(binding, SubjectType.SERVICE),
  [AccessShapeFilter.DEFAULT_ROLES]: (binding, builtinRoles) => builtinRoles.has(binding.role),
  [AccessShapeFilter.CUSTOM_ROLES]: (binding, builtinRoles) => !builtinRoles.has(binding.role),
};

const readBuiltinRoleNames = (roles: Role[]) =>
  new Set(roles.filter((role) => role.builtin).map((role) => role.name));

export const filterAccessShape = (
  bindings: Binding[],
  roles: Role[],
  filter: AccessShapeFilter | undefined,
) => {
  if (!filter) return bindings;
  const builtinRoles = readBuiltinRoleNames(roles);
  return bindings.filter((binding) =>
    ACCESS_SHAPE_FILTER_TO_PREDICATE_MAP[filter](binding, builtinRoles),
  );
};

export const summarizeAccessShape = (roles: Role[], bindings: Binding[]): AccessShapeSection[] => {
  const builtinRoles = readBuiltinRoleNames(roles);
  return ACCESS_SHAPE_SECTIONS.map((section) => ({
    label: section.label,
    rows: section.filters.map((filter) => ({
      filter,
      label: ACCESS_SHAPE_FILTER_TO_LABEL_MAP[filter],
      count: bindings.filter((binding) =>
        ACCESS_SHAPE_FILTER_TO_PREDICATE_MAP[filter](binding, builtinRoles),
      ).length,
    })),
  }));
};

export const pruneAccessTree = (nodes: AccessNode[]): AccessNode[] =>
  nodes.flatMap((node) => {
    if (node.binding) return [node];
    const children = pruneAccessTree(node.children);
    return children.length > 0 ? [{ ...node, children }] : [];
  });

export const ACCESS_VIEW_TO_TREE_BUILDER_MAP: Record<
  AccessView,
  (kinds: Kind[], roles: Role[], bindings: Binding[]) => AccessNode[]
> = {
  [AccessView.DOMAIN]: buildAccessTreeByDomain,
  [AccessView.MEMBER]: buildAccessTreeByMember,
};
