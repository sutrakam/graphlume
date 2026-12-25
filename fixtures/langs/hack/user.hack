namespace App\Models;

use namespace HH\Lib\Vec;

newtype UserId = int;
type Point = shape('x' => int, 'y' => int);

const int MAX_USERS = 100;
const int LOW = 1, HIGH = 9;

enum Color: string {
  RED = 'r';
  BLUE = 'b';
}

enum class Flag: int {
  int ON = 1;
}

interface IThing {
  public function go(): void;
}

trait Greets {
  const string GREETING = 'hello';
  public function greet(): string {
    return helper();
  }
}

abstract class Base {
  abstract const type TKey;
  const type TValue = string;
  public int $count = 0;
}

final class User extends Base implements IThing {
  use Greets;
  const int MAX = 3;

  public function __construct(private string $name) {}
  public function go(): void {}
  private async function loadAsync(): Awaitable<string> {
    return 'trait Fake {}';
  }
}

// trait Commented {}
function helper(): string {
  return 'x';
}
