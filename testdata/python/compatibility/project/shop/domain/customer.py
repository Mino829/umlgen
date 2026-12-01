from dataclasses import dataclass


@dataclass(frozen=True)
class Customer:
    name: str
    email: str | None = None

    @property
    def display_name(self) -> str:
        return self.name.title()
