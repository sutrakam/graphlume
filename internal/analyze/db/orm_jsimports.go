package db

import (
	"strings"

	"github.com/sutrakam/graphlume/internal/relazy"
)

var (
	jsDefaultImport = relazy.New(`\bimport\s+(?:\*\s+as\s+)?([A-Za-z_$][\w$]*)\s*(?:,\s*\{[^}]*\}\s*)?from\s*['"]([^'"]+)['"]`)
	jsRequire       = relazy.New(`\b(?:const|let|var)\s+([A-Za-z_$][\w$]*)\s*=\s*require\s*\(\s*['"]([^'"]+)['"]\s*\)(?:\.default)?\s*(?:;|\n|$)`)
	jsRequireNamed  = relazy.New(`\b(?:const|let|var)\s+\{([^}]*)\}\s*=\s*require\s*\(\s*['"]([^'"]+)['"]\s*\)`)
)

// jsLocalImports maps each name a JavaScript or TypeScript file binds from
// one of the repository's own modules (a relative path, or an `@/`, `~/` or
// `src/` alias) to that module's specifier: default, namespace and named
// ES imports, and CommonJS requires, destructured or not. A package import
// (`knex`, `@prisma/client`) is not in it.
func jsLocalImports(src string) map[string]pyImport {
	out := map[string]pyImport{}
	add := func(local, name, module string) {
		if local == "" || !jsOwnModule(module) {
			return
		}
		out[local] = pyImport{module: module, name: name}
	}
	for name, imp := range tsImports(src) {
		add(name, imp.name, imp.module)
	}
	for _, m := range jsDefaultImport.FindAllStringSubmatch(src, -1) {
		add(m[1], "default", m[2])
	}
	for _, m := range jsRequire.FindAllStringSubmatch(src, -1) {
		add(m[1], "default", m[2])
	}
	for _, m := range jsRequireNamed.FindAllStringSubmatch(src, -1) {
		for _, part := range strings.Split(m[1], ",") {
			f := strings.Split(strings.TrimSpace(part), ":")
			name := strings.TrimSpace(f[0])
			local := strings.TrimSpace(f[len(f)-1])
			add(local, name, m[2])
		}
	}
	return out
}

// jsOwnModule reports whether a module specifier names a file of this
// repository and not an installed package.
func jsOwnModule(spec string) bool {
	return strings.HasPrefix(spec, "./") || strings.HasPrefix(spec, "../") ||
		strings.HasPrefix(spec, "@/") || strings.HasPrefix(spec, "~/") || strings.HasPrefix(spec, "src/")
}
