import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";

// During development run the Go server (`go run ./cmd/seekr --browser=false`)
// and `npm run dev`; API calls are proxied to it.
export default defineConfig({
  plugins: [react()],
  server: {
    proxy: { "/api": "http://127.0.0.1:8569" },
  },
  build: {
    outDir: "dist",
    emptyOutDir: true,
    chunkSizeWarningLimit: 1200,
  },
});
