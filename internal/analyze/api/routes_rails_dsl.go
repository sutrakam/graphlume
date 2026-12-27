package api

import (
	"path"
	"strings"

	"github.com/sutrakam/graphlume/internal/relazy"
	"github.com/sutrakam/graphlume/pkg/model"
)

// # config/routes.rb, interpreted
//
// The routes file is a program in Rails' routing DSL, so it is read as one:
// each block is a scope with a path, a controller namespace and, inside a
// resource, the member and collection bases its children hang from. What is
// interpreted is what the Rails routing guide documents: `resources` and
// `resource` with only/except/param/path/controller/module/concerns/shallow,
// nesting, `namespace`, `scope` (a string or a symbol, path:, module:,
// controller:), `controller`, `member`, `collection`, the verb helpers and
// `match` with to:/controller:/action:/on:/via:, `root`, `concern`,
// `devise_for` and `mount`.
//
// Confidence is high when every part of the route is written out. It is
// medium where Rails applies a naming rule the file does not spell: a
// singular `resource :favorite` is served by FavoritesController, a path
// `photos/show` with no target by PhotosController#show, and `devise_for`
// declares routes whose paths Devise builds.
//
// A resource whose only:/except: is not a literal list declares a set of
// actions this reader cannot know, so none of its actions are emitted.

type railsScope struct {
	base   string // the path children hang from
	module string // controller namespace, "api/v1/"
	// recv is the controller class of the enclosing resource or `controller`
	// scope; conv marks one named by a convention.
	recv string
	conv bool
	// member and collection are the bases of a resource's member and
	// collection routes; inResource says the scope is a resource's block.
	member, collection string
	inResource         bool
	// kind is "member" or "collection" inside those blocks.
	kind string
	// shallow and shallowBase implement `shallow: true`: a nested resource's
	// member routes hang from shallowBase, not from the parent's member path.
	shallow     bool
	shallowBase string
}

type railsReader struct {
	out      []Route
	concerns map[string][]*dslNode
}

var railsVerbs = map[string]string{"get": "GET", "post": "POST", "put": "PUT", "patch": "PATCH", "delete": "DELETE"}

// railsOpaque are DSL calls whose block declares no routes of its own.
var railsOpaque = map[string]bool{"direct": true, "resolve": true}

var (
	railsSimpleWord = relazy.New(`^\w+$`)
	railsCtrlAction = relazy.New(`^/?(\w+(?:/\w+)*)/(\w+)$`)
)

// extractRails reads a Rails routes file.
func extractRails(lines []string) []Route {
	stmts, ok := dslProgram("ruby", []byte(strings.Join(lines, "\n")))
	if !ok {
		return extractRailsLines(lines)
	}
	r := &railsReader{concerns: map[string][]*dslNode{}}
	// Concerns are collected first: one may be used above its declaration
	// only in a file split over `draw`, but collecting costs nothing.
	dslWalk(stmts, func(n *dslNode) bool {
		if n.Kind == dslCall && n.Recv == nil && n.S == "concern" && n.HasBlock {
			if name, ok := n.arg(0).str(); ok {
				r.concerns[name] = n.Body
			}
		}
		return true
	})
	r.walk(stmts, railsScope{}, 0)
	return r.out
}

func (r *railsReader) emit(n *dslNode, method, p, recv, action string, conf model.Confidence) {
	if recv == "" || action == "" {
		recv, action = "", ""
	}
	r.out = append(r.out, Route{
		Method: method, Path: p, Handler: action, HandlerRecv: recv,
		Framework: FrameworkRails, Line: n.Line, Confidence: conf,
	})
}

// railsPathKey is a path: option: its literal, "" for nil, UnreadPart for a
// value the file computes. ok is false when there is none.
func railsPathKey(n *dslNode) (string, bool) {
	v := n.key("path")
	if v == nil {
		return "", false
	}
	if s, ok := v.str(); ok {
		return s, true
	}
	if v.S == "nil" {
		return "", true
	}
	return UnreadPart, true
}

// railsMaxDepth stops a concern that names itself.
const railsMaxDepth = 40

