import assert from "node:assert/strict";
import { readdirSync, readFileSync } from "node:fs";
import { posix as path } from "node:path";
import test from "node:test";
import ts from "typescript";

test("features expose public entry points and core and shared stay independent", () => {
  const root = new URL("../src/", import.meta.url);
  const violations = [];
  for (const file of readdirSync(root, { recursive: true })) {
    if (!/\.tsx?$/.test(file)) continue;
    const [layer, feature] = file.split("/");
    const source = readFileSync(new URL(file, root), "utf8");
    for (const { fileName } of ts.preProcessFile(source, true, true)
      .importedFiles) {
      const target = fileName.startsWith("@/")
        ? path.normalize(fileName.slice(2))
        : fileName.startsWith(".")
          ? path.join(path.dirname(file), fileName)
          : "";
      const [area, owner, internal] = target.split("/");
      if (
        (area === "app" && layer !== "app") ||
        (area === "features" &&
          (layer === "shared" ||
            layer === "core" ||
            (internal && (layer !== "features" || feature !== owner))))
      ) {
        violations.push(file + " imports " + fileName);
      }
    }
  }
  assert.deepEqual(violations, []);
});
