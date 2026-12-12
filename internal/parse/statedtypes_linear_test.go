package parse

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

// The stated-type fixtures: each declares locals by every form its language's
// rule reads (a typed parameter, a typed local, a construction), with a name of
// two types, a name declared after the call, a name declared in another method,
// and (GDScript) a script-level field.
var statedTypeFixtures = map[string]string{
	"src/shop/cart.cr": `module Shop
  class Cart
    def total(other : Money, y : Int32)
      x : Fmt = Fmt.new
      x.pad(3)
      other.plus(1)
      z = Shop::Item.new
      z.price
      d = Money.new
      d = Order.new
      d.save
      late.save
      late = Order.new
      @iv = Order.new
      @iv.total
      w : Ledger
      w.post(1)
    end

    def other_method
      x.pad(4)
      w.post(2)
      q = Fmt.new; r = Ledger.new
      q.pad(5)
      r.post(6)
    end
  end
end
`,
	"scripts/player.gd": `class_name Player
extends Base

var hp: Health
@export var speed: Speed
var built := Builder.new()
var twice: Health
var twice = Other.new()

func _ready(other: Player, n: int):
	var w := Weapon.new()
	w.fire()
	hp.hurt(1)
	speed.go()
	built.make()
	twice.hit()
	other.helper(1)
	late.fire()
	var late = Weapon.new()
	var mixed: Health
	var mixed2 = Weapon.new()
	mixed.hurt(2)
	mixed2.fire()

func _process(delta):
	w.fire()
	hp.hurt(3)
	var k: Kit = Kit.new()
	k.open()
`,
	"src/shop/cart.d": `module shop.cart;
import shop.money;

class Cart {
    this(Money seed) {
        seed.check();
    }
    int total(Money m, Ledger[] ls) {
        Cart c = make();
        c.again();
        auto a = new Audit();
        a.log();
        m.plus(1);
        ls.length();
        late.go();
        Cart late;
        Fmt both;
        Ledger both;
        both.run();
        return new Cart(1).pub();
    }
    void other() {
        c.again();
        auto b = new Bill(), e = new Bill();
        b.pay();
    }
}
`,
}

// TestStatedTypesSameResults holds the receivers of every fixture to what the
// per-identifier implementation produced (golden, captured before the rewrite).
func TestStatedTypesSameResults(t *testing.T) {
	for _, path := range []string{"src/shop/cart.cr", "scripts/player.gd", "src/shop/cart.d"} {
		t.Run(path, func(t *testing.T) {
			res := parse(t, path, statedTypeFixtures[path])
			got := refRows(res)
			want := statedTypeGolden[path]
			if strings.Join(got, "\n") != strings.Join(want, "\n") {
				t.Errorf("receivers of %s changed\ngot:\n\t%s\nwant:\n\t%s", path,
					strings.Join(got, "\n\t"), strings.Join(want, "\n\t"))
			}
		})
	}
}

// TestStatedTypesLinear: a 2 MiB method with 200k distinct receivers. Reading
// one regexp per receiver over the whole method is quadratic; one pass per scope
// keeps applyStatedTypes well under a second.
func TestStatedTypesLinear(t *testing.T) {
	if testing.Short() {
		t.Skip("parses a 2 MiB file")
	}
	if raceEnabled {
		t.Skip("wall-clock sensitive: under the race detector the 2 MiB parse runs past the parse allowance and the 1s bound means nothing; CI runs this test without -race")
	}
	var b strings.Builder
	b.WriteString("def big(seed : Money)\n")
	for i := 0; b.Len() < 2<<20 && i < 200_000; i++ {
		fmt.Fprintf(&b, "v%d.f\n", i)
	}
	b.WriteString("end\n")
	src := []byte(b.String())

	p := parserFor(t, "big.cr").(*genericParser)
	by, tree, _, err := p.parseTree(context.Background(), src)
	if err != nil || tree == nil {
		t.Fatalf("parse: %v", err)
	}
	tags, _, err := by.tagTree(tree, src)
	if err != nil {
		t.Fatalf("tags: %v", err)
	}
	shapes := by.analyzeShapes(tree, src, tags)
	if shapes == nil {
		t.Fatalf("no shapes for the fixture (%d tags)", len(tags))
	}
	receivers := 0
	for _, s := range shapes.calls {
		if s.receiver != "" {
			receivers++
		}
	}
	if receivers < 100_000 {
		t.Fatalf("fixture has %d receivers, want a large method", receivers)
	}
	start := time.Now()
	by.applyStatedTypes(context.Background(), tree, src, tags, shapes)
	if d := time.Since(start); d > time.Second {
		t.Errorf("applyStatedTypes over %d receivers took %v, want under 1s", receivers, d)
	}
}

