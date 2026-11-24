import type { FC, PropsWithChildren, ReactNode } from "react";

import Chip, { ChipSize, ChipVariant } from "@galaxy-io/dls/chips/Chip";
import Box from "@galaxy-io/dls/layout/Box";
import Divider from "@galaxy-io/dls/layout/Divider";
import EmptyLayout, { EmptyLayoutSize } from "@galaxy-io/dls/layout/EmptyLayout";
import ErrorLayout, { ErrorLayoutSize } from "@galaxy-io/dls/layout/ErrorLayout";
import Widget from "@galaxy-io/dls/widget/Widget";

interface DrawerSectionProps {
  header: string;
  count: number | undefined;
  emptyHeader: string;
  emptyMessage?: string;
  toolbar?: ReactNode;
  isLoading?: boolean;
  isError?: boolean;
  isFlush?: boolean;
}

const DrawerSection: FC<PropsWithChildren<DrawerSectionProps>> = ({
  header,
  count,
  emptyHeader,
  emptyMessage,
  toolbar,
  isLoading = false,
  isError = false,
  isFlush = false,
  children,
}) => {
  const renderBody = () => {
    if (isError) {
      return (
        <Box padding={12}>
          <ErrorLayout
            size={ErrorLayoutSize.SMALL}
            header={`Failed to load ${header.toLowerCase()}`}
            description="Try again in a moment."
          />
        </Box>
      );
    }
    if (count === 0) {
      return (
        <Box padding={12}>
          <EmptyLayout
            size={EmptyLayoutSize.SMALL}
            header={emptyHeader}
            description={emptyMessage}
          />
        </Box>
      );
    }
    return children;
  };

  return (
    <Widget
      isCollapsible
      defaultIsOpen
      header={header}
      isLoading={isLoading && !isError}
      isFlush={isFlush && !isError && (count !== 0 || !!toolbar)}
      gap={0}
      actions={
        !isError &&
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
      {renderBody()}
    </Widget>
  );
};

export default DrawerSection;
