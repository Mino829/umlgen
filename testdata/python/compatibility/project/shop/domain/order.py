from __future__ import annotations

from dataclasses import dataclass, field
from enum import Enum
from typing import ClassVar, Optional

from .customer import Customer


class Status(Enum):
    NEW = "new"
    PAID = "paid"
    SHIPPED = "shipped"


@dataclass
class Item:
    sku: str
    quantity: int = 1


@dataclass
class Order:
    id: int
    customer: Optional[Customer]
    items: list[Item] = field(default_factory=list)
    status: Status = Status.NEW
    created: ClassVar[int] = 0

    @dataclass
    class Line:
        item: "Item"
        price: int

    def lines(self) -> list[Order.Line]:
        return []

    def _recalculate(self) -> None:
        self.__total = sum(line.price for line in self.lines())
