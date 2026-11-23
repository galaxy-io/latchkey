import type { SelectOption } from "@galaxy-io/dls/inputs/SelectInput";

import {
  BINDING_SCOPE_RESOURCE_LABEL,
  BINDING_SCOPE_TENANT_LABEL,
} from "@/components/binding/constants";

import { BindingsScopeFilter } from "@/pages/bindings/types";

export const BINDINGS_SCOPE_FILTER_OPTIONS: SelectOption<BindingsScopeFilter>[] = [
  { id: BindingsScopeFilter.TENANT, label: BINDING_SCOPE_TENANT_LABEL },
  { id: BindingsScopeFilter.RESOURCE, label: BINDING_SCOPE_RESOURCE_LABEL },
];

export const BINDINGS_SCOPE_CASE_TO_FILTER_MAP: Record<string, BindingsScopeFilter | undefined> = {
  tenant: BindingsScopeFilter.TENANT,
  resource: BindingsScopeFilter.RESOURCE,
};

export const BINDINGS_FILTER_SELECT_WIDTH = 160;
export const BINDINGS_DEFAULT_VIEWER_ROLE = "viewer";
