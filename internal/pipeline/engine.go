package pipeline

// Engine names how an incremental pass replaces a changed file and chooses
// which other files to resolve again.
//
// v1 is the pass as it was before stable symbol identity: a replaced file's
// symbols are deleted and re-inserted under new ids, and selection follows the
// five rules in reresolve.go. v2 keeps the id of every symbol whose identity
// did not change (registry.WithStableIdentity) and narrows selection by
// summary hashes, per-scope candidate counts, locality and fact families.
// Both must leave the index a full build leaves; `graphlume doctor --engine`
// compares them on a real repository. v1 is the default for one release.
type Engine string

const (
	EngineV1 Engine = "v1"
	EngineV2 Engine = "v2"
)

// EngineFrom maps index.incremental_engine. Anything but "v2" is v1, so an
// unset or unknown value can only ever mean the engine that shipped before.
func EngineFrom(name string) Engine {
	if name == string(EngineV2) {
		return EngineV2
	}
	return EngineV1
}

// V2 reports whether e is the v2 engine.
func (e Engine) V2() bool { return e == EngineV2 }
