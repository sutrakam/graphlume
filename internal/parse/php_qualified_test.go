package parse

import "testing"

// A PHP class written with its namespace: `new Psr7\Request(..)`,
// `Psr7\Utils::modifyRequest(..)`, `\App\Query::build(..)`. The qualifier is
// kept as written, with its backslashes, for the resolver to read against the
// file's `use` declarations and namespace; before, the receiver was an
// expression and the class was lost. A function written with its namespace,
// `Http\helper(1)`, keeps the namespace as a path.
func TestPHPQualifiedReceivers(t *testing.T) {
	res := parse(t, "a.php", `<?php
namespace App\Tests;
use App\Http;
class A {
    public function run() {
        $r = new Http\Request('GET', 'http://x/?a=b');
        $r->send();
        $u = Http\Utils::modify($r, []);
        $q = \App\Http\Query::build([]);
        $n = new \App\Http\Response(200);
        $n->close();
        Http\helper(1);
    }
}
`)
	wantList(t, "receivers", refRows(res), []string{
		"reference.call build recv=\\App\\Http\\Query/scope args=1",
		"reference.call close recv=\\App\\Http\\Response/type args=0",
		"reference.call helper recv=Http/path args=1",
		"reference.call modify recv=Http\\Utils/scope args=2",
		"reference.call send recv=Http\\Request/type args=0",
		"reference.call.new Request recv=Http\\Request/scope args=?",
		"reference.call.new Response recv=\\App\\Http\\Response/scope args=?",
	})
}

// `(new Request('GET', '/'))->withHeader(..)` is a call on the Request just
// built. The parenthesis around the construction is not a Lisp's call
// parenthesis, and a string among its arguments does not hide its end.
func TestParenthesisedConstructionReceiver(t *testing.T) {
	res := parse(t, "a.php", `<?php
class A {
    public function run() {
        (new FnStream([]))->close();
        $r = (new Request('GET', 'http://x/?a=(b'))->withoutHeader('Host');
        (new Request("a\"b", ')'))->send();
    }
}
`)
	wantList(t, "receivers", refRows(res), []string{
		"reference.call close recv=FnStream/type args=0",
		"reference.call send recv=Request/type args=0",
		"reference.call withoutHeader recv=Request/type args=1",
		"reference.call.new FnStream recv=/bare args=?",
		"reference.call.new Request recv=/bare args=?",
		"reference.call.new Request recv=/bare args=?",
	})
	res = parse(t, "A.java", `class A {
    void run() {
        (new Bar("x)")).go();
    }
}
`)
	wantList(t, "receivers", refRows(res), []string{
		"reference.call go recv=Bar/type args=0",
		"reference.call.new Bar recv=/bare args=?",
	})
}

// A typed property states what `$this->body` holds: `private CachingStream
// $body;` makes `$this->body->tell()` a call on a CachingStream. A property
// with no type, or one whose type is a union, states nothing.
func TestPHPTypedPropertyReceivers(t *testing.T) {
	res := parse(t, "a.php", `<?php
class A {
    private CachingStream $body;
    protected ?Stream $s = null;
    private $loose;
    private Foo|Bar $either;
    public function run() {
        $this->body->tell();
        $this->s->read();
        $this->loose->go();
        $this->either->go();
    }
}
`)
	wantList(t, "receivers", refRows(res), []string{
		"reference.call go recv=this.either/path args=0",
		"reference.call go recv=this.loose/path args=0",
		"reference.call read recv=Stream/type args=0",
		"reference.call tell recv=CachingStream/type args=0",
		// A property's type is a use of the type (wiring_types_test.go).
		"reference.type Bar recv=/ args=?",
		"reference.type CachingStream recv=/ args=?",
		"reference.type Foo recv=/ args=?",
		"reference.type Stream recv=/ args=?",
	})
}
