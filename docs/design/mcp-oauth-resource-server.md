# MCP OAuth 2.1 resource server (design note)

## Status

Deferred (final review section 3.3). Not started until a trigger below fires.
No code accompanies this note.

## Trigger (any one)

- A supported shared team server.
- Users ask for a header-less remote client (ChatGPT) without the W1 path-token opt-in.
- An enterprise asks for SSO-bound access.

## Shape

- GraphLume is a resource server only, never an authorization server.
- Access tokens are JWTs validated locally against the IdP's JWKS: `iss` must match; `aud` must equal the canonical server URI (strict compare); `exp` and `nbf` with 60 s of skew; the required scope present.
- RFC 7662 introspection only if a deployment asks for it.
- No token passthrough: a token is never forwarded to anything.
- A token is never accepted in a path or a query string.
- Logs carry `sub` and a token hash only.

## SDK pieces (verified in go-sdk v1.8.0, `go.mod:11`, `auth/auth.go`)

- `type TokenVerifier func(ctx context.Context, token string, req *http.Request) (*TokenInfo, error)` (line 41).
- `auth.RequireBearerToken(verifier TokenVerifier, opts *RequireBearerTokenOptions) func(http.Handler) http.Handler` (line 97), with `RequireBearerTokenOptions{ResourceMetadataURL, Scopes, AllowMissingExpiration, ClockSkew}` (line 44).
- `auth.TokenInfoFromContext(ctx)` reads the verified token in handlers.
- `auth.ProtectedResourceMetadataHandler(*oauthex.ProtectedResourceMetadata) http.Handler` (line 188).
- `github.com/golang-jwt/jwt/v5` v5.3.1 is already in `go.sum`.
- JWKS fetch and cache: in-house (about 150 lines), or `coreos/go-oidc`, which is not in the module graph; measure its transitive size before choosing it.

## Flags

- `serve --http ... --oauth-issuer URL --oauth-audience URL [--oauth-scopes graphlume:read]`.
- Mutually exclusive with `--tokens-file`.
- Refused on a non-HTTPS public base URL unless the Host is loopback.

## Discovery

Serve `/.well-known/oauth-protected-resource`, and the path-suffixed variant RFC 9728 section 3.1 defines for `/mcp`. A 401 carries `WWW-Authenticate: Bearer resource_metadata="..."`.

## Authorisation

Map `sub` and token scopes onto the existing team scopes (`internal/mcp/scope.go`, `Server.ScopedAs` and `config.MCPProfile`), so the tool filter and permissions are the ones a tokens file gives today.

## Egress

This mode reaches the identity provider (JWKS fetch). When built, add it to `docs/operations/egress.md` as an opt-in row, started by the `--oauth-*` flags.

## Tests

- A loopback test IdP that signs JWTs with a generated key and serves JWKS.
- Wrong `aud`: 401.
- Expired token: 401.
- Missing scope: 403 `insufficient_scope` with `resource_metadata`.
- Token in the path or query: 401.
- The protected-resource metadata document has the shape RFC 9728 requires.
- Then one manual interop run against a development IdP tenant.

## Effort and risk

M effort, medium risk. A security review before shipping.
