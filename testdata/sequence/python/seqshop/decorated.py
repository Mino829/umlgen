import functools

from .models import Order


def traced(fn):
    @functools.wraps(fn)
    def wrapper(*args, **kwargs):
        return fn(*args, **kwargs)

    return wrapper


@traced
def audited(order: Order) -> None:
    print(order)


class Ledger:
    @staticmethod
    def open() -> "Ledger":
        return Ledger()

    @classmethod
    def create(cls) -> "Ledger":
        return cls()

    @property
    def balance(self) -> int:
        return self.recompute()

    @balance.setter
    def balance(self, value: int) -> None:
        self.recompute()

    def recompute(self) -> int:
        return 0


def use_ledger(order: Order) -> None:
    audited(order)
    ledger = Ledger.open()
    created = Ledger.create()
    fresh = Ledger()
    print(fresh.balance)
    fresh.balance = 5
    order.total = 3
