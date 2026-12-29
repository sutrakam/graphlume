package security

import (
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// Errors returned by ValidatePath. They are sentinels so a caller can tell an
// attack apart from a typo — an MCP server may want to log the first loudly and
// the second not at all.
var (
	ErrEmptyPath    = errors.New("security: empty path")
	ErrAbsolutePath = errors.New("security: absolute paths are not accepted")
	ErrOutsideRoot  = errors.New("security: path escapes the repository root")
	ErrBadRoot      = errors.New("security: repository root is unusable")
	// ErrAmbiguousPath is a path whose name is not the file it opens on some
	// file system: a ':' stream suffix or a NAME~<digit> short-name component.
	ErrAmbiguousPath = errors.New("security: path names a data stream or a short name")
)

// sensitiveNames are files whose entire content is a credential. Matching is on
// the base name, lower-cased.
//
//nolint:dupl // a list of names that only looks like another list
var sensitiveNames = map[string]bool{
	".env": true, ".envrc": true,
	"credentials": true, "credential": true, "credentials.json": true,
	"id_rsa": true, "id_dsa": true, "id_ecdsa": true, "id_ed25519": true,
	".npmrc": true, ".netrc": true, "_netrc": true, ".pgpass": true,
	".htpasswd": true, ".git-credentials": true, ".dockercfg": true,
	".pypirc": true, ".boto": true, ".s3cfg": true,
	"kubeconfig": true, ".kubeconfig": true,
	"secrets.yml": true, "secrets.yaml": true, "secrets.json": true,
	"secring.gpg": true, "service-account.json": true,
	"terraform.tfvars": true, "terraform.tfvars.json": true,
	"master.key": true, "credentials.yml.enc": true,
	// Local secret stores of common tools: worker dev variables, package
	// registry auth, build-tool properties that routinely carry signing and
	// repository passwords, Terraform and Vault tokens, Flask environment.
	".dev.vars": true, ".yarnrc.yml": true,
	"gradle.properties": true, "local.properties": true,
	"credentials.tfrc.json": true, ".terraformrc": true, ".vault-token": true,
	".flaskenv": true,
	// What was typed at a prompt, passwords and tokens included.
	".bash_history": true, ".zsh_history": true, ".sh_history": true, ".ash_history": true,
	".python_history": true, ".node_repl_history": true, ".irb_history": true,
	".mysql_history": true, ".psql_history": true, ".sqlite_history": true, ".rediscli_history": true,
	".lesshst": true, "fish_history": true, "consolehost_history.txt": true,
}

// sensitivePathSuffixes are credential files whose base name alone is too
// common to refuse (config.json), so they are matched with their directory.
// Each entry is lower-case and starts with "/" so it matches a whole segment;
// the path is checked with a leading "/" added.
var sensitivePathSuffixes = []string{
	"/.docker/config.json",
}

// sensitiveExts are extensions that carry key material.
//
// .pem is here even though a .pem may hold a public certificate: the name does
// not say which, and guessing wrong in the permissive direction leaks a private
// key. .crt, .cer and .pub are deliberately ABSENT — they are public by
// definition, and suppressing them would hide real architecture (which CA signs
// what, which host key is pinned) for no protection at all.
var sensitiveExts = []string{
	".pem", ".key", ".p12", ".pfx", ".jks", ".keystore", ".ppk",
	".gpg", ".asc", ".kdbx", ".tfvars",
	// A VPN profile usually embeds its client key and certificate inline.
	".ovpn",
	// Terraform state holds every attribute of every managed resource as
	// plain JSON, generated secrets included, whatever the configuration that
	// produced it looked like.
	".tfstate", ".tfstate.backup",
}

// sensitiveDirs are directory components under which everything is suspect.
var sensitiveDirs = map[string]bool{
	"secrets": true, ".secrets": true, ".ssh": true, ".gnupg": true,
	".aws": true, ".gcloud": true, ".azure": true,
}

// publicSuffixes are the public halves of key material: a public key, a
// certificate or a signing request. Neither classifier ever refuses one.
var publicSuffixes = []string{".cer", ".crt", ".csr", ".pub"}

func hasPublicSuffix(base string) bool {
	for _, ext := range publicSuffixes {
		if strings.HasSuffix(base, ext) {
			return true
		}
	}
	return false
}

// secretBearingFamilies are base-name globs (path.Match) that
// IsSecretBearingPath refuses whatever their suffix: every environment file,
// templates included (.env, .env.example, app.env.sample), SSH identities,
// and credentials, secrets and service-account files of any format.
var secretBearingFamilies = []string{
	"*.env", "*.env.*", ".env-*", ".env_*",
	"credentials.*",
	"id_dsa*", "id_ecdsa*", "id_ed25519*", "id_rsa*",
	"secrets.*", "service-account*.json",
}

// envExampleSuffixes mark the placeholder twins of a secret file.
//
// .env.example is committed on purpose: it documents WHICH environment
// variables exist, with dummy values. That is exactly the "existence and
// location, not value" answer this package is trying to produce, so suppressing
// it would discard the one artefact that is already safe. Content redaction
// still runs over it, so a real secret checked into .env.example is still
// caught by pattern.
var envExampleSuffixes = []string{
	".example", ".sample", ".template", ".dist",
}

// IsSensitivePath reports whether a path's content should be suppressed
// wholesale rather than pattern-matched.
//
// Pattern matching is the wrong tool for these files. In a .env or an id_rsa
// every line is credential material; a detector that catches nine lines out of
// ten has still leaked. Classifying by path is a cheap, total answer for the
// cases where it applies.
func IsSensitivePath(path string) bool {
	p := strings.ToLower(strings.ReplaceAll(path, `\`, "/"))
	if p == "" {
		return false
	}
	base := p
	if i := strings.LastIndexByte(p, '/'); i >= 0 {
		base = p[i+1:]
	}

	// Public counterparts first: id_rsa.pub is a public key and cert.crt is a
	// certificate. Both are safe, and both sit next to files that are not.
	if hasPublicSuffix(base) {
		return false
	}
	if isEnvExample(base) {
		return false
	}

	if sensitiveNames[base] {
		return true
	}
	for _, suffix := range sensitivePathSuffixes {
		if strings.HasSuffix("/"+p, suffix) {
			return true
		}
	}
	if base == ".env" || strings.HasPrefix(base, ".env.") || strings.HasSuffix(base, ".env") {
		return true // .env.production, staging.env
	}
	if strings.Contains(base, ".env.") && !hasEnvSourceExt(base) {
		return true // prod.env.local, prod.env.template.real
	}
	for _, ext := range sensitiveExts {
		if strings.HasSuffix(base, ext) {
			return true
		}
	}
	for _, seg := range strings.Split(p, "/") {
		if sensitiveDirs[seg] {
			return true
		}
	}
	return false
}

// IsSecretBearingPath reports whether a file must never be OFFERED at all: not
// listed in a context pack, not excerpted, not downloaded from the UI.
//
// It is wider than IsSensitivePath on purpose. IsSensitivePath decides whether
// content is suppressed wholesale or pattern-matched, and it lets an
// environment template (.env.example) through because its usual content is
// dummy values. A context pack is a different question: what an agent should
// be handed to read for a task. An environment file of any flavour holds the
// deployment's settings and, in practice, real values copied into a template
// often enough that "it is only an example" is not a safe assumption to ship.
// So every member of the env family, every key or keystore, SSH identity and
// credentials file is left out of what GraphLume offers, whatever its suffix.
func IsSecretBearingPath(file string) bool {
	if IsSensitivePath(file) {
		return true
	}
	p := strings.ToLower(strings.ReplaceAll(file, `\`, "/"))
	if p == "" {
		return false
	}
	base := p
	if i := strings.LastIndexByte(p, '/'); i >= 0 {
		base = p[i+1:]
	}
	if hasPublicSuffix(base) {
		return false // public halves stay visible, as in IsSensitivePath
	}
	for _, family := range secretBearingFamilies {
		if ok, _ := path.Match(family, base); ok {
			return true
		}
	}
	for _, ext := range sensitiveExts {
		// key.pem.example, server.key.sample: a key someone called an example
		// is still a key (see isEnvExample).
		if strings.Contains(base, ext+".") {
			return true
		}
	}
	return false
}

// envSourceExts are source-code extensions. A name such as config.env.ts is a
// module that reads the environment, not an environment file, so it is
// pattern-matched rather than suppressed. The list covers the languages the
// indexer parses plus common component and script formats; it lives here, not
// in the parse layer, so this package keeps no dependency on the parsers.
//
//nolint:dupl // a list of extensions that only looks like another list
var envSourceExts = map[string]bool{
	".go": true, ".py": true, ".pyi": true, ".rb": true, ".php": true, ".lua": true, ".pl": true, ".pm": true,
	".js": true, ".jsx": true, ".mjs": true, ".cjs": true,
	".ts": true, ".tsx": true, ".mts": true, ".cts": true,
	".vue": true, ".svelte": true, ".astro": true,
	".java": true, ".kt": true, ".kts": true, ".scala": true, ".groovy": true, ".clj": true,
	".cs": true, ".fs": true, ".vb": true,
	".rs": true, ".swift": true, ".m": true, ".mm": true, ".dart": true, ".zig": true,
	".c": true, ".h": true, ".cc": true, ".cpp": true, ".cxx": true, ".hpp": true, ".hh": true,
	".ex": true, ".exs": true, ".erl": true, ".hs": true, ".ml": true, ".r": true, ".jl": true,
	".sh": true, ".bash": true, ".zsh": true, ".ps1": true,
}

func hasEnvSourceExt(base string) bool {
	return envSourceExts[path.Ext(base)]
}

func isEnvExample(base string) bool {
	for _, s := range envExampleSuffixes {
		if strings.HasSuffix(base, s) {
			return true
		}
	}
	return false
}

// ValidatePath resolves requested against repoRoot and refuses anything that
// escapes it, returning the cleaned absolute path.
//
// This is a real attack surface, not a formality. MCP tools take path arguments
// from an agent, and an agent's arguments are derived from content it read —
// an issue description, a README, a code comment in a cloned repository. Any of
// those can be attacker-influenced, so "../../../../.ssh/id_rsa" arrives here
// as an ordinary-looking tool call.
//
// Three escapes are handled:
//
//	absolute paths     /etc/passwd, C:\Windows, and drive-relative C:foo
//	dot-dot            ../../etc/passwd, a/../../etc/passwd
//	symlinks           a link inside the repo pointing anywhere outside it
//
// Names that open something other than what they say are refused too
// (ErrAmbiguousPath): a data stream suffix (notes.txt:x) and a short-name
// component (SECRET~1.ENV). See hasAmbiguousName.
//
// The symlink case is why both sides are passed through EvalSymlinks. Comparing
// a resolved target against an UNRESOLVED root is the classic bug: on macOS
// /tmp is a symlink to /private/tmp, so a root of /tmp/repo resolves to
// /private/tmp/repo and a naive prefix test rejects every legitimate path in
// the repository — or, with the operands the other way round, accepts paths
// outside it. Both sides are evaluated, and the comparison is done with
// filepath.Rel so separators and case are handled by the standard library.
//
// A path that does not exist yet is NOT an error: existence is the caller's
// business (its os.Open will say so), while containment is ours. The deepest
// existing ancestor is resolved and checked, so a non-existent path under a
// symlinked-out directory is still rejected.
func ValidatePath(repoRoot, requested string) (string, error) {
	if strings.TrimSpace(requested) == "" {
		return "", ErrEmptyPath
	}
	if strings.ContainsRune(requested, 0) {
		// A NUL truncates the path in any syscall that sees it, so "a.txt\x00/../.."
		// can mean two different things to two different layers.
		return "", fmt.Errorf("%w: NUL byte in path", ErrOutsideRoot)
	}
	if filepath.IsAbs(requested) || filepath.VolumeName(requested) != "" ||
		strings.HasPrefix(requested, "/") || strings.HasPrefix(requested, `\`) ||
		hasDriveLetter(requested) {
		return "", fmt.Errorf("%w: %q", ErrAbsolutePath, requested)
	}
	if hasAmbiguousName(requested) {
		return "", fmt.Errorf("%w: %q", ErrAmbiguousPath, requested)
	}

	rel := filepath.Clean(filepath.FromSlash(requested))
	if rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return "", fmt.Errorf("%w: %q", ErrOutsideRoot, requested)
	}

	root, err := filepath.Abs(repoRoot)
	if err != nil {
		return "", fmt.Errorf("%w: %q: %w", ErrBadRoot, repoRoot, err)
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		return "", fmt.Errorf("%w: %q: %w", ErrBadRoot, repoRoot, err)
	}

	joined := filepath.Join(root, rel)
	resolved, err := resolveExisting(joined)
	if err != nil {
		return "", fmt.Errorf("%w: %q: %w", ErrOutsideRoot, requested, err)
	}
	if !within(root, resolved) {
		return "", fmt.Errorf("%w: %q", ErrOutsideRoot, requested)
	}
	return resolved, nil
}

// hasDriveLetter reports a Windows drive prefix ("C:\\x", "C:/x", "C:x") on
// every OS. filepath.VolumeName recognises one only on Windows, but the path
// arrives from a client, and a client on Windows talking to a server on Unix
// sends exactly that. Refusing it everywhere keeps the answer the same
// whichever machine serves it.
func hasDriveLetter(p string) bool {
	if len(p) < 2 || p[1] != ':' {
		return false
	}
	c := p[0] | 0x20
	return c >= 'a' && c <= 'z'
}

// hasAmbiguousName reports a path whose name is not the file it opens on
// Windows: a ':' after the volume (the volume itself is refused earlier) names
// an NTFS alternate data stream, so "notes.txt:x" or ".env::$DATA" reads a
// stream the name-based classifiers never see; and a component holding
// '~' followed by a digit can be an 8.3 short name, so SECRET~1.ENV opens a
// file whose long name is the one the sensitivity rules know. Both are refused
// on every OS, like hasDriveLetter, so the answer does not depend on the
// machine serving it.
func hasAmbiguousName(p string) bool {
	if strings.ContainsRune(p, ':') {
		return true
	}
	for i := 0; i+1 < len(p); i++ {
		if p[i] == '~' && p[i+1] >= '0' && p[i+1] <= '9' {
			return true
		}
	}
	return false
}

// resolveExisting evaluates symlinks as far down the path as it can, then
// re-attaches the components that do not exist yet. Every existing component is
// therefore resolved — which is what matters, since only an existing component
// can be a symlink.
func resolveExisting(path string) (string, error) {
	const maxDanglingHops = 40 // same order as the OS's own symlink-loop limit
	rest := ""
	cur := path
	hops := 0
	for {
		resolved, err := filepath.EvalSymlinks(cur)
		if err == nil {
			if rest == "" {
				return resolved, nil
			}
			return filepath.Join(resolved, rest), nil
		}
		if !os.IsNotExist(err) {
			return "", err
		}
		// EvalSymlinks reports NotExist both for a missing component and for a
		// symlink whose target is missing (a dangling link). Stripping a dangling
		// link as if it were a plain missing name would let it vouch for itself:
		// "repo/link" -> "/outside/new" would validate as "repo/link", and a
		// later create-or-write through it would land outside the root. So a
		// component that exists as a symlink is followed to its target instead,
		// and the caller's containment check judges where that target is.
		if target, ok := danglingTarget(cur); ok {
			if hops++; hops > maxDanglingHops {
				return "", fmt.Errorf("too many levels of dangling symlinks at %q", cur)
			}
			cur = target
			continue
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return "", err // reached the filesystem root without finding anything
		}
		rest = filepath.Join(filepath.Base(cur), rest)
		cur = parent
	}
}

// danglingTarget returns where the symlink at p points, as an absolute path,
// when p exists as a symlink. The link's directory is resolved first so a
// relative target containing ".." is interpreted against the real directory.
func danglingTarget(p string) (string, bool) {
	info, err := os.Lstat(p)
	if err != nil || info.Mode()&os.ModeSymlink == 0 {
		return "", false
	}
	target, err := os.Readlink(p)
	if err != nil {
		return "", false
	}
	if filepath.IsAbs(target) {
		return filepath.Clean(target), true
	}
	dir, err := filepath.EvalSymlinks(filepath.Dir(p))
	if err != nil {
		return "", false
	}
	return filepath.Join(dir, target), true
}

// within reports whether p is root or lives underneath it. filepath.Rel does
// the separator and cleaning work; anything that has to climb out shows up as a
// leading "..", and an unrelated volume returns an error. Both fail closed.
func within(root, p string) bool {
	r, err := filepath.Rel(root, p)
	if err != nil {
		return false
	}
	return r == "." || (r != ".." && !strings.HasPrefix(r, ".."+string(os.PathSeparator)))
}
