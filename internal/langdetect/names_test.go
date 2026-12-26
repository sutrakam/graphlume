package langdetect

import "testing"

// Files known by their name alone, in the spellings people use. Each was read
// as nothing, or as a Vim help file, by the extension table.
func TestFilesAreKnownByTheirUsualNames(t *testing.T) {
	det := mustDetector(t)
	for path, want := range map[string]string{
		"Dockerfile.dev": "dockerfile", "deploy/Dockerfile-prod": "dockerfile", "Containerfile.dev": "dockerfile",
		"dockerfile": "dockerfile", "Dockerfile.1.21": "dockerfile", "api.containerfile": "dockerfile",
		"go.work":               "gomod",
		"requirements-prod.txt": "requirements", "requirements/base.txt": "requirements", "requirements.in": "requirements",
		"svc/requirements/dev.in": "requirements", "constraints.txt": "requirements", "dev-requirements.txt": "requirements",
		"requirements.txt": "requirements",
		".gitignore":       "gitignore", "sub/.dockerignore": "gitignore", "Dockerfile.dockerignore": "gitignore",
		".gitattributes": "gitattributes",
		"Kconfig":        "kconfig", "arch/Kconfig.debug": "kconfig", "Kconfig-nommu": "kconfig",
		"meson.options": "meson", "Doxyfile": "doxygen", "Doxyfile.in": "doxygen",
		"etc/ssh_config": "ssh_config", "etc/sshd_config": "ssh_config",
		"todo.txt": "todotxt", "git-rebase-todo": "git_rebase",
		"system/controlDict": "foam", "system/fvSchemes": "foam",
		"units/backup.timer": "desktop", "units/api.socket": "desktop",
		"shaders/hit.rgen": "glsl", "shaders/quad.gsh": "glsl",
	} {
		// Neither the name nor the answer may depend on the content.
		for _, head := range [][]byte{nil, {}, []byte("anything at all\n")} {
			if got := det.Detect(path, head, nil); got.Language != want {
				t.Errorf("Detect(%s) = %+v, want %s", path, got, want)
			}
		}
		if got := FromName(path); got != want {
			t.Errorf("FromName(%s) = %q, want %s", path, got, want)
		}
	}
	// The same words in a name that belongs to another language.
	for path, want := range map[string]string{
		"dockerfile.go": "go", "dockerfile-lint.json": "json", "Dockerfile.sh": "bash", "kconfig.py": "python",
		"dockerfiles.md": "markdown", "requirements.md": "markdown", "requirements/README.md": "markdown",
		"TODO.txt": "vimdoc", "nginx.conf": "nginx", "CMakeLists.txt": "cmake",
	} {
		if got := FromName(path); got != want {
			t.Errorf("FromName(%s) = %q, want %s", path, got, want)
		}
	}
}
