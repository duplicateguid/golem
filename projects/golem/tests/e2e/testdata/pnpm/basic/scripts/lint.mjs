// Stand-in lint step: a dependency-free script that "passes". The pnpm builder
// only cares that `pnpm run lint` exits 0; the real registry-backed eslint is
// deliberately avoided to keep the e2e fixture hermetic.
process.exit(0);
