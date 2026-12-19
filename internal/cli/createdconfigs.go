package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
)

// # Configs GraphLume created
//
// clean --agents removes a client config left with nothing in it, so that a
// file 'install --create' made does not stay behind as "{}". A config with
// nothing in it can also be the user's own: an empty ~/.gemini/settings.json
// made before install holds, after install, exactly what a created one holds,
// and clean deleted it (CLI end-to-end C2). The content cannot tell them
// apart, so install records the files it created and clean removes an
// emptied config only when it is listed. A file of the project is listed in
// the project's .graphlume/created-configs.json, so that a project-only
// install writes nothing in the home directory; any other file in
// ~/.graphlume/created-configs.json. Without the record (an older install,
// or the directory removed) the file is kept, written without GraphLume's
// entry.

const createdConfigsFile = "created-configs.json"

// createdConfigsPath is the record that lists path: the project's when path
// is inside root (and root does not hold the home directory, whose files are
// the user's wherever clean is run from), the user's otherwise. "" when there
// is none to use.
func createdConfigsPath(home, root, path string) string {
	rootHoldsHome := home != "" && insideProject(root, home) == nil
	if root != "" && !rootHoldsHome && insideProject(root, path) == nil {
		return filepath.Join(root, IndexDir, createdConfigsFile)
	}
	if home == "" {
		return ""
	}
	return filepath.Join(home, IndexDir, createdConfigsFile)
}

func readCreatedConfigs(record string) []string {
	if record == "" {
		return nil
	}
	b, err := os.ReadFile(record) // #nosec G304 -- fixed name under GraphLume's own directory
	if err != nil {
		return nil
	}
	var paths []string
	if json.Unmarshal(b, &paths) != nil {
		return nil
	}
	return paths
}

func writeCreatedConfigs(record string, paths []string) error {
	if len(paths) == 0 {
		return removeIfPresent(record)
	}
	if err := os.MkdirAll(filepath.Dir(record), 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(paths, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(record, append(b, '\n'))
}

// recordCreatedConfig notes that install created path. Best effort: a record
// that cannot be written leaves the file to be kept by clean, never removed.
func recordCreatedConfig(home, root, path string) {
	record := createdConfigsPath(home, root, path)
	if record == "" {
		return
	}
	path = filepath.Clean(path)
	paths := readCreatedConfigs(record)
	if slices.Contains(paths, path) {
		return
	}
	_ = writeCreatedConfigs(record, append(paths, path))
}

// removeEmptiedConfig stores b, what is left of path once GraphLume's entry is
// out: the file is removed when nothing is left and install created it, and
// written otherwise.
func removeEmptiedConfig(home, root, path string, b []byte) error {
	record := createdConfigsPath(home, root, path)
	paths := readCreatedConfigs(record)
	i := slices.Index(paths, filepath.Clean(path))
	if !emptyConfigDocument(b) || i < 0 {
		return writeFileAtomic(path, b)
	}
	if err := removeIfPresent(path); err != nil {
		return err
	}
	_ = writeCreatedConfigs(record, slices.Delete(paths, i, i+1))
	return nil
}
