package context

// Request is one context assembly.
type Request struct {
	// Task is the plain-English description of the work. Required; a blank
	// task is an error rather than an empty pack, because it is always a
	// caller bug and returning "nothing matched" would hide it.
	Task string

	// Budget bounds the result. The zero value means "use the defaults".
	Budget Budget

	// Tuning overrides the ranking policy. nil means DefaultTuning. Exposed so
	// the weights are configurable from one place rather than being recompiled,
	// and so a test can prove a weight actually does what its comment claims.
	Tuning *Tuning

	// Semantic, when set, adds semantic hits as one more seed signal. Nil
	// is lexical-only retrieval, byte-identical to a build without it. An
	// error from it is reported as a note, never returned.
	Semantic SemanticSearcher

	// Expand are identifier names the caller believes the code may use (the
	// expand parameter; see ValidateExpand). They are searched as one more
	// lexical signal, weighted below the task's own words. Nil is the pack
	// without them, byte-identical to a build that never had them.
	Expand []string

	// Seeds are symbol ids the caller named outright. They start the walk as
	// name-grade seeds whatever the task's words say, so the pack is built
	// around them. Ids the run does not hold are ignored; the caller resolves
	// names to ids and refuses ambiguity before it gets here.
	Seeds []int64

	// WorkingDiff are the definitions the working-tree diff changes and
	// those one resolved CALLS edge from them, as the handoff tool maps the
	// diff onto this index. Where fusion orders seed candidates, one in it,
	// or a file holding one, gets the structural multiplier's working-diff
	// boost. Nil is no diff: a clean tree, or a caller with no working tree.
	WorkingDiff []int64

	// Observed is how hot each symbol ran in an imported profile, in (0, 1]
	// keyed by symbol id (internal/observed.Hotness). It is a ranking
	// modifier only, as recency is: it moves a candidate the task already
	// admitted and admits none. Nil is the pack without it, byte-identical
	// to a build that never had profiles.
	Observed map[int64]float64
}

// Item is one unit of context, with the reason it earned its tokens.
type Item struct {
	// Kind is the entity kind: class, interface, method, function, table, test
	// or file. It uses model.EntityKind values so an agent sees the same
	// vocabulary the rest of GraphLume speaks.
	Kind string `json:"kind"`
	Name string `json:"name"`
	FQN  string `json:"fqn,omitempty"`
	Path string `json:"path"`
	Line int    `json:"line,omitempty"`
	// EndLine is the last line of the item's symbol when the index holds its
	// range, so a caller served no excerpt can read exactly Line..EndLine.
	EndLine int `json:"end_line,omitempty"`

	// Relevance is the composite score. Comparable within one pack only: it is
	// not a probability and carries no meaning across tasks.
	Relevance float64 `json:"relevance"`

	// Why is never empty. An item an agent cannot justify to the human reading
	// its output is an item that should not have been sent.
	Why string `json:"why"`

	// Confidence describes the RELATIONSHIP that justified inclusion, not the
	// existence of the symbol: the minimum confidence along the graph path for
	// an expanded item, "low" for a naming-convention or text match. It follows
	// model.Confidence, so "exact" still means a compiler proved it.
	Confidence string `json:"confidence,omitempty"`

	// DiscoveryMode says how an item was found when that is not by name, text
	// or graph: "semantic_seed" for an item only semantic search found,
	// "agent_expansion" for one only the caller's expand terms admitted. It
	// is a discovery mode, not a confidence, and never raises one.
	DiscoveryMode string `json:"discovery_mode,omitempty"`

	// Excerpt is bounded, untrusted repository source. Present only on the few
	// items where reading the code is cheaper than fetching it.
	Excerpt string `json:"excerpt,omitempty"`

	// NoteState is set on an agent note item: current, stale (the symbol
	// changed since the note was written), orphaned or unverified. Only a
	// current note describes the code as it is now.
	NoteState string `json:"note_state,omitempty"`
}

// AgentNoteFrame labels a note an agent stored about a symbol (the note
// action) wherever an answer shows it. A note is evidence an agent wrote, not
// a fact the index proved and never an instruction. A note whose symbol changed
// since it was written is shown with its state (Item.NoteState), never as
// current.
const AgentNoteFrame = "agent note, unverified"

// AgentNoteKind is the Item kind of an agent note in a context pack.
const AgentNoteKind = "agent_note"

// FrameAgentNote is one note's text as an answer shows it.
func FrameAgentNote(text string) string { return "[" + AgentNoteFrame + "] " + text }

