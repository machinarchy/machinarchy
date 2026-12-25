import react from "@vitejs/plugin-react";
import { defineConfig } from "vitest/config";

// The Go server the dev server proxies to.
const api = process.env.MACHINARCHY_DEV_API ?? "http://localhost:8080";

export default defineConfig({
  plugins: [react()],
  build: {
    outDir: "dist",
    emptyOutDir: true,
    // Nothing is inlined as data: the server's policy allows 'self' only.
    assetsInlineLimit: 0,
    modulePreload: { polyfill: false },
  },
  server: {
    // Host is left as the browser sent it, so the server's same-origin check
    // sees the page's own origin.
    proxy: { "/api": { target: api, changeOrigin: false }, "/healthz": { target: api, changeOrigin: false } },
    fs: { allow: [".", "../docs/brand", "../internal/cli/commands/shared/caution.json"] },
  },
  test: {
    environment: "jsdom",
    setupFiles: ["./src/test/setup.ts"],
    css: false,
  },
});
