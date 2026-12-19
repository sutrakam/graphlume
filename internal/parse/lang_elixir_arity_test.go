package parse

import (
	"sort"
	"strconv"
	"testing"

	"github.com/sutrakam/graphlume/pkg/model"
)


func TestElixirRecordsArityAndCaptures(t *testing.T) {
	res := parse(t, "cart.ex", `defmodule Shop.Cart do
  use Shop.Worker, retries: 3
  def total(c), do: c
  def total(c, tax), do: c + tax
  def none, do: 0
  def opt(a, b \\ 1), do: a + b

  def run(list) do
    Enum.map(list, &total/1)
    Enum.map(list, &Shop.Cart.total/2)
    Enum.map(list, &total(&1))
    list |> total(1)
    total(list, k: 1)
  end
end

defimpl Shop.Printable, for: Shop.Cart do
  def print(c), do: c
end
`)
	var defs []string
	for _, s := range res.Symbols {
		if s.Kind == model.KindFunction {
			defs = append(defs, strconv.Itoa(s.Range.Start.Line)+" "+s.Name+"/"+arityText(s.ParamCount))
		}
	}
	wantList(t, "functions", defs, []string{"3 total/1", "4 total/2", "5 none/0", "6 opt/1-2", "8 run/1", "18 print/1"})
	var refs []string
	for _, r := range res.References {
		if r.Name == "total" || r.Kind == "reference.use" || r.Kind == "reference.implementation" {
			refs = append(refs, strconv.Itoa(r.Range.Start.Line)+" "+r.Kind+" "+r.Receiver+" "+r.Name+"/"+arityText(r.ArgCount))
		}
	}
	sort.Strings(refs)
	wantList(t, "references", refs, []string{
		"10 reference.call.capture Shop.Cart total/2",
		"11 reference.call  total/1",
		"12 reference.call  total/2",
		"13 reference.call  total/2",
		"17 reference.implementation  Shop.Printable/?",
		"2 reference.use  Shop.Worker/?",
		"9 reference.call.capture  total/1",
	})
}
