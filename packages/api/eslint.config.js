import baseConfig from "@mobius/eslint-config/base";
import { defineConfig, globalIgnores } from "eslint/config";

export default defineConfig([
  globalIgnores(["dist", "src/generated.ts"]),
  ...baseConfig,
]);
