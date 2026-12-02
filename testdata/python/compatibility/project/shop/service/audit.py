class Entry:
    def __init__(self, message: str) -> None:
        self.message = message


class AuditLog:
    entries: list["Entry"]

    def record(self, message):
        self.entries.append(Entry(message))
