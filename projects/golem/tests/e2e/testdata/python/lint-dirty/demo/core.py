"""Core logic for the demo package.

This fixture is intentionally lint-dirty: it imports a module it never uses,
which trips ruff's F401 (and pylint's W0611) so the e2e lint gate can assert
that a real violation fails the build. The test suite still passes, so a build
run with --skip-lint succeeds and isolates the failure to the lint step.
"""

import os


def greet(name: str) -> str:
    """Return a friendly greeting for the given name."""
    return f"Hello, {name}!"
