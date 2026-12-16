// Stand-in test+coverage step: emits a real lcov report at coverage/lcov.info
// with a project-relative SF: path (src/index.mjs). The pnpm builder stages this
// to artifacts/projects/<name>/test-results/lcov.info and rewrites the SF: path
// to be repo-root relative (projects/<name>/src/index.mjs). Dependency-free so
// the fixture avoids pulling vitest and a registry-backed toolchain.
import { mkdirSync, writeFileSync } from "node:fs";
import { greet, add } from "../src/index.mjs";

// Exercise the source so the coverage numbers below are truthful.
if (greet("e2e") !== "hello, e2e") {
  console.error("greet assertion failed");
  process.exit(1);
}
if (add(2, 3) !== 5) {
  console.error("add assertion failed");
  process.exit(1);
}

const lcov = [
  "TN:",
  "SF:src/index.mjs",
  "DA:1,1",
  "DA:2,1",
  "DA:3,1",
  "LF:3",
  "LH:3",
  "end_of_record",
  "",
].join("\n");

mkdirSync("coverage", { recursive: true });
writeFileSync("coverage/lcov.info", lcov);
console.log("1 passed");
