const fs = require("node:fs");
const path = require("node:path");
const { parseEnv } = require("node:util");
const { getDefaultConfig } = require("expo/metro-config");
const { withNativewind } = require("nativewind/metro");

// Every app reads the .env in the repository root. Expo inlines only
// EXPO_PUBLIC_* variables, so expose each MOBIUS_MOBILE_* variable, and nothing
// else, under that prefix. The process environment takes precedence.
function exposeMobileEnv() {
  const file = path.resolve(__dirname, "../../.env");
  const values = {
    ...(fs.existsSync(file) ? parseEnv(fs.readFileSync(file, "utf8")) : {}),
    ...process.env,
  };
  for (const [name, value] of Object.entries(values)) {
    if (name.startsWith("MOBIUS_MOBILE_")) {
      process.env[`EXPO_PUBLIC_${name}`] = value;
    }
  }
}

exposeMobileEnv();

const config = getDefaultConfig(__dirname);
config.resolver.sourceExts.push("sql");

module.exports = withNativewind(config, { inlineRem: 16 });
