import react from "@vitejs/plugin-react";
import { defineConfig, type Plugin } from "vite";
import { mock } from "./mock/server.mjs";
import { noticesPlugin } from "./tools/notices.mjs";

// `npm run dev` talks to the pretended program: no Go needed.
const pretend: Plugin = { name: "mock", configureServer: (s) => void s.middlewares.use(mock) };

export default defineConfig({
  plugins: [react(), noticesPlugin() as Plugin, pretend],
  // the policy of the server refuses data: addresses, so nothing is inlined
  build: { outDir: "dist", emptyOutDir: true, assetsInlineLimit: 0, modulePreload: { polyfill: false }, chunkSizeWarningLimit: 600 },
  server: { host: "127.0.0.1" },
});
