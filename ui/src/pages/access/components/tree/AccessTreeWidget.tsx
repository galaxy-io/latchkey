import { type FC, type ReactNode, useMemo, useState } from "react";

import FlexItem from "@galaxy-io/dls/layout/FlexItem";
import InfiniteTable from "@galaxy-io/dls/table/InfiniteTable";
import Widget from "@galaxy-io/dls/widget/Widget";

import type { Binding } from "@/gen/latchkey/v1/bindings_pb";
import type { Role } from "@/gen/latchkey/v1/roles_pb";

import { ACCESS_TREE_COLUMNS } from "@/pages/access/components/tree/constants";
import type { AccessNode, AccessRow } from "@/pages/access/types";
import { flattenAccessTree } from "@/pages/access/utils";

interface AccessTreeWidgetProps {
  header: string;
  tree: AccessNode[];
  isSearching: boolean;
  emptyState: ReactNode;
  actions?: ReactNode;
  onBindingClick: (binding: Binding) => void;
  onRoleClick: (role: Role) => void;
}

const AccessTreeWidget: FC<AccessTreeWidgetProps> = ({
  header,
  tree,
  isSearching,
  emptyState,
  actions,
  onBindingClick,
  onRoleClick,
}) => {
  const [expandedIds, setExpandedIds] = useState<ReadonlySet<string>>(
    () => new Set(tree.map((node) => node.id)),
  );
  const rows = useMemo(
    () => flattenAccessTree(tree, expandedIds, isSearching),
    [tree, expandedIds, isSearching],
  );

  const handleRowClick = (row: AccessRow) => {
    if (row.binding) {
      onBindingClick(row.binding);
      return;
    }
    if (row.childCount > 0 && !isSearching) {
      setExpandedIds((prev) => {
        const next = new Set(prev);
        if (!next.delete(row.id)) next.add(row.id);
        return next;
      });
      return;
    }
    if (row.role) onRoleClick(row.role);
  };

  return (
    <Widget header={header} actions={actions} isFlush gap={0}>
      <FlexItem grow={1} minHeight={0}>
        <InfiniteTable<AccessRow>
          ariaLabel={header}
          columns={ACCESS_TREE_COLUMNS}
          data={rows}
          getRowId={(row) => row.id}
          onRowClick={handleRowClick}
          emptyState={emptyState}
        />
      </FlexItem>
    </Widget>
  );
};

export default AccessTreeWidget;
