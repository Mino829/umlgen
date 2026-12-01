from abc import ABC, abstractmethod
from typing import Protocol, TYPE_CHECKING

if TYPE_CHECKING:
    from shop.domain.order import Order


class Repository(Protocol):
    def find(self, order_id: int) -> "Order | None": ...

    def save(self, order: "Order") -> None: ...


class Notifier(ABC):
    @abstractmethod
    def notify(self, order: "Order", message: str) -> bool:
        raise NotImplementedError
