// Lint step that deliberately fails (non-zero exit) to exercise the pnpm
// builder's lint gate. --skip-lint / --skip-validation must bypass it.
console.error("lint error: simulated violation");
process.exit(1);