func (r *railsReader) walk(stmts []*dslNode, sc railsScope, depth int) {
	if depth > railsMaxDepth {
		return
	}
	for _, n := range stmts {
		switch n.Kind {
		case dslOther:
			r.walk(n.Body, sc, depth+1)
			continue
		case dslCall:
		default:
			continue
		}
		if n.Recv != nil {
			// `Rails.application.routes.draw do`, `MyEngine::Engine.routes.draw do`.
			if n.S == "draw" && n.HasBlock {
				r.walk(n.Body, sc, depth+1)
			}
			continue
		}
		switch n.S {
		case "namespace":
			name, ok := n.arg(0).str()
			if !ok {
				continue
			}
			seg, mod := name, name
			if v, ok := railsPathKey(n); ok {
				seg = v
			}
			if v, ok := n.key("module").str(); ok {
				mod = v
			}
			c := sc
			c.base = webJoin(sc.base, seg)
			if mod != "" {
				c.module = sc.module + mod + "/"
			}
			c.member, c.collection, c.inResource, c.kind, c.recv = c.base, c.base, false, "", ""
			r.walk(n.Body, c, depth+1)
		case "scope":
			c := sc
			for _, a := range n.Args {
				seg, ok := a.str()
				if !ok {
					seg = UnreadPart // a scope whose path is computed
				}
				c.base = webJoin(c.base, seg)
			}
			if v, ok := railsPathKey(n); ok {
				c.base = webJoin(c.base, v)
			}
			if v, ok := n.key("module").str(); ok && v != "" {
				c.module = sc.module + v + "/"
			}
			if v, ok := n.key("controller").str(); ok {
				c.recv, c.conv = railsController(c.module, v), false
			}
			if v := n.key("shallow"); v != nil && v.S == "true" {
				c.shallow = true
			}
			if !sc.inResource {
				c.member, c.collection = c.base, c.base
			}
			r.walk(n.Body, c, depth+1)
		case "controller":
			c := sc
			if v, ok := n.arg(0).str(); ok {
				c.recv, c.conv = railsController(sc.module, v), false
			}
			r.walk(n.Body, c, depth+1)
		case "shallow":
			c := sc
			c.shallow = true
			r.walk(n.Body, c, depth+1)
		case "resources", "resource":
			r.resource(n, sc, n.S == "resources", depth)
		case "member", "collection":
			if !n.HasBlock {
				continue
			}
			c := sc
			c.kind = n.S
			if n.S == "member" {
				c.base = sc.member
			} else {
				c.base = sc.collection
			}
			r.walk(n.Body, c, depth+1)
		case "get", "post", "put", "patch", "delete", "match":
			r.verb(n, sc)
		case "root":
			target := n.key("to")
			if target == nil {
				target = n.arg(0)
			}
			recv, action := "", ""
			if t, ok := target.str(); ok {
				if c, a, ok := strings.Cut(t, "#"); ok {
					recv, action = railsController(sc.module, c), a
				}
			}
			r.emit(n, "GET", webJoin(sc.base, "/"), recv, action, model.ConfidenceHigh)
		case "concern":
			// A template: read where a resource names it.
		case "concerns":
			for _, a := range n.Args {
				names, _ := a.words()
				for _, name := range names {
					r.walk(r.concerns[name], sc, depth+1)
				}
			}
		case "devise_for":
			r.devise(n, sc)
		case "mount":
			r.mount(n, sc)
		default:
			// constraints, defaults, with_options, authenticate, authenticated:
			// the block's routes are served under the enclosing scope.
			if n.HasBlock && !railsOpaque[n.S] {
				r.walk(n.Body, sc, depth+1)
			}
		}
	}
}

// railsActionSet reads only:/except:. known is false when one is present and
// not a literal list.
func railsActionSet(n *dslNode) (keep func(string) bool, known bool) {
	only, except := n.key("only"), n.key("except")
	onlySet, exceptSet := map[string]bool{}, map[string]bool{}
	if only != nil {
		w, ok := only.words()
		if !ok {
			return nil, false
		}
		for _, a := range w {
			onlySet[a] = true
		}
	}
	if except != nil {
		w, ok := except.words()
		if !ok {
			return nil, false
		}
		for _, a := range w {
			exceptSet[a] = true
		}
	}
	return func(a string) bool {
		return (only == nil || onlySet[a]) && !exceptSet[a]
	}, true
}

