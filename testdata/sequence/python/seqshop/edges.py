def deco(cls):
    return cls


class Outer:
    # The decorator is the module function: Python evaluates it before
    # binding the nested class of the same name.
    @deco
    class deco:
        def run(self) -> None:
            pass

    def use_nested(self) -> None:
        Outer.deco().run()
