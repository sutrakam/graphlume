namespace java com.example.calc
include "shared.thrift"

// struct Fake {}
typedef i64 Timestamp
const i32 MAX_TERMS = 10
const map<string, i32> LIMITS = {"a": 1}

enum Operation {
  ADD = 1,
  SUBTRACT = 2,
  NEGATE
}

struct Work {
  1: required i32 left,
  2: optional Operation op = Operation.ADD;
}

union Value {
  1: i32 whole
  2: double part
}

exception InvalidOperation {
  1: string why
}

service Calculator extends shared.SharedService {
  void ping(),
  i32 calculate(1: i32 id, 2: Work w) throws (1: InvalidOperation e),
  oneway void reset()
}

service Extended extends Calculator {
  Value evaluate(1: string text)
}
