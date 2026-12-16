// Stand-in build step: writes a build artifact under the project's artifacts/
// directory, which the pnpm builder copies back to the repo-level artifact dir
// (artifacts/projects/<name>/). Dependency-free so the fixture needs no install.
import { mkdirSync, writeFileSync } from "node:fs";

mkdirSync("artifacts", { recursive: true });
writeFileSync("artifacts/build.txt", "pnpm e2e build ok\n");
console.log("build complete");
