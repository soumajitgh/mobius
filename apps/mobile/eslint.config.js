const { defineConfig } = require("eslint/config");
const expo = require("eslint-config-expo/flat");

module.exports = defineConfig([
  {
    ignores: [
      "coverage/**",
      ".expo/**",
      "dist/**",
      "drizzle/**",
      "src/core/api/generated.ts",
      "src/shared/ui/**",
    ],
  },
  expo,
]);
