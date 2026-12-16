// Minimal source module exercised by the coverage step. Kept dependency-free so
// the e2e fixture installs with an empty (but real) pnpm-lock.yaml and needs no
// registry access.
export function greet(name) {
  return `hello, ${name}`;
}

export function add(a, b) {
  return a + b;
}
