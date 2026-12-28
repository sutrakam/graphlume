package api

import (
	"strings"

	"github.com/sutrakam/graphlume/internal/relazy"
)

// NestJS puts more before a route than its controller says: a version, when
// the application versions its URLs, and the path RouterModule gives the
// module that holds the controller. Each is in a file of its own, and
// pipeline/nestmodules.go joins them.

// NestRoute is where a controller's route is declared.
type NestRoute struct {
	Class string
	// Versions are the versions the method, or else its controller, states;
	// nil when neither does.
	Versions []string
}

// NestFile is the routes of a controller file, by line.
type NestFile map[int]NestRoute

// NestVersioning is `app.enableVersioning({ type: VersioningType.URI })`.
type NestVersioning struct {
	Prefix  string // "v" unless the application chooses another
	Default string
}

// NestNeutral is VERSION_NEUTRAL: served without a version.
const NestNeutral = "\x00neutral"

var (
	nestVersionDec = relazy.New(`^@Version\s*\(`)
	nestClassName  = relazy.New(`\bclass\s+([A-Za-z_$][\w$]*)`)
	nestModuleDec  = relazy.New(`@Module\s*\(`)
	nestVersionURI = relazy.New(`\bVersioningType\s*\.\s*(\w+)`)
)

// Of is the path segment of a route's versions, "" for none.
func (n NestVersioning) Of(versions []string) string {
	if versions == nil && n.Default != "" {
		versions = []string{n.Default}
	}
	if len(versions) != 1 || versions[0] == NestNeutral {
		return ""
	}
	if versions[0] == UnreadPart {
		return UnreadPart
	}
	return n.Prefix + versions[0]
}

// Several reports whether a route is served under more than one version.
func (n NestVersioning) Several(versions []string) bool { return len(versions) > 1 }

// NestURIVersioning reads an application's URI versioning. ok is false when
// the file enables none, or another kind, which leaves the path alone.
func NestURIVersioning(src []byte) (n NestVersioning, ok bool) {
	v := newCodeView(string(src), scanJS)
	for _, c := range v.allCalls() {
		if c.Name != "enableVersioning" || c.RecvStart >= c.NameStart {
			continue
		}
		n = NestVersioning{Prefix: "v"}
		if len(c.Args) == 0 {
			return n, true // URI is the default
		}
		consts := readConsts(v)
		if kind, has := jsObjectValue(v, c.Args[0], "type"); has {
			if m := nestVersionURI.FindStringSubmatch(kind); m != nil && m[1] != "URI" {
				return n, false
			}
		}
		if expr, has := jsObjectValue(v, c.Args[0], "prefix"); has {
			if n.Prefix = consts.path(expr).val; expr == "false" {
				n.Prefix = ""
			}
		}
		if expr, has := jsObjectValue(v, c.Args[0], "defaultVersion"); has {
			if vs := nestVersions(expr, consts); len(vs) == 1 && vs[0] != NestNeutral {
				n.Default = vs[0]
			}
		}
		return n, true
	}
	return n, false
}

func nestVersions(expr string, consts *constSet) []string {
	items, isList := listItems(expr)
	if !isList {
		items = []string{expr}
	}
	var out []string
	for _, it := range items {
		if strings.TrimSpace(it) == "VERSION_NEUTRAL" {
			out = append(out, NestNeutral)
			continue
		}
		p := consts.path(it)
		if !p.full {
			p.val = UnreadPart
		}
		out = append(out, p.val)
	}
	return out
}

