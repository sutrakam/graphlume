package parse

import (
	"fmt"
	"strings"
	"testing"
)

// A function may be named like a module attribute (`derive`, `type`): a call
// of it is a call, and the attribute itself (`@derive`, `@my_attr`) is none.
func TestElixirAFunctionNamedLikeAnAttributeIsCalled(t *testing.T) {
	res := parse(t, "a.ex", `defmodule A do
  @my_attr compute(1)
  @derive [Inspect]
  @spec put(t, t) :: t
  def put(conn, opts) do
    MessageVerifier.sign(binary, derive(conn.secret_key_base, opts))
  end

  defp prederive(a, value), do: {:prederived, derive(a, value)}
  defp derive(a, b), do: type(a)
end
`)
	var got []string
	for _, r := range res.References {
		if strings.HasPrefix(r.Kind, "reference.call") {
			got = append(got, fmt.Sprintf("%d %s", r.Range.Start.Line, r.Name))
		}
	}
	wantList(t, "calls", got, []string{"2 compute", "6 sign", "6 derive", "9 derive", "10 type"})
}

// `import Plug.Conn` and `alias Plug.Conn` are two directives about one module:
// both are kept, so the module's functions are still called unqualified.
func TestElixirImportAndAliasOfOneModuleAreBothKept(t *testing.T) {
	res := parse(t, "a.ex", `defmodule A do
  import Plug.Conn
  alias Plug.Conn
  def f(c), do: get_req_header(c, "x")
end
`)
	var got []string
	for _, i := range res.Imports {
		got = append(got, i.Path+" "+i.Alias)
	}
	wantList(t, "imports", got, []string{"Plug.Conn " + ElixirAliasPrefix + "Conn", "Plug.Conn " + ElixirImportAlias})
}
