import asyncio

from .models import Order


async def fetch(order: Order) -> Order:
    await asyncio.sleep(0)
    return order


async def notify(order: Order) -> None:
    print(order)


async def sync(order: Order) -> None:
    fetched = await fetch(order)
    task = asyncio.create_task(notify(order))
    await asyncio.gather(fetch(order), notify(order))
    await task
    async with Session() as session:
        await fetch(order)


class Session:
    async def __aenter__(self) -> "Session":
        return self

    async def __aexit__(self, kind, error, trace) -> None:
        await notify(None)


def numbers(limit: int):
    for i in range(limit):
        yield i


def consume() -> None:
    for n in numbers(3):
        print(n)
