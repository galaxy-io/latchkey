import path from "node:path";

import { tanstackRouter } from "@tanstack/router-plugin/vite";
import viteReact from "@vitejs/plugin-react";
import { defineConfig, type Plugin } from "vite";

import { GalaxyTheme } from "@galaxy-io/dls/theme/enums";
import { galaxyDls } from "@galaxy-io/dls/vite";

export const CLASS_PREFIX = "latchkey";
const API_PROXY_TARGET = process.env.API_PROXY_TARGET ?? "http://localhost:8080";
const API_SERVICE_PATHS = [
  "/latchkey.v1.AuthorizationService",
  "/latchkey.v1.DomainService",
  "/latchkey.v1.TenantService",
  "/latchkey.v1.RoleService",
  "/latchkey.v1.BindingService",
  "/latchkey.v1.GroupService",
  "/latchkey.v1.SubjectService",
  "/latchkey.v1.AuditService",
];

export const API_PROXY = Object.fromEntries(
  API_SERVICE_PATHS.map((servicePath) => [
    servicePath,
    { target: API_PROXY_TARGET, changeOrigin: true },
  ]),
);

const DEV_OIDC = {
  issuer:
    process.env.LATCHKEY_OIDC_ISSUER ??
    `http://localhost:${process.env.LATCHKEY_ISSUER_PORT ?? "8089"}/users`,
  clientId: process.env.LATCHKEY_UI_OIDC_CLIENT_ID ?? "latchkey-ui",
  tenantClaim: process.env.LATCHKEY_OIDC_TENANT_CLAIM ?? "tenant",
  subjectClaim: process.env.LATCHKEY_OIDC_SUBJECT_CLAIM ?? "sub",
  audience: process.env.LATCHKEY_OIDC_AUDIENCE ?? "latchkey",
};

const devRuntimeConfig = (): Plugin => ({
  name: "latchkey-dev-runtime-config",
  apply: "serve",
  transformIndexHtml: () => [
    {
      tag: "script",
      attrs: { type: "application/json", id: "latchkey-runtime-config" },
      children: JSON.stringify({ oidc: DEV_OIDC }),
      injectTo: "head-prepend",
    },
  ],
});

const VERIFY_MODE = "verify";
const VERIFY_CACHE_DIR = "node_modules/.vite-verify";

export default defineConfig(({ mode }) => ({
  cacheDir: mode === VERIFY_MODE ? VERIFY_CACHE_DIR : undefined,
  plugins: [
    tanstackRouter({
      target: "react",
      autoCodeSplitting: true,
      routesDirectory: "./src/host/routes",
      generatedRouteTree: "./src/host/routeTree.gen.ts",
    }),
    viteReact(),
    devRuntimeConfig(),
    galaxyDls({ prefix: CLASS_PREFIX, theme: GalaxyTheme.SYSTEM }),
  ],
  // Only the app's page: fixtures/host imports the built package, which a
  // dev checkout lacks, and a failed scan makes Vite reload mid sign-in.
  optimizeDeps: { entries: ["index.html"] },
  server: {
    port: 5175,
    strictPort: true,
    proxy: API_PROXY,
  },
  resolve: {
    alias: {
      "@": path.resolve(import.meta.dirname, "./src"),
    },
  },
  build: {
    outDir: "build",
    target: "esnext",
    rolldownOptions: {
      onwarn(warning, warn) {
        if (
          warning.code === "PURE_COMMENT_POSITION" ||
          warning.message?.includes("contains an annotation that Rollup cannot interpret")
        ) {
          return;
        }
        warn(warning);
      },
    },
  },
}));
