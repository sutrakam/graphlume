>>SOURCE FORMAT IS FREE
*> perform commented-out
identification division.
program-id. freeform.
data division.
working-storage section.
01 ws-total pic 9(5).
77 ws-name pic x(80) value "a long literal that goes past the last column of the fixed format, by far".
procedure division.
main-logic section.
start-para.
    perform finish-para *> not a comment-para
    exec sql commit end-exec
    display "one long line of output that does not fit in the columns" ws-total " and more of it" upon console.
    goback.
finish-para.
    display "x".
