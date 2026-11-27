"""Acme payments."""
from .client import Client

__version__ = "3.1.0"
DEFAULT_TIMEOUT = 30


def configure(api_key: str, *, timeout: int = DEFAULT_TIMEOUT) -> None:
    """Set the module-wide API key.

    Calls made afterwards use it.
    """
    global _KEY
    _KEY = api_key


def _private() -> None:
    pass
