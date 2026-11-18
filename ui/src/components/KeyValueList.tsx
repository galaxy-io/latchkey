import { Children, type FC, type PropsWithChildren } from "react";

import { styled } from "@linaria/react";

import Box, { BoxVariant } from "@galaxy-io/dls/layout/Box";
import { HAIRLINE_WIDTH } from "@galaxy-io/dls/styles/mixins";
import { Radius } from "@galaxy-io/dls/theme/enums";
import { t } from "@galaxy-io/dls/theme/tokens/t";

const ListItem = styled.div`
  display: flex;
  align-items: center;
  min-height: ${t.size.control.xLarge};
  padding: ${t.space[4]} ${t.space[12]};

  &:not(:last-child) {
    border-bottom: ${HAIRLINE_WIDTH} solid ${t.color.border.primary};
  }
`;

interface KeyValueListProps {
  variant?: BoxVariant;
  hasBorder?: boolean;
}

const KeyValueList: FC<PropsWithChildren<KeyValueListProps>> = ({
  variant = BoxVariant.PRIMARY,
  hasBorder = true,
  children,
}) => {
  return (
    <Box
      variant={variant}
      {...(hasBorder ? { radius: Radius.LG, hasBorder: true } : {})}
      overflow="hidden"
      fillWidth
    >
      {Children.map(children, (child) => (child ? <ListItem>{child}</ListItem> : null))}
    </Box>
  );
};

export default KeyValueList;
