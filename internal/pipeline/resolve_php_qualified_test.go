package pipeline

import (
	"testing"

	"github.com/sutrakam/graphlume/pkg/model"
)

// TestPHPQualifiedClassNames: a class written with its namespace —
// `new Http\Request()`, `Http\Utils::modify()`, `\Shop\Legacy\Request::make()`
// — is the class of that namespace, read the way PHP reads it: through the
// file's `use` declarations, its own namespace, or from the root. Two classes
// named Request, in two namespaces, are the decoys: each call reaches the one
// its namespace names and never the other.
func TestPHPQualifiedClassNames(t *testing.T) {
	got := langEdges(t, map[string]string{
		"composer.json": `{"autoload":{"psr-4":{"Shop\\":"src/"}}}`,
		"src/Http/Request.php": `<?php
namespace Shop\Http;

class Request
{
    public function send(): void {}
    public static function make(): void {}
}
`,
		"src/Http/Utils.php": `<?php
namespace Shop\Http;

final class Utils
{
    public static function modify($r): void {}
}
`,
		"src/Legacy/Request.php": `<?php
namespace Shop\Legacy;

class Request
{
    public function send(): void {}
    public static function make(): void {}
}
`,
		"tests/HttpTest.php": `<?php
namespace Shop\Tests;

use Shop\Http;
use Shop\Legacy as Old;

class HttpTest
{
    public function testUsed(): void
    {
        $r = new Http\Request();
        $r->send();
        Http\Utils::modify($r);
        (new Http\Request())->send();
    }

    public function testRooted(): void
    {
        \Shop\Legacy\Request::make();
        $l = new \Shop\Legacy\Request();
        $l->send();
    }

    public function testAliased(): void
    {
        (new Old\Request())->send();
    }
}
`,
	})
	high := model.ConfidenceHigh
	wants := []want{
		{"tests/HttpTest.php:HttpTest.testUsed", "src/Http/Request.php:Request", high},
		{"tests/HttpTest.php:HttpTest.testUsed", "src/Http/Request.php:Request.send", high},
		{"tests/HttpTest.php:HttpTest.testUsed", "src/Http/Utils.php:Utils.modify", high},
		{"tests/HttpTest.php:HttpTest.testRooted", "src/Legacy/Request.php:Request", high},
		{"tests/HttpTest.php:HttpTest.testRooted", "src/Legacy/Request.php:Request.make", high},
		{"tests/HttpTest.php:HttpTest.testRooted", "src/Legacy/Request.php:Request.send", high},
		{"tests/HttpTest.php:HttpTest.testAliased", "src/Legacy/Request.php:Request", high},
		{"tests/HttpTest.php:HttpTest.testAliased", "src/Legacy/Request.php:Request.send", high},
	}
	forbid := []want{
		{Src: "tests/HttpTest.php:HttpTest.testUsed", Dst: "src/Legacy/Request.php:Request"},
		{Src: "tests/HttpTest.php:HttpTest.testUsed", Dst: "src/Legacy/Request.php:Request.send"},
		{Src: "tests/HttpTest.php:HttpTest.testRooted", Dst: "src/Http/Request.php:Request"},
		{Src: "tests/HttpTest.php:HttpTest.testRooted", Dst: "src/Http/Request.php:Request.send"},
		{Src: "tests/HttpTest.php:HttpTest.testRooted", Dst: "src/Http/Request.php:Request.make"},
		{Src: "tests/HttpTest.php:HttpTest.testAliased", Dst: "src/Http/Request.php:Request"},
		{Src: "tests/HttpTest.php:HttpTest.testAliased", Dst: "src/Http/Request.php:Request.send"},
	}
	scoreEdges(t, got, wants, forbid, nil)
}

// TestPHPNamedReceiverInheritedMember: `$request->getHeaderLine()` on a
// variable the source does not type, named after a class that takes the
// method from a trait it uses. The name points at Request, Request declares no
// getHeaderLine, and the trait Request uses does: that one, at medium — the
// receiver is still only a name. Response's trait declares the same name and
// is never reached from a `$request`.
func TestPHPNamedReceiverInheritedMember(t *testing.T) {
	got := langEdges(t, map[string]string{
		"composer.json": `{"autoload":{"psr-4":{"Shop\\":"src/"}}}`,
		"src/RequestTrait.php": `<?php
namespace Shop;

trait RequestTrait
{
    public function getHeaderLine(string $n): string { return $n; }
}
`,
		"src/ResponseTrait.php": `<?php
namespace Shop;

trait ResponseTrait
{
    public function getHeaderLine(string $n): string { return $n; }
}
`,
		"src/Request.php": `<?php
namespace Shop;

class Request
{
    use RequestTrait;
}
`,
		"src/Response.php": `<?php
namespace Shop;

class Response
{
    use ResponseTrait;
}
`,
		"src/Parser.php": `<?php
namespace Shop;

final class Parser
{
    public static function parse(string $s) { return new Request(); }
}
`,
		"tests/ParserTest.php": `<?php
namespace Shop\Tests;

use Shop\Parser;

class ParserTest
{
    public function testParse(): void
    {
        $request = Parser::parse('x');
        $request->getHeaderLine('Host');
        $thing = Parser::parse('y');
        $thing->getHeaderLine('Host');
    }
}
`,
	})
	medium := model.ConfidenceMedium
	wants := []want{
		{"tests/ParserTest.php:ParserTest.testParse", "src/Parser.php:Parser.parse", model.ConfidenceHigh},
		{"tests/ParserTest.php:ParserTest.testParse", "src/RequestTrait.php:RequestTrait.getHeaderLine", medium},
	}
	forbid := []want{
		{Src: "tests/ParserTest.php:ParserTest.testParse", Dst: "src/ResponseTrait.php:ResponseTrait.getHeaderLine"},
	}
	ceilings := []want{
		{"tests/ParserTest.php:ParserTest.testParse", "src/RequestTrait.php:RequestTrait.getHeaderLine", medium},
	}
	scoreEdges(t, got, wants, forbid, []want{
		{"src/Parser.php:Parser.parse", "src/Request.php:Request", model.ConfidenceHigh},
		{"src/Request.php:Request", "src/RequestTrait.php:RequestTrait", model.ConfidenceLow},
		{"src/Response.php:Response", "src/ResponseTrait.php:ResponseTrait", model.ConfidenceLow},
	})
	capped(t, got, ceilings)
}

// TestPHPNewSelf: `$uri = new self(); $uri->applyParts()` is a call on the
// class the method is written in, and `new self()` builds that class. Another
// class declaring applyParts is not reached.
func TestPHPNewSelf(t *testing.T) {
	got := langEdges(t, map[string]string{
		"src/Uri.php": `<?php
namespace Shop;

final class Uri
{
    public static function fromParts(array $parts): Uri
    {
        $uri = new self();
        $uri->applyParts($parts);
        $other = new static();
        $other->applyParts($parts);
        return $uri;
    }

    private function applyParts(array $parts): void {}
}
`,
		"src/Other.php": `<?php
namespace Shop;

final class Other
{
    public function applyParts(array $parts): void {}
}
`,
	})
	high := model.ConfidenceHigh
	wants := []want{
		{"src/Uri.php:Uri.fromParts", "src/Uri.php:Uri", high},
		{"src/Uri.php:Uri.fromParts", "src/Uri.php:Uri.applyParts", high},
	}
	forbid := []want{
		{Src: "src/Uri.php:Uri.fromParts", Dst: "src/Other.php:Other.applyParts"},
	}
	scoreEdges(t, got, wants, forbid, nil)
}
