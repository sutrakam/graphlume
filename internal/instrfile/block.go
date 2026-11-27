package instrfile

// Block is a delimited region GraphLume owns inside an instruction file. Body
// is its canonical text with "\n" endings: Open, a newline, the content, then
// Close and a newline.
type Block struct {
	Open, Close, Body string
}
