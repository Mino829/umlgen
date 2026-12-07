from __future__ import annotations

from . import pricing
from .models import Order, Receipt
from .repository import Repository


def log(message: str) -> None:
    print(message)


def now() -> str:
    return "now"


class Checkout:
    def __init__(self, repo: Repository) -> None:
        self.repo = repo

    def place_order(self, order: Order, express: bool) -> int:
        def stamp() -> str:
            return now()

        amount = pricing.subtotal(order)
        rebate = pricing.discount(amount)
        if express and self.__check(order):
            self.__notify(order)
        elif order.priority > 1:
            self.__reject(order)
        else:
            log("standard")
        for line in order.lines:
            log(line.sku)
        self.repo.save(order)
        receipt = Receipt(order)
        receipt.stamp()
        log(stamp())
        return amount - rebate

    def __check(self, order: Order) -> bool:
        return order.priority >= 0

    def __notify(self, order: Order) -> None:
        log("notify")

    def __reject(self, order: Order) -> None:
        log("reject")

    def exceptional(self, order: Order) -> None:
        try:
            self.__notify(order)
        except ValueError as error:
            self.__reject(order)
        finally:
            log("done")
        self.cleanup()

    def cleanup(self) -> None:
        log("cleanup")

    def recur(self, depth: int) -> int:
        return countdown(depth)

    def regions(self, order: Order) -> None:
        match order.priority:
            case 0:
                log("zero")
            case _:
                log("other")
        while order.priority > 0:
            log("waiting")
            break
        else:
            log("never waited")
        names = [line.sku for line in order.lines if check(line.sku)]
        lazy = (now() for line in order.lines)
        value = log("a") if order.priority else now()
        handler = lambda: log("lambda")
        handler()


def check(sku: str) -> bool:
    return bool(sku)


def countdown(depth: int) -> int:
    if depth > 0:
        return countdown(depth - 1)
    return 0
