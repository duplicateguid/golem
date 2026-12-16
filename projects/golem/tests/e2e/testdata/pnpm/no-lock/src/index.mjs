// Minimal source module exercised by the coverage step. Kept dependency-free so
// the unfrozen install (--no-frozen-lockfile path) needs no registry access.
// This fixture deliberately ships no pnpm-lock.yaml so the default frozen build
// can exercise the missing-lockfile pre-flight error.
export function greet(name) {
  return `hello, ${name}`;
}

export function add(a, b) {
  return a + b;
}
