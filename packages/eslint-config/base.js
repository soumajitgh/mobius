import js from "@eslint/js";
import globals from "globals";
import tseslint from "typescript-eslint";

/**
 * Shared ESLint flat config for TypeScript packages.
 * @type {import("eslint").Linter.Config[]}
 */
export const baseConfig = [
  {
    files: ["**/*.{ts,tsx}"],
    extends: [js.configs.recommended, tseslint.configs.recommended],
    languageOptions: {
      globals: {
        ...globals.browser,
        ...globals.es2023,
      },
    },
  },
];

export default baseConfig;
