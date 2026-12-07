from __future__ import annotations

from dataclasses import dataclass
from typing import final


@dataclass
class Line:
    sku: str
    price: int


class Order:
    def __init__(self, lines: list[Line], priority: int) -> None:
        self.lines = lines
        self.priority = priority

    @property
    def total(self) -> int:
        return self.compute_total()

    @total.setter
    def total(self, value: int) -> None:
        self.audit(value)

    def compute_total(self) -> int:
        return sum(line.price for line in self.lines)

    def audit(self, value: int) -> None:
        print(value)


@final
class Receipt:
    def __init__(self, order: Order) -> None:
        self.order = order

    def stamp(self) -> str:
        return self.describe()

    def describe(self) -> str:
        return "receipt"
