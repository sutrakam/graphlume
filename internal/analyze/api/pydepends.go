package api

import (
	"strings"

	"github.com/sutrakam/graphlume/internal/relazy"
)

// FastAPI dependencies.
//
// FastAPI runs a dependency before the code that asks for it, and nothing in
// the source calls it: the request is `Depends(get_db)` (or `Security(...)`)
// written in one of five places, each of which says who it runs for.
//
//	def read(db = Depends(get_db))                    a parameter: runs for that function
//	@router.get("/x", dependencies=[Depends(auth)])   a route: runs for that route
//	router = APIRouter(dependencies=[Depends(auth)])  a router or app: every route on it
//	app.include_router(r, dependencies=[Depends(a)])  a mount: every route of the mounted router
//	DB = Annotated[Session, Depends(get_db)]          an alias: wherever a parameter is typed DB
//
// The dependency is any callable. When it is an instance
// (`oauth2 = OAuth2PasswordBearer(...)`, then `Depends(oauth2)`), what runs is
// its class's `__call__`; Instances and Bases are what the whole-run pass
// (pipeline.LinkPythonDependencies) needs to find it. One file is read here;
// the names are resolved there, where the other files can be seen.

// PyDependencyPlace says where a Depends(...) was written.
type PyDependencyPlace int

const (
	// PyDepParam: in a def's parameter list.
	PyDepParam PyDependencyPlace = iota
	// PyDepRoute: in a route decorator or an add_api_route call.
	PyDepRoute
	// PyDepRouter: in an APIRouter(...) or FastAPI(...) assigned to a name.
	PyDepRouter
	// PyDepMount: in an include_router(...) call.
	PyDepMount
	// PyDepAlias: in a module-level `Name = Annotated[..., Depends(x)]`.
	PyDepAlias
)

// PyDependency is one Depends(x) or Security(x).
type PyDependency struct {
	// Name is the dependency as written: `get_db`, `deps.get_db`.
	Name string
	// Line is the 1-based line of the Depends call itself.
	Line  int
	Place PyDependencyPlace
	// Owner is the def's name (PyDepParam), the router variable
	// (PyDepRouter) or the alias (PyDepAlias); empty otherwise.
	Owner string
	// OwnerLine is the 1-based line the owner starts on: the def, the route
	// decorator (as Route.Line), the assignment, or the include_router call
	// (as PyMount.Line).
	OwnerLine int
}

// PyAnnotation is a name a def's parameter is annotated with, which may be an
// alias that carries a dependency.
type PyAnnotation struct {
	Name     string
	Line     int
	Func     string
	FuncLine int
}

// PyDepends is what one Python file says about FastAPI dependencies.
type PyDepends struct {
	Deps []PyDependency
	// Annotations are the plain names parameters are annotated with.
	Annotations []PyAnnotation
	// Instances maps a module-level name to the callable it was built by:
	// `oauth2 = OAuth2PasswordBearer(tokenUrl="t")` gives oauth2 →
	// OAuth2PasswordBearer. A name assigned twice from different callables
	// is left out.
	Instances map[string]string
	// Bases maps each class to the base classes its header names.
	Bases map[string][]string
	// Imports maps each name the file's imports bind.
	Imports map[string]PyImport
}

var (
	// Depends(x), Security(x, scopes=[...]), fastapi.Depends(x),
	// Depends(dependency=x). Depends() with no argument asks for the
	// parameter's own type and names no callable here.
	pyDependsCall  = relazy.New(`(?:\b(\w+)\.)?\b(Depends|Security)\s*\(\s*(?:dependency\s*=\s*)?([A-Za-z_][\w.]*)\s*[,)]`)
	pyDefStart     = relazy.New(`^(?:async\s+)?def\s+(\w+)\s*\(`)
	pyRouterAssign = relazy.New(`^(\w+)\s*(?::[^=]+)?=\s*(?:\w+\.)*(?:APIRouter|FastAPI)\s*\(`)
	pyAliasAssign  = relazy.New(`^(?:type\s+)?(\w+)\s*(?::\s*[\w.]+\s*)?=\s*(?:\w+\.)*Annotated\s*\[`)
	pyInstance     = relazy.New(`^(\w+)\s*(?::[^=]+)?=\s*([A-Za-z_][\w.]*)\s*\(`)
	pyClassHeader  = relazy.New(`^class\s+(\w+)\s*\(`)
	pyParamType    = relazy.New(`:\s*([A-Za-z_][\w.]*)\s*(?:=[^,\n]*)?[,)\n]`)
)