// ReadNestFile reads the class and version of each route of a controller file.
func ReadNestFile(src []byte) NestFile {
	lines := strings.Split(string(src), "\n")
	consts := readConsts(newCodeView(string(src), scanJS))
	out := NestFile{}
	class := ""
	var classVersions, pending, versions []string
	controller := false
	var waiting []int // routes whose @Version may still follow
	for i, line := range lines {
		t := strings.TrimSpace(line)
		if nestController.MatchString(t) {
			dec, _ := readBalancedParen(lines, i, 15)
			controller, pending = true, nil
			if args := pyCallArgs(dec); len(args) == 1 && strings.HasPrefix(args[0], "{") {
				ov := newCodeView(args[0], scanJS)
				ov.build()
				if expr, ok := jsObjectValue(ov, scanArg{0, len(args[0])}, "version"); ok {
					pending = nestVersions(expr, consts)
				}
			}
			continue
		}
		if tsClassDecl.MatchString(t) {
			class = ""
			if m := nestClassName.FindStringSubmatch(t); m != nil && controller {
				class = m[1]
			}
			classVersions, pending, versions, controller, waiting = pending, nil, nil, false, nil
			continue
		}
		if class == "" {
			continue
		}
		if nestVersionDec.MatchString(t) {
			dec, _ := readBalancedParen(lines, i, 5)
			if args := pyCallArgs(dec); len(args) == 1 {
				versions = nestVersions(args[0], consts)
				for _, l := range waiting {
					out[l] = NestRoute{Class: class, Versions: versions}
				}
			}
			continue
		}
		if nestVerbStart.MatchString(t) {
			r := NestRoute{Class: class, Versions: versions}
			if versions == nil {
				r.Versions = classVersions
			}
			out[i+1] = r
			waiting = append(waiting, i+1)
			dec, end := readBalancedParen(lines, i, 15)
			if own := balancedSegment(dec); end == i && tsMethodDecl.MatchString(strings.TrimSpace(t[min(len(own), len(t)):])) {
				waiting, versions = nil, nil // the method is on the decorator's line
			}
		}
		if t != "" && !strings.HasPrefix(t, "@") && tsMethodDecl.MatchString(t) {
			versions, waiting = nil, nil // the decorators above were this method's
		}
	}
	return out
}

// NestRouterModules reads RouterModule.register([{ path, module, children }]):
// the path each module is served under.
func NestRouterModules(src []byte) map[string]string {
	v := newCodeView(string(src), scanJS)
	out := map[string]string{}
	var consts *constSet
	var read func(a scanArg, prefix string, depth int)
	read = func(a scanArg, prefix string, depth int) {
		if depth > maxPathDepth || a.End-a.Start < 2 || v.code[a.Start] != '[' {
			return
		}
		for _, it := range v.splitArgs(a.Start+1, a.End-1) {
			if v.code[it.Start] != '{' {
				// children: [AModule] serves it at the parent's path.
				if name := strings.TrimSpace(v.arg(it)); jsIdentPath.MatchString(name) && depth > 0 {
					out[name] = prefix
				}
				continue
			}
			full := prefix
			if expr, ok := jsObjectValue(v, it, "path"); ok {
				full = joinRoutePath(prefix, consts.path(expr).val)
			}
			if name, ok := jsObjectValue(v, it, "module"); ok {
				out[strings.TrimSpace(name)] = full
			}
			if kids, ok := jsObjectArg(v, it, "children"); ok {
				read(kids, full, depth+1)
			}
		}
	}
	for _, c := range v.allCalls() {
		if c.Name == "register" && v.recv(c) == "RouterModule" && len(c.Args) == 1 {
			if consts == nil {
				consts = readConsts(v)
			}
			read(c.Args[0], "", 0)
		}
	}
	return out
}

// NestModuleControllers reads the controllers each @Module of a file lists.
func NestModuleControllers(src []byte) map[string][]string {
	v := newCodeView(string(src), scanJS)
	v.build()
	out := map[string][]string{}
	for _, m := range nestModuleDec.FindAllStringIndex(v.code, -1) {
		end, ok := v.pair[m[1]-1]
		if !ok {
			continue
		}
		name := nestClassName.FindStringSubmatch(v.code[end:min(len(v.code), end+300)])
		args := v.splitArgs(m[1], end)
		if name == nil || len(args) != 1 {
			continue
		}
		list, ok := jsObjectValue(v, args[0], "controllers")
		if !ok {
			continue
		}
		items, _ := listItems(list)
		for _, it := range items {
			if it = strings.TrimSpace(it); jsIdentPath.MatchString(it) {
				out[name[1]] = append(out[name[1]], it)
			}
		}
	}
	return out
}
