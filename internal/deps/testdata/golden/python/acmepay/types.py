from dataclasses import dataclass


@dataclass
class Charge:
    """One payment."""

    id: str
    amount: int
    captured: bool = False


class _Wire:
    pass
