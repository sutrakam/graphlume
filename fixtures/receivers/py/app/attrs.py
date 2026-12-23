# What an instance attribute holds, read from the class's own assignments.


class Socket:
    def send(self, data):  # def Socket.send
        pass

    def shut(self):  # def Socket.shut
        pass


class Tube:
    def send(self, data):  # def Tube.send
        pass


def open_socket() -> Socket:  # def attrs.open_socket
    return Socket()


class Station:
    tube: Tube

    def __init__(self, given: Socket):
        self.built = Socket()
        self.made = self._make()
        self.opened = open_socket()
        self.given = given
        local = Socket()
        self.kept = local
        self.mixed = Socket()
        self.tube = Tube()

    def _make(self) -> Socket:  # def Station._make
        return Socket()

    def run(self):
        self.built.send(1)  # call send -> Socket.send high
        self.made.send(2)  # call send -> Socket.send high
        self.opened.shut()  # call shut -> Socket.shut high
        self.given.send(3)  # call send -> Socket.send high
        self.kept.send(4)  # call send -> Socket.send high
        self.tube.send(5)  # call send -> Tube.send high
        self.mixed.send(6)  # call send -> none

    def swap(self):
        # A second assignment of another class: the attribute holds either.
        self.mixed = Tube()


class Relay(Station):
    def relay(self):
        self.built.send(7)  # call send -> Socket.send high
