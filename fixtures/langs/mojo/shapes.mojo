from memory import UnsafePointer

alias MAX = 10
alias Size: Int = 4
comptime DEPTH = 3
var counter = 0


trait Shape:
    alias Unit: AnyType

    fn area(self) -> Float64: ...


@value
struct Point(Shape, Copyable):
    alias Unit = Float64
    var x: Int
    var y: Int

    fn __init__(out self, x: Int, y: Int):
        self.x = x
        self.y = y

    fn area(self) -> Float64:
        return helper(self.x)

    @staticmethod
    fn make() -> Self:
        return Self(0, 0)


struct Box[T: AnyType]:
    var item: T

    def get(self) -> T:
        return self.item


fn helper(x: Int) -> Float64:
    var local = 1.0
    return local


def main():
    # struct Fake:
    print("struct Fake2:")