func (r *railsReader) resource(n *dslNode, sc railsScope, plural bool, depth int) {
	keep, known := railsActionSet(n)
	param := "id"
	if v, ok := n.key("param").str(); ok && v != "" {
		param = v
	}
	pathOpt, hasPath := railsPathKey(n)
	ctrlOpt, hasCtrl := n.key("controller").str()
	module := sc.module
	if v, ok := n.key("module").str(); ok && v != "" {
		module += v + "/"
	}
	shallow := sc.shallow
	if v := n.key("shallow"); v != nil && v.S == "true" {
		shallow = true
	}
	var concerns []string
	if v := n.key("concerns"); v != nil {
		concerns, _ = v.words()
	}
	for _, a := range n.Args {
		name, ok := a.str()
		if !ok {
			continue
		}
		seg := name
		if hasPath {
			seg = pathOpt
		}
		ctrl, conv := name, false
		switch {
		case hasCtrl:
			ctrl = ctrlOpt
		case !plural:
			// Rails serves a singular resource from the plural controller.
			ctrl, conv = railsPlural(name), true
		}
		recv := railsController(module, ctrl)
		coll := webJoin(sc.base, seg)
		member, nested := coll, coll
		if plural {
			memberRoot := coll
			if sc.shallow && sc.inResource {
				memberRoot = webJoin(sc.shallowBase, seg)
			}
			member = memberRoot + "/:" + param
			nested = memberRoot + "/:" + railsSingular(name) + "_" + param
		}
		conf := model.ConfidenceHigh
		if conv {
			conf = model.ConfidenceMedium
		}
		if known {
			type act struct{ action, method, p string }
			acts := []act{
				{"index", "GET", coll}, {"create", "POST", coll}, {"new", "GET", coll + "/new"},
				{"edit", "GET", member + "/edit"}, {"show", "GET", member},
				{"update", "PATCH", member}, {"update", "PUT", member}, {"destroy", "DELETE", member},
			}
			for _, a := range acts {
				if !plural && a.action == "index" || !keep(a.action) {
					continue
				}
				r.emit(n, a.method, a.p, recv, a.action, conf)
			}
		}
		c := sc
		c.base, c.module, c.recv, c.conv = nested, module, recv, conv
		c.member, c.collection, c.inResource, c.kind, c.shallow = member, coll, true, "", shallow
		if !sc.inResource {
			c.shallowBase = sc.base
		}
		for _, name := range concerns {
			r.walk(r.concerns[name], c, depth+1)
		}
		r.walk(n.Body, c, depth+1)
	}
}

func (r *railsReader) verb(n *dslNode, sc railsScope) {
	var methods []string
	conf := model.ConfidenceHigh
	if m, ok := railsVerbs[n.S]; ok {
		methods = []string{m}
	} else {
		via, ok := n.key("via").words()
		if !ok {
			// `match` with no literal via: the verbs are not in the file.
			methods, conf = []string{""}, model.ConfidenceMedium
		}
		for _, v := range via {
			if v == "all" {
				methods = []string{""}
				break
			}
			methods = append(methods, strings.ToUpper(v))
		}
	}
	type target struct {
		path  string
		to    *dslNode
		isSym bool
	}
	var targets []target
	for _, a := range n.Args {
		if p, ok := a.str(); ok {
			targets = append(targets, target{p, n.key("to"), a.Kind == dslSym})
		}
	}
	for _, kv := range n.Keys {
		// `get '/p' => 'pages#p'`
		if kv.Key != nil && kv.Key.Kind == dslStr && !kv.Key.Dyn {
			targets = append(targets, target{kv.Key.S, kv.Val, false})
		}
	}
	base := sc.base
	if sc.inResource && sc.kind == "" {
		switch on, _ := n.key("on").str(); on {
		case "member":
			base = sc.member
		case "collection":
			base = sc.collection
		}
	}
	for _, t := range targets {
		recv, action, c := "", "", conf
		ctrlOpt, hasCtrl := n.key("controller").str()
		actOpt, hasAct := n.key("action").str()
		to, hasTo := t.to.str()
		simple := t.isSym || railsSimpleWord.MatchString(t.path)
		switch {
		case hasTo && strings.Contains(to, "#"):
			ctl, act, _ := strings.Cut(to, "#")
			recv, action = railsController(sc.module, ctl), act
		case hasTo && sc.recv != "":
			recv, action = sc.recv, to // `to: :action` under a controller scope
		case t.to != nil:
			// redirect(...), a lambda, a Rack application: no controller action.
		case hasCtrl || hasAct:
			recv = sc.recv
			if hasCtrl {
				recv = railsController(sc.module, ctrlOpt)
			}
			action = actOpt
			if !hasAct && simple {
				action = t.path
			}
		case sc.recv != "" && simple:
			recv, action = sc.recv, t.path
			if sc.conv {
				c = model.ConfidenceMedium
			}
		case sc.recv == "":
			// `get 'photos/show'`: Rails reads controller/action off the path.
			if m := railsCtrlAction.FindStringSubmatch(t.path); m != nil {
				recv, action, c = railsController(sc.module, m[1]), m[2], model.ConfidenceMedium
			}
		}
		full := webJoin(base, path.Clean("/"+t.path))
		for _, m := range methods {
			r.emit(n, m, full, recv, action, c)
		}
	}
}

