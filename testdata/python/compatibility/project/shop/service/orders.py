import logging

from ..domain import order as orders
from ..ports import Notifier, Repository
from .audit import AuditLog


class EmailNotifier(Notifier):
    def notify(self, order: orders.Order, message: str) -> bool:
        logging.info("%s: %s", order.id, message)
        return True


class OrderService:
    default_limit = 10

    def __init__(self, repository: Repository, notifier: Notifier | None = None) -> None:
        self.repository = repository
        self._notifier = notifier or EmailNotifier()
        self.audit = AuditLog()

    @staticmethod
    def create(repository: Repository) -> "OrderService":
        return OrderService(repository)

    @classmethod
    def describe(cls) -> str:
        return cls.__name__

    def pay(self, order_id: int) -> orders.Order | None:
        order = self.repository.find(order_id)
        if order is not None:
            order.status = orders.Status.PAID
            self.repository.save(order)
            self.audit.record("paid")
        return order
