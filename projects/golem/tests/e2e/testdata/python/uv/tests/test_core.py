"""Tests for :mod:`demo.core`."""

import pytest

from demo.core import greet


def test_greet() -> None:
    """greet should produce a friendly, name-specific message."""
    assert greet("golem") == "Hello, golem!"


@pytest.mark.smoke
def test_greet_smoke() -> None:
    """A smoke-marked test selected by `--pytest-marker smoke`."""
    assert greet("smoke") == "Hello, smoke!"
