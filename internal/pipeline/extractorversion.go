package pipeline

import (
	"github.com/satyendrakumarsingh/graphlume/internal/extractver"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
)

// The registry may not import extractver, so pipeline, the layer above both,
// hands it the version function once for every process that indexes.
func init() { registry.SetExtractorVersioner(extractver.Of) }
