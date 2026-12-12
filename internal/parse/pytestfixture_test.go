package parse

import (
	"sort"
	"testing"
)

// TestPytestFixtureParse: a Python function decorated as a pytest fixture is
// marked, and each parameter of a test function or a fixture is a reference of
// kind reference.fixture, except self and cls, a parameter with a default, a
// starred one, and a name `@pytest.mark.parametrize` supplies.
func TestPytestFixtureParse(t *testing.T) {
	res := parse(t, "tests/test_a.py", `import pytest
from pytest import fixture
import pytest_asyncio

@pytest.fixture
def db(): pass

@fixture(scope="session")
def client(db): pass

@pytest_asyncio.fixture
async def aio(): pass

@pytest.fixture(autouse=True)
def plain(): pass

def helper(db): pass

def undecorated(): pass

@pytest.mark.parametrize("n, m", [(1, 2)])
def test_one(db, n: int, m, client: object, size=3, *args, **kw): pass

class TestK:
    def test_two(self, aio): pass
`)
	fixtures := map[string]bool{}
	for _, s := range res.Symbols {
		if s.Fixture {
			fixtures[s.Name] = true
		}
	}
	for _, want := range []string{"db", "client", "aio", "plain"} {
		if !fixtures[want] {
			t.Errorf("%s is not marked as a fixture", want)
		}
	}
	if len(fixtures) != 4 {
		t.Errorf("fixtures %v, want exactly db, client, aio, plain", fixtures)
	}
	var got []string
	for _, r := range res.References {
		if r.Kind == "reference.fixture" {
			got = append(got, r.Name)
		}
	}
	sort.Strings(got)
	// client's own parameter db, test_one's db and client, test_two's aio.
	wantList(t, "fixture uses", got, []string{"aio", "client", "db", "db"})
}
