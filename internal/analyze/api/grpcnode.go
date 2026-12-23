package api

import "strings"

// GRPCNodeHandler is one entry of a Node gRPC server's implementation map:
// `server.addService(pkg.CurrencyService.service, { convert, charge: X.charge.bind(this) })`.
type GRPCNodeHandler struct {
	Service string // CurrencyService
	Key     string // the rpc as the map spells it: convert, Charge
	Handler string // the function's name: convert, charge
	Line    int
}

// GRPCNodeHandlers reads the addService calls of a JS/TS file.
func GRPCNodeHandlers(src []byte) []GRPCNodeHandler {
	s := string(src)
	if !strings.Contains(s, "addService") {
		return nil
	}
	v := newCodeView(s, scanJS)
	var out []GRPCNodeHandler
	for _, c := range v.allCalls() {
		if c.Name != "addService" || len(c.Args) != 2 {
			continue
		}
		def := strings.TrimSpace(v.arg(c.Args[0]))
		def = strings.TrimSuffix(def, ".service")
		if !jsIdentPath.MatchString(def) {
			continue
		}
		svc := lastIdent(def)
		obj := c.Args[1]
		if v.code[obj.Start] != '{' {
			continue
		}
		for _, kv := range v.splitArgs(obj.Start+1, obj.End-1) {
			text := strings.TrimSpace(v.arg(kv))
			key, val, found := strings.Cut(text, ":")
			key, val = strings.Trim(strings.TrimSpace(key), `'"`), strings.TrimSpace(val)
			if !found {
				val = key // shorthand: { convert }
			}
			if i := strings.Index(val, ".bind("); i > 0 {
				val = val[:i]
			}
			if !jsIdentPath.MatchString(key) || strings.Contains(key, ".") || !jsIdentPath.MatchString(val) {
				continue
			}
			out = append(out, GRPCNodeHandler{Service: svc, Key: key, Handler: lastIdent(val), Line: v.line(kv.Start)})
		}
	}
	return out
}
