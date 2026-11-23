import type { FC, PropsWithChildren, ReactNode } from "react";

import Chip, { ChipSize, ChipVariant } from "@galaxy-io/dls/chips/Chip";
import Box from "@galaxy-io/dls/layout/Box";
import Divider from "@galaxy-io/dls/layout/Divider";
import EmptyLayout, { EmptyLayoutSize } from "@galaxy-io/dls/layout/EmptyLayout";
import Widget from "@galaxy-io/dls/widget/Widget";

interface DrawerSectionProps {
  header: string;
  count: number | undefined;
  emptyHeader: string;
  emptyMessage?: string;
  toolbar?: ReactNode;
  isLoading?: boolean;
  isFlush?: boolean;
}

const DrawerSection: FC<PropsWithChildren<DrawerSectionProps>> = ({
  header,
  count,
  emptyHeader,
  emptyMessage,
  toolbar,
  isLoading = false,
  isFlush = false,
  children,
}) => (
  <Widget
    isCollapsible
    defaultIsOpen
    header={header}
    isLoading={isLoading}
    isFlush={isFlush && (count !== 0 || !!toolbar)}
    gap={0}
    actions={
      count !== undefined && (
        <Chip
          hasBorder
          isPill
          count={count}
          ariaLabel={`${count} ${header.toLowerCase()}`}
          size={ChipSize.SMALL}
          variant={ChipVariant.SECONDARY}
        />
      )
    }
  >
    {toolbar && (
      <>
        <Box padding={12}>{toolbar}</Box>
        <Divider />
      </>
    )}
    {count === 0 ? (
      <Box padding={12}>
        <EmptyLayout size={EmptyLayoutSize.SMALL} header={emptyHeader} description={emptyMessage} />
      </Box>
    ) : (
      children
    )}
  </Widget>
);

export default DrawerSection;
