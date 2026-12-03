package api

import (
	"github.com/satyendrakumarsingh/graphlume/internal/relazy"
	"strings"
	"unicode"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// Gateway route tables.
//
// An API gateway forwards a request by a table, not by a call: an entry like
//
//	{Prefix: "/api/users", ServiceName: "user-service", BaseURL: cfg.UserServiceURL}
//
// sends every request under /api/users to user-service through one reverse
// proxy. No line of code names /api/users/{id}, so the call graph alone has no
// edge from the gateway to the service that answers. Each entry is read here
// as an outbound call to its prefix, carrying the service it names, and
// registry.BindClientCalls binds it to every route under that prefix that the
// named service declares — and to nothing when the service or the routes are
// not in this repository.
//
// Read from Go composite literals, one entry per innermost brace pair, when
// the entry states both a path prefix and an upstream: a service name as a
// string, or a base URL whose identifier names a service
// (`cfg.UserServiceURL` -> user-service). An entry missing either says
// nothing about where requests go and is skipped.

// ClientGateway is a gateway route-table entry.
const ClientGateway Client = "gateway"

var (
	goBraceBlock    = relazy.New(`\{[^{}]*\}`)
	goGatewayPrefix = relazy.New(`\b(?:Prefix|PathPrefix|Path|Route|Match)\s*:\s*"(/[^"\s]*)"`)
	// A key that can only mean the upstream, and a key that may: `Name:` is
	// taken only when its value reads like a deployable (user-service).
	goGatewayService = relazy.New(`\b(?:ServiceName|Service|Upstream|Backend)\s*:\s*"([A-Za-z][A-Za-z0-9._-]*)"`)
	goGatewayName    = relazy.New(`\b(?:Name|Target)\s*:\s*"([A-Za-z][A-Za-z0-9._-]*(?:-service|-svc|-api|_service))"`)
	goGatewayURL     = relazy.New(`\b(?:BaseURL|BaseUrl|URL|Url|Target|Upstream|Addr|Host)\s*:\s*(?:[A-Za-z_]\w*\.)*([A-Z][A-Za-z0-9]*?)(?:URL|Url|Addr|Host)\b`)
)

func extractGoGatewayRoutes(src string) []Call {
	if !strings.Contains(src, "Prefix") && !strings.Contains(src, "Path") && !strings.Contains(src, "Route") {
		return nil
	}
	var out []Call
	for _, loc := range goBraceBlock.FindAllStringIndex(src, -1) {
		block := src[loc[0]:loc[1]]
		p := goGatewayPrefix.FindStringSubmatchIndex(block)
		if p == nil {
			continue
		}
		upstream := ""
		if m := goGatewayService.FindStringSubmatch(block); m != nil {
			upstream = m[1]
		} else if m := goGatewayName.FindStringSubmatch(block); m != nil {
			upstream = m[1]
		} else if m := goGatewayURL.FindStringSubmatch(block); m != nil {
			upstream = kebab(m[1])
		}
		if upstream == "" {
			continue
		}
		prefix := block[p[2]:p[3]]
		line := 1 + strings.Count(src[:loc[0]+p[0]], "\n")
		out = append(out, Call{
			Path: prefix, Client: ClientGateway, Upstream: upstream,
			Line: line, Confidence: model.ConfidenceMedium,
		})
	}
	return out
}

// kebab turns an identifier into the name a deployable usually has:
// UserService -> user-service, NotificationSvc -> notification-svc.
func kebab(s string) string {
	var b strings.Builder
	for i, r := range s {
		if unicode.IsUpper(r) {
			if i > 0 {
				b.WriteByte('-')
			}
			b.WriteRune(unicode.ToLower(r))
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}
