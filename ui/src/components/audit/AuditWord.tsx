import type { FC, PropsWithChildren } from "react";

import FlexItem from "@galaxy-io/dls/layout/FlexItem";
import Text, { TextSize, TextVariant } from "@galaxy-io/dls/text/Text";

const AuditWord: FC<PropsWithChildren> = ({ children }) => (
  <FlexItem shrink={0}>
    <Text size={TextSize.BODY_SM} variant={TextVariant.SECONDARY}>
      {children}
    </Text>
  </FlexItem>
);

export default AuditWord;
