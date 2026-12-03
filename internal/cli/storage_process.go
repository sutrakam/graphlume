package cli

import (
	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

// configureStorageProcess applies the user config's process-wide storage
// settings. Execute calls it before any command runs, because OFD locking
// cannot be switched after the first database lock, and hook and statusline
// skip the root's PersistentPreRunE.
func configureStorageProcess() store.ProcessSettings {
	s := config.LoadStorageSettings()
	registry.SetBatchMaxAge(s.BatchMaxAgeDuration())
	return store.ConfigureProcess(store.ProcessOptions{
		OFDLocking:          s.OFDLocking,
		Fdatasync:           s.Fdatasync,
		CheckpointFullFsync: s.CheckpointFullFsync,
	})
}
