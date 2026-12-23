from typing import Optional

from .types import Charge

class Client:
    """Client talks to the Acme API."""

    timeout: int
    def __init__(self, api_key: str, timeout: int = ...) -> None: ...
    def charge(self, amount: int, currency: str = ..., *, capture: bool = ...) -> Charge:
        """Create a charge and capture it unless capture is False."""
        ...
    def refund(
        self,
        charge_id: str,
        amount: Optional[int] = ...,  # all of it when omitted
    ) -> Charge: ...
    def _sign(self, payload: bytes) -> str: ...
