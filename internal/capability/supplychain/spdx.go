package supplychain

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// SPDX is an SPDX 2.3 JSON document of the same declared dependencies the
// CycloneDX document lists. It is built from that document, so the two always
// agree on which components exist, which version each states and which licence
// was found; only the vocabulary differs.
type SPDX struct {
	SPDXVersion       string             `json:"spdxVersion"`
	DataLicense       string             `json:"dataLicense"`
	SPDXID            string             `json:"SPDXID"`
	Name              string             `json:"name"`
	DocumentNamespace string             `json:"documentNamespace"`
	CreationInfo      SPDXCreationInfo   `json:"creationInfo"`
	Packages          []SPDXPackage      `json:"packages"`
	Relationships     []SPDXRelationship `json:"relationships"`
}

// SPDXCreationInfo says when and by what the document was made.
type SPDXCreationInfo struct {
	Created  string   `json:"created"`
	Creators []string `json:"creators"`
	Comment  string   `json:"comment,omitempty"`
}

// SPDXPackage is one package, or the project itself.
type SPDXPackage struct {
	SPDXID           string       `json:"SPDXID"`
	Name             string       `json:"name"`
	VersionInfo      string       `json:"versionInfo,omitempty"`
	DownloadLocation string       `json:"downloadLocation"`
	FilesAnalyzed    bool         `json:"filesAnalyzed"`
	LicenseConcluded string       `json:"licenseConcluded"`
	LicenseDeclared  string       `json:"licenseDeclared"`
	CopyrightText    string       `json:"copyrightText"`
	ExternalRefs     []SPDXExtRef `json:"externalRefs,omitempty"`
	Comment          string       `json:"comment,omitempty"`
}

// SPDXExtRef is a package URL reference.
type SPDXExtRef struct {
	ReferenceCategory string `json:"referenceCategory"`
	ReferenceType     string `json:"referenceType"`
	ReferenceLocator  string `json:"referenceLocator"`
}

// SPDXRelationship links two elements of the document.
type SPDXRelationship struct {
	SPDXElementID      string `json:"spdxElementId"`
	RelationshipType   string `json:"relationshipType"`
	RelatedSPDXElement string `json:"relatedSpdxElement"`
}

const (
	spdxNoAssertion = "NOASSERTION"
	spdxEpoch       = "1970-01-01T00:00:00Z"
)

var spdxIDUnsafe = regexp.MustCompile(`[^A-Za-z0-9.\-]+`)

// BuildSPDX assembles the SPDX document from resolved components. Without
// opt.Timestamp the creation time is the Unix epoch, so the output is
// reproducible; SPDX requires the field and a wall-clock time would make every
// run differ.
func BuildSPDX(components []Component, opt SBOMOptions) SPDX {
	bom, _ := BuildSBOM(components, opt)
	name := bom.Metadata.Component.Name

	created := spdxEpoch
	if t, err := time.Parse(time.RFC3339, opt.Timestamp); err == nil {
		created = t.UTC().Format("2006-01-02T15:04:05Z")
	}

	const rootID = "SPDXRef-Package-root"
	doc := SPDX{
		SPDXVersion: "SPDX-2.3",
		DataLicense: "CC0-1.0",
		SPDXID:      "SPDXRef-DOCUMENT",
		Name:        name,
		CreationInfo: SPDXCreationInfo{
			Created:  created,
			Creators: []string{"Tool: graphlume"},
			Comment:  "declared dependencies only: packages that appear only in a lockfile (the transitive closure) are not listed",
		},
		Packages: []SPDXPackage{{
			SPDXID: rootID, Name: name, DownloadLocation: spdxNoAssertion, FilesAnalyzed: false,
			LicenseConcluded: spdxNoAssertion, LicenseDeclared: spdxNoAssertion, CopyrightText: spdxNoAssertion,
		}},
		Relationships: []SPDXRelationship{{SPDXElementID: "SPDXRef-DOCUMENT", RelationshipType: "DESCRIBES", RelatedSPDXElement: rootID}},
	}

	idOf := map[string]string{}
	h := sha256.New()
	for i, c := range bom.Components {
		id := "SPDXRef-Package-" + spdxIDUnsafe.ReplaceAllString(c.Name, "-") + "-" + strconv.Itoa(i+1)
		idOf[c.BOMRef] = id
		pkgName := c.Name
		switch {
		case strings.HasPrefix(c.Group, "@"):
			pkgName = c.Group + "/" + c.Name
		case c.Group != "":
			pkgName = c.Group + ":" + c.Name
		}
		p := SPDXPackage{
			SPDXID: id, Name: pkgName, VersionInfo: c.Version, DownloadLocation: spdxNoAssertion,
			LicenseConcluded: spdxNoAssertion, LicenseDeclared: spdxLicense(c.Licenses), CopyrightText: spdxNoAssertion,
		}
		if c.PURL != "" {
			p.ExternalRefs = []SPDXExtRef{{ReferenceCategory: "PACKAGE-MANAGER", ReferenceType: "purl", ReferenceLocator: c.PURL}}
		}
		for _, pr := range c.Properties {
			if pr.Name == PropVersionState && pr.Value != string(StatePinned) && pr.Value != string(StateLocked) {
				p.Comment = "version " + pr.Value + ": " + c.Version + " is the declaration, not a release"
			}
		}
		doc.Packages = append(doc.Packages, p)
		h.Write([]byte(c.BOMRef + "\x00" + p.LicenseDeclared + "\x00"))
	}
	for _, d := range bom.Dependencies {
		if d.Ref != rootRef {
			continue
		}
		for _, ref := range d.DependsOn {
			if id, ok := idOf[ref]; ok {
				doc.Relationships = append(doc.Relationships, SPDXRelationship{SPDXElementID: rootID, RelationshipType: "DEPENDS_ON", RelatedSPDXElement: id})
			}
		}
	}
	sum := h.Sum(nil)
	doc.DocumentNamespace = "https://spdx.org/spdxdocs/" + spdxIDUnsafe.ReplaceAllString(name, "-") + "-" + hex.EncodeToString(sum[:8])
	return doc
}

// spdxLicense is the licenseDeclared value: the id or expression found, or
// NOASSERTION when none was or when it names a LicenseRef the document does not
// define.
func spdxLicense(ls []BOMLicense) string {
	if len(ls) == 0 {
		return spdxNoAssertion
	}
	expr := ls[0].Expression
	if ls[0].License != nil {
		expr = ls[0].License.ID
	}
	if expr == "" || strings.Contains(expr, "LicenseRef-") || strings.Contains(expr, "DocumentRef-") {
		return spdxNoAssertion
	}
	return expr
}

// Encode writes the document as indented JSON with a trailing newline.
func (d SPDX) Encode(w io.Writer) error {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(d); err != nil {
		return err
	}
	_, err := w.Write(buf.Bytes())
	return err
}
