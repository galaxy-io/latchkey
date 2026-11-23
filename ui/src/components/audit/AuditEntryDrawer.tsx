import type { FC } from "react";

import { css } from "@linaria/core";

import Button, { ButtonVariant } from "@galaxy-io/dls/buttons/Button";
import Drawer, { DrawerSize } from "@galaxy-io/dls/drawer/Drawer";
import ErrorLayout from "@galaxy-io/dls/layout/ErrorLayout";
import Flex, { AlignItems, FlexDirection } from "@galaxy-io/dls/layout/Flex";
import PendingLayout from "@galaxy-io/dls/layout/PendingLayout";
import CodeBlock, { CodeBlockLanguage } from "@galaxy-io/dls/text/CodeBlock";
import { t } from "@galaxy-io/dls/theme/tokens/t";

import type { AuditEntry } from "@/gen/latchkey/v1/audit_pb";

import AuditActor from "@/components/audit/AuditActor";
import { createAuditDiff } from "@/components/audit/utils";
import CopyableId from "@/components/CopyableId";
import DrawerHeader from "@/components/DrawerHeader";
import IconTile from "@/components/IconTile";
import KeyValueList from "@/components/KeyValueList";
import KeyValueListRow from "@/components/KeyValueListRow";

import { LATCHKEY_NAV_ITEM_TO_ICON_MAP } from "@/module/nav";
import { LatchkeyNavItem } from "@/module/types";

import { formatTimestamp } from "@/utils/format";

const AUDIT_ENTRY_DRAWER_DIFF_CSS = css`
  background: ${t.color.background.primary};
`;

interface AuditEntryDrawerProps {
  entry: AuditEntry | undefined;
  isOpen: boolean;
  isLoading: boolean;
  onClose: () => void;
}

const AuditEntryDrawer: FC<AuditEntryDrawerProps> = ({ entry, isOpen, isLoading, onClose }) => (
  <Drawer
    size={DrawerSize.MEDIUM}
    isOpen={isOpen}
    hasDividers
    onOpenChange={(next) => {
      if (!next) onClose();
    }}
    header={
      entry ? (
        <DrawerHeader
          avatar={<IconTile icon={LATCHKEY_NAV_ITEM_TO_ICON_MAP[LatchkeyNavItem.AUDIT]} />}
          title={`Revision ${entry.revision}`}
          subheader="Change"
        />
      ) : (
        "Change"
      )
    }
  >
    {!entry && isLoading && <PendingLayout />}
    {!entry && !isLoading && (
      <ErrorLayout
        header="Change not found"
        description="It is outside the selected timeframe and filters."
        actions={<Button label="Close" variant={ButtonVariant.SECONDARY} onClick={onClose} />}
      />
    )}
    {entry && (
      <Flex direction={FlexDirection.COLUMN} alignItems={AlignItems.STRETCH} gap={12}>
        <KeyValueList>
          <KeyValueListRow
            label="ID"
            value={<CopyableId value={entry.id} ariaLabel="Copy entry ID" />}
          />
          <KeyValueListRow label="Time" value={formatTimestamp(entry.createdAt)} />
          <KeyValueListRow label="Actor" value={<AuditActor actor={entry.actor} />} />
          {entry.impersonator && (
            <KeyValueListRow
              label="On behalf of"
              value={<AuditActor actor={entry.impersonator} />}
            />
          )}
          <KeyValueListRow label="Operation" value={entry.operation} isMono />
        </KeyValueList>
        <CodeBlock
          label="Changes"
          language={CodeBlockLanguage.JSON}
          content={createAuditDiff(entry.before, entry.after)}
          hasHeader={false}
          isDiff
          className={AUDIT_ENTRY_DRAWER_DIFF_CSS}
        />
      </Flex>
    )}
  </Drawer>
);

export default AuditEntryDrawer;
