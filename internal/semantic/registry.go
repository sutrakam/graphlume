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
// a static model distilled from a code embedding model (plan §3).
const DefaultModelID = "potion-code-16m-v2-int8"

var pins = []Pin{
	{
		ModelID:        "potion-code-16m-v2-int8",
		AssetName:      "potion-code-16m-v2-int8.glsm",
		UpstreamRepo:   "minishlab/potion-code-16M-v2",
		UpstreamCommit: "e9d2a44ca6a05ac6685f3b23709ea57eb7352d5b",
		License:        "MIT",
		Dim:            256,
		SHA256:         "a767ddcc3b0af2c7ec69903011706baf9e9eff12557f3ea2c98f8d39c3fda152",
		Size:           17026658,
	},
	{
		ModelID:        "potion-base-8m-int8",
		AssetName:      "potion-base-8m-int8.glsm",
		UpstreamRepo:   "minishlab/potion-base-8M",
		UpstreamCommit: "bf8b056651a2c21b8d2565580b8569da283cab23",
		License:        "MIT",
		Dim:            256,
		SHA256:         "f6c764589b277cfe8b291d6adf70ea5bada731e288d88c0a5e1d4535adfe1c20",
		Size:           7898190,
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