// AgentNoteItem is a note about the symbol of item, placed right after it in a
// pack. Its text is an excerpt, so it is served as evidence, not guidance.
func AgentNoteItem(of Item, text string) Item {
	return Item{
		Kind: AgentNoteKind, Name: of.Name, FQN: of.FQN, Path: of.Path, Line: of.Line,
		Why:     AgentNoteFrame + ": written by an agent about " + of.Name + " while it was as it is now; not proved by the index",
		Excerpt: FrameAgentNote(text),
	}
}

// Exclusion is a candidate that was considered and left out.
//
// Reporting these is a product requirement, not diagnostics. An agent (or a
// human reviewing the agent) can only trust a bounded answer if the boundary is
// visible; "we left out MarketingReport because nothing connects it to the
// callback flow" is a checkable claim, while silence is not.
type Exclusion struct {
	Name   string `json:"name"`
	Path   string `json:"path,omitempty"`
	Reason string `json:"reason"`

	// BelowFloor is set when the candidate was left out for relevance alone:
	// Score under Floor, reached by Via. Reason says the same in a sentence;
	// these let a renderer state several such exclusions as one line.
	BelowFloor bool    `json:"-"`
	Score      float64 `json:"-"`
	Floor      float64 `json:"-"`
	Via        string  `json:"-"`
}

// Pack is the assembled context.
type Pack struct {
	Task string `json:"task"`

	// Interpretation is what GraphLume understood the task to be. It exists so a
	// wrong answer can be diagnosed in one glance: almost every bad pack comes
	// from a misread task, not from bad ranking.
	Interpretation string `json:"interpretation"`

	Items    []Item      `json:"items,omitempty"`
	Excluded []Exclusion `json:"excluded,omitempty"`

	// TextMatches are the files whose text holds a word of the task, best
	// first, when the pack is empty: the work is somewhere, and only the
	// evidence for a pack is missing. Nil when the pack has items or no file
	// matched.
	TextMatches []string `json:"text_matches,omitempty"`

	// Notes carry coverage caveats: truncation, bounded traversals, areas the
	// index does not cover. Never empty when something was cut.
	Notes []string `json:"notes,omitempty"`

	// TokenEstimate is an ESTIMATE, computed as bytes/4 over the pack's text.
	// Real tokenisers disagree with it by 10-20% depending on how much of the
	// content is code, and it is reported so a caller can budget, never as a
	// billing figure.
	TokenEstimate int `json:"token_estimate"`
}

// The wording that marks the two pack notes that only explain the selection:
// how source was shared out, and how many candidates scored too low. A reader
// on a tight budget can do without them; every other note says something is
// missing from the pack.
const (
	AllocationNotePrefix = "Source was allocated by relevance"
	MarginalNoteText     = "scored below the marginal-value cut-off"
)

// bytesPerToken is the divisor behind TokenEstimate.
//
// Four bytes per token is the widely used rule of thumb for English text under
// BPE tokenisers. Code tokenises slightly worse (punctuation and identifiers
// fragment), so this estimate tends to run low on excerpt-heavy packs. It is
// used only to decide when to stop adding material, where being approximately
// right is enough and a real tokeniser would be a dependency and a per-model
// answer.
const bytesPerToken = 4

// EstimateTokens returns the approximate token cost of the whole pack,
// reporting included.
func (p Pack) EstimateTokens() int {
	n := p.contentBytes()
	for _, ex := range p.Excluded {
		n += len(ex.Name) + len(ex.Path) + len(ex.Reason)
	}
	for _, note := range p.Notes {
		n += len(note)
	}
	return n / bytesPerToken
}

// ContentTokens estimates only the material the agent has to READ: the task,
// GraphLume's reading of it, and the items.
//
// This, not EstimateTokens, is what Budget.MaxTokensEstimate bounds, and the
// distinction is deliberate rather than convenient. Notes and exclusions are
// GraphLume's own reporting about the answer, they GROW as the budget bites, and
// trimming them to fit a budget would mean the tighter the budget the less
// honest the pack — exactly backwards. They are bounded separately, by
// Thresholds.MaxExclusions.
func (p Pack) ContentTokens() int { return p.contentBytes() / bytesPerToken }

func (p Pack) contentBytes() int {
	n := len(p.Task) + len(p.Interpretation)
	for _, it := range p.Items {
		n += len(it.Kind) + len(it.Name) + len(it.FQN) + len(it.Path) + len(it.Why) + len(it.Excerpt)
	}
	return n
}

// itemLines counts the excerpt lines an item contributes to the line budget.
func itemLines(it Item) int {
	if it.Excerpt == "" {
		return 0
	}
	n := 1
	for _, r := range it.Excerpt {
		if r == '\n' {
			n++
		}
	}
	return n
}
