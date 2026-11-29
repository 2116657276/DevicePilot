import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";

export default defineConfig({
  plugins: [react()],
  server: {
    host: "127.0.0.1",
    port: 18100,
    strictPort: true,
    proxy: {
      "/api": {
        target: "http://127.0.0.1:18080",
        rewrite: (path) => path.replace(/^\/api/, ""),
      },
    },
  },
  preview: {
    host: "127.0.0.1",
    port: 18100,
    strictPort: true,
  },
  build: {
    manifest: true,
    rollupOptions: {
      output: {
        manualChunks(id) {
          if (!id.includes("node_modules")) {
            return undefined;
          }
          if (id.includes("/react") || id.includes("/@tanstack/")) {
            return "vendor-react";
          }
          return undefined;
        },
      },
    },
  },
});
