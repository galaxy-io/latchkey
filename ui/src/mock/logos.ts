import { createElement, type FC } from "react";
import { renderToStaticMarkup } from "react-dom/server";

import GalaxyAlchemyWordmark from "@galaxy-io/dls/brand/GalaxyAlchemyWordmark";
import GalaxyFilamentWordmark from "@galaxy-io/dls/brand/GalaxyFilamentWordmark";

const MOCK_LOGO_RENDER_HEIGHT = 32;
const MOCK_LOGO_INK = "gray";
const SVG_NAMESPACE = "http://www.w3.org/2000/svg";

type MockWordmark = FC<{ size?: number; ariaLabel?: string }>;

const createMockLogoUrl = (Wordmark: MockWordmark) => {
  const svg = renderToStaticMarkup(
    createElement(Wordmark, { size: MOCK_LOGO_RENDER_HEIGHT, ariaLabel: "" }),
  )
    .replace("<svg", `<svg xmlns="${SVG_NAMESPACE}"`)
    .replace(/currentColor/g, MOCK_LOGO_INK);
  return `data:image/svg+xml;base64,${btoa(svg)}`;
};

export const MOCK_ALCHEMY_LOGO_URL = createMockLogoUrl(GalaxyAlchemyWordmark);
export const MOCK_FILAMENT_LOGO_URL = createMockLogoUrl(GalaxyFilamentWordmark);
