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
	// LicenseText is written beside the cached asset (<asset>.LICENSE), so
	// the terms travel with the weights.
	LicenseText string
}

// ReleaseBaseURL is where pinned assets are downloaded from: an immutable
// release tag holding each asset and its licence.
//
// NOT PUBLISHED YET. The models-v1 release does not exist; publishing it is an
// owner action on the origin repository. Until then a download from here
// fails (and is refused by the checksum if anything else answers), and every
// test runs against httptest through GRAPHLUME_MODEL_MIRROR.
const ReleaseBaseURL = "https://github.com/sutrakam/graphlume/releases/download/models-v1"

// URL is where the asset is downloaded from when no mirror is set.
func (p Pin) URL() string { return ReleaseBaseURL + "/" + p.AssetName }

// mitLicense is what is written beside a cached asset: the upstream
// declaration, the attribution, the repository and commit, and the full MIT
// text. Plan §3 (checked 2026-11-27): the Hugging Face repository holds no
// LICENSE file and its model card names no copyright holder for the weights,
// so no copyright line is written; one would be invented. The card's
// credits are given as attribution, not as a copyright notice.
func mitLicense(asset, repo, commit, credits string) string {
	return asset + " is converted by GraphLume from the model weights of\n" +
		"https://huggingface.co/" + repo + " at commit " + commit + ".\n\n" +
		"License: the model card's metadata declares the MIT license. The\n" +
		"repository holds no LICENSE file, and the card names no copyright\n" +
		"holder for the weights, so none is stated here.\n\n" +
		"Attribution: the model card credits " + credits + ".\n\n" +
		`MIT License

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.
`
}

// DefaultModelID is the model `semantic enable` uses unless told otherwise:
// a static model trained on code (plan §3).
const DefaultModelID = "blink-code-16m-int8"

// pins are the models this binary can download and load. Only models
// GraphLume hosts belong here. blink-8M, which the eval compares against,
// is eval-only and never hosted (plan §3: one of its training datasets is
// marked "not openly licensed"), so it has no pin: the binary neither
// offers nor loads it, and the eval reads its asset by path.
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
		LicenseText: mitLicense("blink-code-16m-int8.glsm", "minishlab/blink-code-16M", "2ffade466e57c827b49480cdb20aa69569467f6d",
			"the Minish team, Stephan Tulkens and Thomas van Dongen"),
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
