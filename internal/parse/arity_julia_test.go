package parse

import "testing"

// Julia dispatches on positional arguments: keyword parameters and arguments
// are not counted, a positional default makes a range, a splat an open tail,
// and a do block passes one more argument, first.
func TestJuliaArity(t *testing.T) {
	res := parse(t, "a.jl", `module M
function nrow(df; skip=false)
    0
end
function nrow(df, col)
    1
end
pad(df, n=1) = df
gather(df, rest...) = df
kind(::Type{T}, x::Int) where T = 1
Base.show(io, x::M) = nothing
none() = 0
function run(df)
    nrow(df, 2)
    nrow(df; skip=true)
    nrow(df, skip=true)
    pad(df)
    gather(df, 1, 2, 3)
    gather(xs...)
    kind(Int, 1)
    show(io) do x
        x
    end
    none()
end
end
`)
	checkArity(t, res,
		map[string]string{"nrow": "1,2", "pad": "1-2", "gather": "1+", "kind": "2", "show": "2", "none": "0"},
		map[string]string{"nrow": "2,1,1", "pad": "1", "gather": "4,?", "kind": "2", "show": "2", "none": "0"},
	)
}
