package semantic

// Pin is one model the binary knows how to verify: where its weights came
// from and the exact bytes of the glsm/1 asset built from them by
// scripts/release/semanticmodel. A downloaded or pre-seeded asset whose
// SHA-256 or size differs is not this model.
type Pin struct {
	ModelID        string
	AssetName      string
	UpstreamRepo   string
	UpstreamCommit string
	License        string
	Dim            int
	SHA256         string
	Size           int64
}

// DefaultModelID is the model `semantic enable` uses unless told otherwise:
// a static model trained on code (plan §3). blink-8m-int8 is the small
// general-English fallback the eval compares against.
const DefaultModelID = "blink-code-16m-int8"

var pins = []Pin{
	{
		ModelID:        "blink-code-16m-int8",
		AssetName:      "blink-code-16m-int8.glsm",
		UpstreamRepo:   "minishlab/blink-code-16M",
		UpstreamCommit: "2ffade466e57c827b49480cdb20aa69569467f6d",
		License:        "MIT",
		Dim:            256,
		SHA256:         "80c31de83d69bb246dbe03d0af4cab38a87e30173530b6011ba2cfce76c7f136",
		Size:           16763550,
	},
	{
		ModelID:        "blink-8m-int8",
		AssetName:      "blink-8m-int8.glsm",
		UpstreamRepo:   "minishlab/blink-8M",
		UpstreamCommit: "593ed556e9a417e80b3b251a28ba8f412bed026e",
		License:        "MIT",
		Dim:            256,
		SHA256:         "28443b705780dd4d95cc2f94f0225fa17756b8c6711d86f1b242714dbdcd0f89",
		Size:           8019473,
	},
}

// Pins returns every pinned model, default first.
func Pins() []Pin { return append([]Pin(nil), pins...) }

// LookupPin returns the pin for a model id.
func LookupPin(id string) (Pin, bool) {
	for _, p := range pins {
		if p.ModelID == id {
			return p, true
		}
	}
	return Pin{}, false
}
