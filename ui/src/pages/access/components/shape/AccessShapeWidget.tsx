import type { FC } from "react";

import { styled } from "@linaria/react";

import Flex, { AlignItems, FlexDirection } from "@galaxy-io/dls/layout/Flex";
import FlexItem from "@galaxy-io/dls/layout/FlexItem";
import Square, { SquareSize } from "@galaxy-io/dls/shapes/Square";
import { FOCUS_RING } from "@galaxy-io/dls/styles/mixins";
import Text, { TextSize, TextVariant, TextWeight } from "@galaxy-io/dls/text/Text";
import { t } from "@galaxy-io/dls/theme/tokens/t";
import { formatNumber } from "@galaxy-io/dls/utils/format";
import Widget from "@galaxy-io/dls/widget/Widget";

import type { Binding } from "@/gen/latchkey/v1/bindings_pb";
import type { Role } from "@/gen/latchkey/v1/roles_pb";

import AccessShapeBar from "@/pages/access/components/shape/AccessShapeBar";
import { ACCESS_SHAPE_FILTER_TO_COLOR_MAP } from "@/pages/access/components/shape/constants";
import type { AccessShapeFilter } from "@/pages/access/types";
import { summarizeAccessShape } from "@/pages/access/utils";

const AccessShapeRowButton = styled.button`
  ${FOCUS_RING}
  display: flex;
  align-items: center;
  gap: ${t.space[8]};
  width: 100%;
  padding: ${t.space[4]} ${t.space[8]};
  border: none;
  border-radius: ${t.radius.md};
  background: transparent;
  color: ${t.color.text.primary};
  text-align: left;
  cursor: pointer;
  transition: background-color ${t.duration.fast};

  &:hover {
    background: ${t.color.background.hovered};
  }

  &[aria-pressed="true"] {
    background: ${t.color.background.selected};
  }
`;

interface AccessShapeWidgetProps {
  roles: Role[];
  bindings: Binding[];
  value: AccessShapeFilter | undefined;
  onChange: (next: AccessShapeFilter | undefined) => void;
}

const AccessShapeWidget: FC<AccessShapeWidgetProps> = ({ roles, bindings, value, onChange }) => (
  <Widget header="Shape">
    <Flex direction={FlexDirection.COLUMN} alignItems={AlignItems.STRETCH} gap={16}>
      {summarizeAccessShape(roles, bindings).map((section) => (
        <Flex
          key={section.label}
          direction={FlexDirection.COLUMN}
          alignItems={AlignItems.STRETCH}
          gap={4}
        >
          <Flex direction={FlexDirection.COLUMN} gap={8} padding={[0, 8, 4]}>
            <Text size={TextSize.CAPTION} weight={TextWeight.MEDIUM} variant={TextVariant.TERTIARY}>
              {section.label}
            </Text>
            <AccessShapeBar section={section} value={value} />
          </Flex>
          {section.rows.map((row) => (
            <AccessShapeRowButton
              key={row.filter}
              type="button"
              aria-pressed={value === row.filter}
              onClick={() => onChange(value === row.filter ? undefined : row.filter)}
            >
              <Square
                size={SquareSize.SMALL}
                color={ACCESS_SHAPE_FILTER_TO_COLOR_MAP[row.filter]}
              />
              <FlexItem grow={1} minWidth={0}>
                <Text size={TextSize.BODY_SM} lineClamp={1}>
                  {row.label}
                </Text>
              </FlexItem>
              <Text size={TextSize.BODY_SM} isTabular>
                {formatNumber(row.count)}
              </Text>
            </AccessShapeRowButton>
          ))}
        </Flex>
      ))}
    </Flex>
  </Widget>
);

export default AccessShapeWidget;
