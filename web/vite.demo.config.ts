import react from "@vitejs/plugin-react";
import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { defineConfig } from "vite";

const here = (path: string) => fileURLToPath(new URL(path, import.meta.url));

// The demo on the website: the same web UI with a pretend server in the
// browser (src/demo). It is never part of the server's own files (dist).
export default defineConfig({
  root: here("demo"),
  // The website is served from a folder, so every address is relative.
  base: "./",
  publicDir: here("public"),
  plugins: [react()],
  define: {
    "import.meta.env.VITE_RELEASE": JSON.stringify(JSON.parse(readFileSync(here("../.github/release-please/manifest.stable.json"), "utf8"))["."]),
  },
  build: {
    outDir: here("dist-demo"),
    emptyOutDir: true,
    rollupOptions: { input: [here("demo/index.html"), here("demo/app.html")] },
  },
  server: { fs: { allow: [here(".."),] } },
});
