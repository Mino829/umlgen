import importlib
from typing import Any, Optional

from .models import Order
from .repository import Repository, Store


def helper() -> None:
    print("helper")


if Order:

    def maybe() -> None:
        print("maybe")


def dynamic(order: Order, repo: Repository, anything: Any, maybe_order: Optional[Order], store: Store) -> None:
    getattr(order, "audit")(1)
    importlib.import_module("seqshop.pricing")
    anything.save(order)
    maybe_order.audit(1)
    repo.save(order)
    store.refresh()
    order.audit(1)
    maybe()
    helper(*[])
