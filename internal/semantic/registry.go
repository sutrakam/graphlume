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
	// Declaration is how the upstream repository states the licence of the
	// weights, as checked by hand at UpstreamCommit. It names a copyright
	// holder only when upstream does; GraphLume never supplies one.
	Declaration string
	// Attribution is whom the upstream model card credits. It is attribution,
	// not a copyright notice.
	Attribution string
	// LicenseText is written beside the cached asset (<asset>.LICENSE), so
	// the terms travel with the weights. It is built from the fields above.
	LicenseText string
}

// ReleaseBaseURL is where a build without the built-in model (see
// internal/semantic/builtin) downloads pinned assets from: an immutable
// release tag holding each asset and its licence. Release binaries carry the
// model and never use it.
//
// NOT PUBLISHED. The models-v1 release does not exist; until the owner
// publishes it, such a build gets the model through GRAPHLUME_MODEL_MIRROR or
// --model-dir (scripts/release/build-model.sh rebuilds the file), and every
// test runs against httptest through GRAPHLUME_MODEL_MIRROR.
const ReleaseBaseURL = "https://github.com/sutrakam/graphlume/releases/download/models-v1"

// URL is where the asset is downloaded from when no mirror is set.
func (p Pin) URL() string { return ReleaseBaseURL + "/" + p.AssetName }

// UpstreamURL is the repository the weights were converted from.
func (p Pin) UpstreamURL() string { return "https://huggingface.co/" + p.UpstreamRepo }

// mitLicense is what is written beside a cached asset: the upstream
// declaration, the attribution, the repository and commit, and the full MIT
// text. Plan §3 (checked 2026-11-27): the Hugging Face repository holds no
// LICENSE file and its model card names no copyright holder for the weights,
// so no copyright line is written; one would be invented. The card's
// credits are given as attribution, not as a copyright notice. The model2vec
// library's LICENSE has a copyright line, but it covers the library, not
// these weights.
func mitLicense(p Pin) string {
	return p.AssetName + " is converted by GraphLume from the model weights of\n" +
		p.UpstreamURL() + " at commit " + p.UpstreamCommit + ".\n\n" +
		"License: " + p.Declaration + ".\n\n" +
		"Attribution: the model card credits " + p.Attribution + ".\n\n" +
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
var pins = withLicenseText([]Pin{
	{
		ModelID:        "blink-code-16m-int8",
		AssetName:      "blink-code-16m-int8.glsm",
		UpstreamRepo:   "minishlab/blink-code-16M",
		UpstreamCommit: "2ffade466e57c827b49480cdb20aa69569467f6d",
		License:        "MIT",
		Dim:            256,
		SHA256:         "80c31de83d69bb246dbe03d0af4cab38a87e30173530b6011ba2cfce76c7f136",
		Size:           16763550,
		Declaration: "the model card's metadata declares the MIT license; the repository has " +
			"no LICENSE file and names no copyright holder for the weights, so none is stated here",
		Attribution: "the Minish team, Stephan Tulkens and Thomas van Dongen",
	},
})

// withLicenseText fills in each pin's licence text from its provenance.
func withLicenseText(ps []Pin) []Pin {
	for i := range ps {
		ps[i].LicenseText = mitLicense(ps[i])
	}
	return ps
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
