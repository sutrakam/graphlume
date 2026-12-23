class Scheme:
    def __init__(self, name: str):
        self.name = name

    async def __call__(self, request) -> str:
        return request.headers.get(self.name, "")


class BearerScheme(Scheme):
    pass


class HeaderScheme(Scheme):
    async def __call__(self, request) -> str:
        return request.headers["x-key"]
