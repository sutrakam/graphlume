# The ternary below, with an indexed parenthesised backslash expression as its
# else branch, made the grammar give up on the whole file before gotreesitter
# v0.59: the root was an ERROR, what followed the break was read as the rows of
# a matrix, and the short form `shift` was lost. The v0.59 runtime reads the
# file cleanly, and every definition in it is found.

row_scale(x::Int) = 2x
column_scale(x::Int, y::Int) = x * y

function solve!(r, a, b, l, i, j)
    r[i,j] = l == 0 ? 1 : (a \ (b))[end]
    r
end

shift(x::Int) = x + 1

function after(x)
    local_double(y) = 2y
    local_double(x)
end

struct Pair2
    first::Int
    second::Int
end

const LIMIT = 10
