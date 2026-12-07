from .models import Order


def subtotal(order: Order) -> int:
    return order.compute_total()


def discount(amount: int) -> int:
    if amount > 100:
        return rate(amount)
    return 0


def rate(amount: int) -> int:
    return amount // 10
