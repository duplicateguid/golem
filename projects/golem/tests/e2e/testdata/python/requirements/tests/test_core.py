"""Tests for :mod:`demo.core`."""

from demo.core import greet


def test_greet() -> None:
    """greet should produce a friendly, name-specific message."""
    assert greet("golem") == "Hello, golem!"
