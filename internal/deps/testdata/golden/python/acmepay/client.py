class Client:
    def __init__(self, api_key, timeout=30):
        self._key = api_key

    def charge(self, amount, currency="usd", capture=True):
        return {"amount": amount}
