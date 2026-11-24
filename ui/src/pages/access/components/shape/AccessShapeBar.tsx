import type { FC } from "react";

import { styled } from "@linaria/react";

import { t } from "@galaxy-io/dls/theme/tokens/t";

import {
  ACCESS_SHAPE_BAR_HEIGHT,
  ACCESS_SHAPE_DIMMED_OPACITY,
  ACCESS_SHAPE_FILTER_TO_COLOR_MAP,
  ACCESS_SHAPE_SEGMENT_GAP,
} from "@/pages/access/components/shape/constants";
import type { AccessShapeFilter, AccessShapeSection } from "@/pages/access/types";

const AccessShapeTrack = styled.div`
  display: flex;
  gap: ${ACCESS_SHAPE_SEGMENT_GAP}px;
  height: ${ACCESS_SHAPE_BAR_HEIGHT}px;
  border-radius: ${t.radius.pill};
  overflow: hidden;
  background: ${t.color.background.tertiary};
`;

const AccessShapeSegment = styled.span<{ $grow: number; $fill: string; $isDimmed: boolean }>`
  flex: ${({ $grow }) => $grow} 1 0;
  background: ${({ $fill }) => $fill};
  opacity: ${({ $isDimmed }) => ($isDimmed ? ACCESS_SHAPE_DIMMED_OPACITY : 1)};
  transition: opacity ${t.duration.fast};
`;

interface AccessShapeBarProps {
  section: AccessShapeSection;
  value: AccessShapeFilter | undefined;
}

const AccessShapeBar: FC<AccessShapeBarProps> = ({ section, value }) => {
  const isSectionFiltered = section.rows.some((row) => row.filter === value);

  return (
    <AccessShapeTrack
      role="img"
      aria-label={`${section.label} ${section.rows.map((row) => `${row.label} ${row.count}`).join(" ")}`}
    >
      {section.rows.map(
        (row) =>
          row.count > 0 && (
            <AccessShapeSegment
              key={row.filter}
              $grow={row.count}
              $fill={t.color.mark[ACCESS_SHAPE_FILTER_TO_COLOR_MAP[row.filter]]}
              $isDimmed={isSectionFiltered && row.filter !== value}
            />
          ),
      )}
    </AccessShapeTrack>
  );
};

export default AccessShapeBar;
