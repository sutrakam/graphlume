package infer

// ProjectScope is the subproject pickCapped narrows a reference in path to:
// the layout's innermost project root when there is one, else the
// conventional monorepo directories. "" means no subproject, which the
// narrowing never uses. Resolver.subprojectOf is this function.
func ProjectScope(l *Layout, path string) string {
	if l != nil {
		if p := l.ProjectOf(path); p != "" {
			return p
		}
	}
	return subprojectOf(path)
}
