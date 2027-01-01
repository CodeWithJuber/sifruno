import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";
import tailwindcss from "@tailwindcss/vite";
import { fileURLToPath, URL } from "node:url";

// Lightning CSS's Features.DirSelector (lightningcss/node/flags.js). Lowered
// for older browsers, :dir(rtl) becomes a list of languages with "ur" in it,
// which also matches Roman Urdu (ur-Latn), written left to right: arrows
// pointed back and switches lost their knob. Kept as it is, :dir() reads the
// real direction, and a browser without it still has Tailwind's [dir="rtl"].
const dirSelector = 4;

export default defineConfig({
  css: { lightningcss: { exclude: dirSelector } },
  plugins: [react(), tailwindcss()],
  resolve: { alias: { "@": fileURLToPath(new URL("./src", import.meta.url)) } },
  server: {
    host: "127.0.0.1",
    port: 5173,
    strictPort: true,
    proxy: { "/api": "http://127.0.0.1:8080" },
  },
  preview: { proxy: { "/api": "http://127.0.0.1:8080" } },
  build: {
    rolldownOptions: {
      output: {
        codeSplitting: {
          groups: [
            { name: "react-vendor", test: /node_modules[\\/](react|react-dom|scheduler)[\\/]/ },
            { name: "router-vendor", test: /node_modules[\\/]@tanstack[\\/]/ },
          ],
        },
      },
    },
  },
});
