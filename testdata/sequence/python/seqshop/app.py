from seqshop import Checkout
from seqshop.repository import MemoryRepository


def main() -> None:
    checkout = Checkout(MemoryRepository())
    checkout.cleanup()
