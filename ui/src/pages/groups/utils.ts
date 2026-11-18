import { isSearchMatch } from "@galaxy-io/dls/utils/search";

import { type Group, GroupSource } from "@/gen/latchkey/v1/groups_pb";

export const filterGroups = (groups: Group[], query = "") =>
  groups.filter((group) => isSearchMatch(query, group.name));

export const isGroupEditable = (group: Group) => group.source === GroupSource.MANUAL;