// railsDevise is the route set of each Devise module: path under the
// resource, verb, action. `%s` takes the module's path name.
var railsDevise = map[string][]struct{ method, name, suffix, action string }{
	"sessions": {
		{"GET", "sign_in", "", "new"}, {"POST", "sign_in", "", "create"}, {"DELETE", "sign_out", "", "destroy"},
	},
	"registrations": {
		{"GET", "cancel", "", "cancel"}, {"GET", "sign_up", "", "new"}, {"GET", "edit", "", "edit"},
		{"PATCH", "", "", "update"}, {"PUT", "", "", "update"}, {"DELETE", "", "", "destroy"}, {"POST", "", "", "create"},
	},
	"passwords": {
		{"GET", "password", "/new", "new"}, {"GET", "password", "/edit", "edit"},
		{"PATCH", "password", "", "update"}, {"PUT", "password", "", "update"}, {"POST", "password", "", "create"},
	},
	"confirmations": {
		{"GET", "confirmation", "/new", "new"}, {"GET", "confirmation", "", "show"}, {"POST", "confirmation", "", "create"},
	},
	"unlocks": {
		{"GET", "unlock", "/new", "new"}, {"GET", "unlock", "", "show"}, {"POST", "unlock", "", "create"},
	},
}

var railsDeviseOrder = []string{"sessions", "registrations", "passwords", "confirmations", "unlocks"}

// devise emits what `devise_for :users` declares. Which Devise modules a
// model enables is written in the model, not here, so only two things are
// read: the session routes (every Devise model signs in) and each module
// whose controller the call overrides, which the application then serves
// from its own controller. Every route is medium: Devise builds the paths.
func (r *railsReader) devise(n *dslNode, sc railsScope) {
	skip := map[string]bool{}
	if v := n.key("skip"); v != nil {
		w, ok := v.words()
		if !ok {
			return
		}
		for _, s := range w {
			skip[s] = true
		}
	}
	var only map[string]bool
	if v := n.key("only"); v != nil {
		w, ok := v.words()
		if !ok {
			return
		}
		only = map[string]bool{}
		for _, s := range w {
			only[s] = true
		}
	}
	if skip["all"] {
		return
	}
	names := map[string]string{}
	if v := n.key("path_names"); v != nil {
		for _, kv := range v.Keys {
			if kv.Key == nil {
				continue
			}
			if s, ok := kv.Val.str(); ok {
				names[kv.Key.S] = s
			}
		}
	}
	ctrls := map[string]string{}
	if v := n.key("controllers"); v != nil {
		for _, kv := range v.Keys {
			if kv.Key == nil {
				continue
			}
			if s, ok := kv.Val.str(); ok {
				ctrls[kv.Key.S] = s
			}
		}
	}
	for _, a := range n.Args {
		res, ok := a.str()
		if !ok {
			continue
		}
		seg := res
		if v, ok := railsPathKey(n); ok {
			seg = v
		}
		base := webJoin(sc.base, seg)
		for _, mod := range railsDeviseOrder {
			ctrl, overridden := ctrls[mod]
			if skip[mod] || only != nil && !only[mod] || mod != "sessions" && !overridden {
				continue
			}
			recv := ""
			if overridden {
				recv = railsController("", ctrl)
			}
			for _, rt := range railsDevise[mod] {
				name := rt.name
				if v, ok := names[name]; ok {
					name = v
				}
				p := base
				if name != "" {
					p = webJoin(base, name)
				}
				r.emit(n, rt.method, p+rt.suffix, recv, rt.action, model.ConfidenceMedium)
			}
		}
	}
}

// mount reads `mount App => '/path'` and `mount App, at: '/path'`. The
// mounted application answers every verb below the path, so the mount is one
// route of any method at that path, with no handler in this repository.
func (r *railsReader) mount(n *dslNode, sc railsScope) {
	at, ok := n.key("at").str()
	if !ok {
		for _, kv := range n.Keys {
			if kv.Key != nil && kv.Key.Kind == dslName {
				at, ok = kv.Val.str()
			}
		}
	}
	if !ok {
		return
	}
	r.out = append(r.out, Route{
		Method: "", Path: webJoin(sc.base, at), Framework: FrameworkRails,
		Line: n.Line, Confidence: model.ConfidenceMedium,
	})
}

// railsPlural pluralises a resource name the way Rails' inflector does for
// regular nouns. Irregular nouns are not known, which is why a controller
// named this way is medium confidence.
func railsPlural(s string) string {
	switch {
	case s == "":
		return s
	case strings.HasSuffix(s, "s") || strings.HasSuffix(s, "x") || strings.HasSuffix(s, "z") ||
		strings.HasSuffix(s, "ch") || strings.HasSuffix(s, "sh"):
		return s + "es"
	case strings.HasSuffix(s, "y") && len(s) > 1 && !strings.ContainsRune("aeiou", rune(s[len(s)-2])):
		return s[:len(s)-1] + "ies"
	}
	return s + "s"
}
