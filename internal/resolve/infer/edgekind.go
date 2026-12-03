package infer

import "github.com/satyendrakumarsingh/graphlume/pkg/model"

// EdgeKindFor is the edge kind resolution gives a reference of this kind; the
// incremental selection uses it to know which references are supertypes.
func EdgeKindFor(refKind string) model.EdgeKind { return edgeKindFor(refKind) }
