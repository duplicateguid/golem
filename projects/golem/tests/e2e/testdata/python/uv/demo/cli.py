"""Command-line entry point for the demo package."""

from demo.core import greet


def main() -> None:
    """Print a greeting for the world and exit."""
    print(greet("world"))


if __name__ == "__main__":
    main()
