package hookrouter

import "golang.org/x/sys/windows/registry"

// registryPolicy reports Claude Code settings in the Windows registry.
func registryPolicy() bool {
	for _, root := range []registry.Key{registry.LOCAL_MACHINE, registry.CURRENT_USER} {
		k, err := registry.OpenKey(root, `SOFTWARE\Policies\ClaudeCode`, registry.QUERY_VALUE)
		if err == nil {
			_ = k.Close()
			return true
		}
	}
	return false
}
