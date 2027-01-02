import path from "node:path";
import tailwindcss from "@tailwindcss/vite";
import { tanstackRouter } from "@tanstack/router-plugin/vite";
import react from "@vitejs/plugin-react";
import { defineConfig, loadEnv } from "vite";

// Every app reads the .env in the repository root. Only MOBIUS_WEB_* variables
// reach the browser bundle.
const envDir = path.resolve(import.meta.dirname, "../..");
const envPrefix = "MOBIUS_WEB_";

// https://vite.dev/config/
export default defineConfig(({ mode }) => {
  const env = loadEnv(mode, envDir, envPrefix);
  const proxyTarget =
    env.MOBIUS_WEB_API_PROXY_TARGET || "http://localhost:8080";

  return {
    envDir,
    envPrefix,
    // The API server serves release builds under this path (internal/webui).
    base: "/web/",
    plugins: [
      tanstackRouter({
        target: "react",
        autoCodeSplitting: true,
      }),
      react(),
      tailwindcss(),
    ],
    resolve: {
      alias: {
        "@": path.resolve(import.meta.dirname, "./src"),
      },
    },
    server: {
      port: 5173,
      strictPort: true,
      proxy: {
        "/api": {
          target: proxyTarget,
          changeOrigin: true,
          ws: true,
        },
        "/editor": {
          target: proxyTarget,
          changeOrigin: false,
          ws: true,
        },
      },
    },
  };
});
