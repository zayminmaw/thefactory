/// <reference types="vitest/config" />
import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";
import tailwindcss from "@tailwindcss/vite";

// The Go server listens on 7777 and serves web/dist with an SPA fallback.
// In dev, Vite proxies the whole API, including the SSE stream (/api/stream)
// and the sign-in terminal WebSocket (/api/terminal).
export default defineConfig({
  plugins: [react(), tailwindcss()],
  server: {
    port: 5173,
    proxy: {
      "/api": { target: "http://localhost:7777", ws: true },
    },
  },
  // Main chunk is ~600 kB (react-markdown, dnd-kit, query, router); xterm is split into the Agents chunk.
  build: { outDir: "dist", emptyOutDir: true, sourcemap: true, chunkSizeWarningLimit: 800 },
  test: { environment: "node", include: ["src/**/*.test.ts"] },
});