// PythonDepends reads one Python file's FastAPI dependencies.
func PythonDepends(src []byte) PyDepends {
	code := pyCodeLines(strings.Split(string(src), "\n"))
	out := PyDepends{Instances: map[string]string{}, Bases: map[string][]string{}, Imports: pythonImports(code)}

	// Depends is FastAPI's only when the file took it from fastapi; another
	// library's function of the same name asks for something else.
	fromFastAPI := func(qualifier, fn string) bool {
		if qualifier != "" {
			imp, ok := out.Imports[qualifier]
			return ok && imp.Name == "" && imp.Module == "fastapi"
		}
		imp, ok := out.Imports[fn]
		return ok && imp.Name == fn && (imp.Module == "fastapi" || strings.HasPrefix(imp.Module, "fastapi."))
	}
	collect := func(span string, first int, place PyDependencyPlace, owner string) {
		span = pyBlankQuoted(span)
		for _, m := range pyDependsCall.FindAllStringSubmatchIndex(span, -1) {
			qualifier := ""
			if m[2] >= 0 {
				qualifier = span[m[2]:m[3]]
			}
			if !fromFastAPI(qualifier, span[m[4]:m[5]]) {
				continue
			}
			out.Deps = append(out.Deps, PyDependency{
				Name: span[m[6]:m[7]], Line: first + 1 + strings.Count(span[:m[0]], "\n"),
				Place: place, Owner: owner, OwnerLine: first + 1,
			})
		}
	}
	ambiguous := map[string]bool{}

	for i := 0; i < len(code); i++ {
		raw := code[i]
		t := strings.TrimSpace(raw)
		if t == "" {
			continue
		}
		top := raw[0] != ' ' && raw[0] != '\t'
		switch {
		case pyDefStart.MatchString(t):
			name := pyDefStart.FindStringSubmatch(t)[1]
			span, end := pyBracketSpan(code, i, 120)
			collect(span, i, PyDepParam, name)
			span = pyBlankQuoted(span)
			for _, m := range pyParamType.FindAllStringSubmatchIndex(span, -1) {
				out.Annotations = append(out.Annotations, PyAnnotation{
					Name: span[m[2]:m[3]], Line: i + 1 + strings.Count(span[:m[2]], "\n"),
					Func: name, FuncLine: i + 1,
				})
			}
			i = end
		case pyDecoratorStart.MatchString(t), pyAddAPIRoute.MatchString(t):
			span, end := pyBracketSpan(code, i, 60)
			collect(span, i, PyDepRoute, "")
			i = end
		case pyMountStart.MatchString(t):
			span, end := pyBracketSpan(code, i, 60)
			collect(span, i, PyDepMount, "")
			i = end
		case pyRouterAssign.MatchString(t):
			span, end := pyBracketSpan(code, i, 60)
			collect(span, i, PyDepRouter, pyRouterAssign.FindStringSubmatch(t)[1])
			i = end
		case top && pyAliasAssign.MatchString(t):
			span, end := pyBracketSpan(code, i, 30)
			collect(span, i, PyDepAlias, pyAliasAssign.FindStringSubmatch(t)[1])
			i = end
		case pyClassHeader.MatchString(t):
			span, end := pyBracketSpan(code, i, 30)
			name := pyClassHeader.FindStringSubmatch(t)[1]
			if open := strings.IndexByte(span, '('); open >= 0 {
				for _, a := range splitTopLevelArgs(span[open+1:]) {
					a = strings.TrimSpace(a)
					if k := strings.IndexByte(a, '['); k >= 0 {
						a = a[:k] // Generic[T], Base[int]
					}
					if pyDottedName.MatchString(a) {
						out.Bases[name] = append(out.Bases[name], a)
					}
				}
			}
			i = end
		case top:
			if m := pyInstance.FindStringSubmatch(t); m != nil {
				if prev, seen := out.Instances[m[1]]; seen && prev != m[2] {
					ambiguous[m[1]] = true
				}
				out.Instances[m[1]] = m[2]
			}
		}
	}
	for name := range ambiguous {
		delete(out.Instances, name)
	}
	return out
}

// pyBracketSpan returns code[from:] up to the line that closes the first
// bracket opened on line from, joined by newlines so an offset in it still
// says which line it is on, and that line's index. Quoted text is not read
// for brackets. Without a bracket, or past max lines, the span is the first
// line alone.
func pyBracketSpan(code []string, from, max int) (string, int) {
	depth, opened := 0, false
	for j := from; j < len(code) && j < from+max; j++ {
		var quote byte
		l := code[j]
		for k := 0; k < len(l); k++ {
			c := l[k]
			if quote != 0 {
				switch c {
				case '\\':
					k++
				case quote:
					quote = 0
				}
				continue
			}
			switch c {
			case '"', '\'':
				quote = c
			case '(', '[', '{':
				depth++
				opened = true
			case ')', ']', '}':
				depth--
			}
		}
		if opened && depth <= 0 {
			return strings.Join(code[from:j+1], "\n"), j
		}
		if !opened {
			break
		}
	}
	return code[from], from
}

// pyBlankQuoted replaces the inside of each single-line string literal with
// spaces, so text in a default value or a description is not read as code.
// Every offset and line break stays where it was.
func pyBlankQuoted(s string) string {
	b := []byte(s)
	var quote byte
	for i := 0; i < len(b); i++ {
		c := b[i]
		switch {
		case quote == 0:
			if c == '"' || c == '\'' {
				quote = c
			}
		case c == '\n':
			quote = 0 // an unterminated literal ends with its line
		case c == '\\' && i+1 < len(b) && b[i+1] != '\n':
			b[i], b[i+1] = ' ', ' '
			i++
		case c == quote:
			quote = 0
		default:
			b[i] = ' '
		}
	}
	return string(b)
}
