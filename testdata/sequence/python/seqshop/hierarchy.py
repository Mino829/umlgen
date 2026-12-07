from typing import final


class Base:
    def __init__(self) -> None:
        self.prepare()

    def prepare(self) -> None:
        print("base")

    def describe(self) -> str:
        return "base"


class Middle(Base):
    def describe(self) -> str:
        return super().describe()


@final
class Leaf(Middle):
    def __init__(self) -> None:
        super().__init__()

    def describe(self) -> str:
        return super().describe()


class Left(Base):
    def describe(self) -> str:
        return "left"


class Right(Base):
    def describe(self) -> str:
        return "right"


class Diamond(Left, Right):
    pass


def shapes() -> None:
    leaf = Leaf()
    leaf.describe()
    diamond = Diamond()
    diamond.describe()
    Base.describe(leaf)
    middle = Middle()
    middle.describe()