// statedTypeGolden is the output of the per-identifier implementation on the fixtures above.
var statedTypeGolden = map[string][]string{
	"src/shop/cart.cr": {
		"reference.call new recv=Fmt/name args=?",
		"reference.call new recv=Fmt/name args=?",
		"reference.call new recv=Ledger/name args=?",
		"reference.call new recv=Money/name args=?",
		"reference.call new recv=Order/name args=?",
		"reference.call new recv=Order/name args=?",
		"reference.call new recv=Order/name args=?",
		"reference.call new recv=Shop::Item/scope args=?",
		"reference.call pad recv=Fmt/type args=?",
		"reference.call pad recv=Fmt/type args=?",
		"reference.call pad recv=x/name args=?",
		"reference.call plus recv=Money/type args=?",
		"reference.call post recv=Ledger/type args=?",
		"reference.call post recv=Ledger/type args=?",
		"reference.call post recv=w/name args=?",
		"reference.call price recv=Shop::Item/type args=?",
		"reference.call save recv=d/name args=?",
		"reference.call save recv=late/name args=?",
		"reference.call total recv=@iv/name args=?",
	},
	"scripts/player.gd": {
		"reference.call fire recv=Weapon/type args=?",
		"reference.call fire recv=Weapon/type args=?",
		"reference.call fire recv=late/name args=?",
		"reference.call fire recv=w/name args=?",
		"reference.call go recv=Speed/type args=?",
		"reference.call helper recv=Player/type args=?",
		"reference.call hit recv=twice/name args=?",
		"reference.call hurt recv=Health/type args=?",
		"reference.call hurt recv=Health/type args=?",
		"reference.call hurt recv=Health/type args=?",
		"reference.call make recv=Builder/type args=?",
		"reference.call new recv=Builder/name args=?",
		"reference.call new recv=Kit/name args=?",
		"reference.call new recv=Other/name args=?",
		"reference.call new recv=Weapon/name args=?",
		"reference.call new recv=Weapon/name args=?",
		"reference.call new recv=Weapon/name args=?",
		"reference.call open recv=Kit/type args=?",
	},
	"src/shop/cart.d": {
		"reference.call again recv=Cart/type args=?",
		"reference.call again recv=c/name args=?",
		"reference.call check recv=Money/type args=?",
		"reference.call go recv=late/name args=?",
		"reference.call length recv=Ledger/type args=?",
		"reference.call log recv=Audit/type args=?",
		"reference.call make recv=/bare args=?",
		"reference.call pay recv=Bill/type args=?",
		"reference.call plus recv=Money/type args=?",
		"reference.call pub recv=Cart/type args=?",
		"reference.call run recv=both/name args=?",
		"reference.call.new Audit recv=?/expr args=?",
		"reference.call.new Bill recv=?/expr args=?",
		"reference.call.new Bill recv=?/expr args=?",
		"reference.call.new Cart recv=?/expr args=?",
	},
}

// TestStatedTypesAdversarialScope: few receivers, far under statedReceiverCap,
// in a scope whose text is one long word after a byte the guard refuses ('.',
// '@', '!', or no newline for a field). A refused match must skip the whole run,
// not one byte, or each retry re-reads the rest of the word.
func TestStatedTypesAdversarialScope(t *testing.T) {
	if raceEnabled {
		t.Skip("wall-clock sensitive: the race detector slows the 1 MiB scans 10-20x past the 1s bound; CI runs this test without -race")
	}
	word := strings.Repeat("a", 1<<20)

	t.Run("crystal method_def", func(t *testing.T) {
		src := []byte("def m(seed : Money)\n  o." + word + " : T\n  @" + word + " = T.new\n  seed.f\nend\n")
		p := parserFor(t, "big.cr").(*genericParser)
		by, tree, _, err := p.parseTree(context.Background(), src)
		if err != nil || tree == nil {
			t.Fatalf("parse: %v", err)
		}
		tags, _, err := by.tagTree(tree, src)
		if err != nil {
			t.Fatalf("tags: %v", err)
		}
		shapes := by.analyzeShapes(tree, src, tags)
		start := time.Now()
		by.applyStatedTypes(context.Background(), tree, src, tags, shapes)
		if d := time.Since(start); d > time.Second {
			t.Errorf("applyStatedTypes over a 1 MiB identifier took %v, want under 1s", d)
		}
	})

	cases := []struct {
		name     string
		patterns []statedPattern
		text     string
	}{
		{"crystal dot", statedTypes["crystal"].patterns, "o." + word + " : T\n"},
		{"crystal at", statedTypes["crystal"].patterns, "@" + word + " = T.new\n"},
		{"gdscript dot", statedTypes["gdscript"].patterns, "o." + word + ": T\n"},
		{"d bang", statedTypes["d"].patterns, "x!T" + word + " y;\n"},
		{"gdscript fields", statedTypes["gdscript"].fields, "x " + strings.Repeat("@a(", 1<<18) + " var v: T\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			start := time.Now()
			statedDecls(context.Background(), c.text, 0, c.patterns)
			if d := time.Since(start); d > time.Second {
				t.Errorf("statedDecls over %d bytes took %v, want under 1s", len(c.text), d)
			}
		})
	}
}

// TestStatedDeclsHonoursContext: a cancelled parse stops the scope scan.
func TestStatedDeclsHonoursContext(t *testing.T) {
	text := strings.Repeat("x : T\n", 5_000)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if got := statedDecls(ctx, text, 0, statedTypes["crystal"].patterns); len(got["x"]) >= 5_000 {
		t.Errorf("statedDecls read %d declarations under a cancelled context", len(got["x"]))
	}
	if got := statedDecls(context.Background(), text, 0, statedTypes["crystal"].patterns); len(got["x"]) != 5_000 {
		t.Errorf("statedDecls read %d declarations, want 5000", len(got["x"]))
	}
}
