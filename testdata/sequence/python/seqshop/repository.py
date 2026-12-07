from abc import ABC, abstractmethod
from typing import Protocol

from .models import Order


class Repository(Protocol):
    def save(self, order: Order) -> None: ...


class MemoryRepository(Repository):
    def save(self, order: Order) -> None:
        print(order)


class SqlRepository(Repository):
    def save(self, order: Order) -> None:
        connect().execute(order)


class Connection:
    def execute(self, order: Order) -> None:
        print(order)


def connect() -> Connection:
    return Connection()


class Store(ABC):
    @abstractmethod
    def load(self) -> Order: ...

    def refresh(self) -> Order:
        return self.load()
