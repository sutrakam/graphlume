module shop.constants;

enum MAX = 10;
enum int LIMIT = 5;
enum isBig(T) = T.sizeof > 4;
enum A1 = 1, B1 = 2;
enum { X1, X2 }
immutable int K = 1;
const double PI = 3;
static immutable NAME = "shop";
__gshared int counter;

struct S {
    enum Z = 3;
    const int c1 = 4;
    static immutable N = 5;
    auto f = 6;
}

void run() {
    enum L = 1;
    const x = 2;
    immutable int y = 3;
}
