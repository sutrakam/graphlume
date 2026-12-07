package multirepo

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/security"
	"gopkg.in/yaml.v3"
)

// Member is one repository in the system, as handed to a [Federator].
//
// Source is nil when the caller could not open this member's index, and
// Unavailable then says why. That combination is a first-class input rather
// than an error the caller should have returned: a system graph that drops a
// member it could not read reports a smaller system than the one that exists,
// and reads as completeness. The member appears in the output either way.
type Member struct {
	// Name is how the member is identified in every line of the report. It is
	// operator-supplied because a directory name is not a service name, and
	// because two checkouts of the same repository at different revisions are a
	// legitimate thing to federate.
	Name string

	// IndexPath is the database this member was read from, carried so the
	// report can name the file somebody has to go and rebuild.
	IndexPath string

	// Source reads the member's committed run. Nil when unavailable.
	Source MemberSource

	// RunID is the committed run inside that index.
	RunID int64

	// Unavailable is the reason Source is nil, written for the person who has
	// to fix it. Empty when the member opened.
	Unavailable string
}

// Available reports whether this member contributed any facts.
func (m Member) Available() bool { return m.Source != nil && m.Unavailable == "" }

// EstateFile is the on-disk list of member repositories.
//
// WHY A FILE AND NOT ONLY FLAGS. The member list is a property of the ESTATE,
// not of an invocation: it is the same for everyone on the team, it changes
// when a service is added or retired, and it is exactly the kind of thing that
// should be reviewed in a pull request. Retyping eight --member flags is how a
// member silently goes missing, and a missing member is the precise failure
// this report exists to prevent. --member survives for the ad-hoc two-repo
// question, which is the other real case.
//
// WHY NOT .graphlume.yml. That file is per-repository indexing configuration
// owned by internal/config, and the estate is not a property of any one of its
// members — putting it there would mean N copies that drift.
type EstateFile struct {
	// Members are listed in file order; the report sorts by name regardless, so
	// the order here is documentation rather than semantics.
	Members []EstateMember `yaml:"members"`
}

// EstateMember is one entry in an [EstateFile].
type EstateMember struct {
	Name string `yaml:"name"`
	// Index is the path to that repository's index database, absolute or
	// relative to the estate file itself. Relative to the FILE and not to the
	// working directory, so `graphlume system --members ../estate.yml` means the
	// same thing from every directory. In an estate a repository's own config
	// names, it must be relative and stay inside that repository
	// ([LoadRepoEstate]).
	Index string `yaml:"index"`
}

// LoadEstate reads and validates an estate file.
//
// Strict about two things, because both are silent-wrong-answer generators: an
// entry missing a name or an index path is refused rather than defaulted, and a
// duplicate name is refused rather than last-one-wins. Two members sharing a
// name would make every "which repository breaks" line ambiguous, which is the
// one property the output cannot lose.
func LoadEstate(path string) ([]EstateMember, error) {
	members, err := readEstate(path)
	if err != nil {
		return nil, err
	}
	dir := filepath.Dir(path)
	for i, m := range members {
		idx := m.Index
		if !filepath.IsAbs(idx) {
			idx = filepath.Join(dir, idx)
		}
		members[i].Index = filepath.Clean(idx)
	}
	sort.Slice(members, func(i, j int) bool { return members[i].Name < members[j].Name })
	return members, nil
}

// LoadRepoEstate is [LoadEstate] for an estate file that a repository's own
// configuration named (estate: or policy.contracts.estate in .graphlume.yml).
//
// WHY MEMBERS ARE CONTAINED TOO. The caller already keeps the estate FILE
// inside the repository, but the file is repository content as well, and every
// member it lists is opened and read: its routes, calls and symbols reach the
// agent, a PR comment or SARIF. A cloned repository listing
// `index: /home/me/other/.graphlume/index.db` or `../other` would otherwise
// read out another repository on the machine. So each member's index path must
// be relative, and must stay inside root lexically and once symlinks are
// resolved; anything else is a [*MemberOutsideRepoError].
//
// An estate the user names themselves (serve --estate, estate: in user config,
// system --members) is not held to this and is read with [LoadEstate].
//
// A member named by its repository directory is read from that directory's
// .graphlume/index.db, which this function does not derive; the caller checks
// the final paths with [CheckMembersInside].
func LoadRepoEstate(path, root string) ([]EstateMember, error) {
	members, err := readEstate(path)
	if err != nil {
		return nil, err
	}
	realRoot, err := realPath(root)
	if err != nil {
		return nil, fmt.Errorf("multirepo: resolve repository root %s: %w", root, err)
	}
	realDir, err := realPath(filepath.Dir(path))
	if err != nil {
		return nil, fmt.Errorf("multirepo: resolve estate file %s: %w", path, err)
	}
	for i, m := range members {
		if isAbsLike(m.Index) {
			return nil, &MemberOutsideRepoError{Estate: path, Member: m.Name, Index: m.Index,
				Reason: "is absolute, and a member outside the repository is refused; " +
					"write it relative to the estate file"}
		}
		joined := filepath.Join(realDir, filepath.FromSlash(m.Index))
		if err := indexInside(path, realRoot, m.Name, m.Index, joined); err != nil {
			return nil, err
		}
		members[i].Index = joined
	}
	sort.Slice(members, func(i, j int) bool { return members[i].Name < members[j].Name })
	return members, nil
}

// CheckMembersInside checks that every member's index, an absolute path,
// resolves inside root once symlinks are resolved. It is the second half of
// [LoadRepoEstate], run on the paths that are actually opened.
func CheckMembersInside(estate, root string, members []EstateMember) error {
	realRoot, err := realPath(root)
	if err != nil {
		return fmt.Errorf("multirepo: resolve repository root %s: %w", root, err)
	}
	for _, m := range members {
		if err := indexInside(estate, realRoot, m.Name, m.Index, m.Index); err != nil {
			return err
		}
	}
	return nil
}

// MemberOutsideRepoError is a member of a repository-named estate whose index
// is not inside that repository.
type MemberOutsideRepoError struct {
	Estate string // the estate file
	Member string // the member's name
	Index  string // the index path as written, or as derived
	Reason string
}

func (e *MemberOutsideRepoError) Error() string {
	return fmt.Sprintf("multirepo: %s: member %q: index %q %s; an estate named by a repository's "+
		"own configuration may only read indexes inside that repository", e.Estate, e.Member, e.Index, e.Reason)
}

// indexInside reports, as a *MemberOutsideRepoError, an index path (abs)
// that leaves realRoot lexically or through a symlink. written is the path as
// the estate gave it, for the message.
func indexInside(estate, realRoot, member, written, abs string) error {
	rel, err := filepath.Rel(realRoot, filepath.Clean(abs))
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return &MemberOutsideRepoError{Estate: estate, Member: member, Index: written,
			Reason: "is outside the repository"}
	}
	// ValidatePath resolves every existing component, so a symlink anywhere
	// on the way (a member directory, its .graphlume, the database itself)
	// is followed and judged by where it lands. A path that does not exist
	// yet is fine here: the member is then reported as unavailable.
	if _, err := security.ValidatePath(realRoot, rel); err != nil {
		return &MemberOutsideRepoError{Estate: estate, Member: member, Index: written,
			Reason: "resolves outside the repository through a symlink"}
	}
	return nil
}

// realPath is path made absolute with every symlink resolved, so it compares
// with other resolved paths (on macOS the temporary directory is a symlink).
func realPath(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(abs)
}

// isAbsLike reports an absolute path on this OS or any OS: a rooted path, a
// UNC path or a drive letter, so a Windows path in a file read on Unix (or the
// reverse) is not taken for a relative one.
func isAbsLike(p string) bool {
	if filepath.IsAbs(p) || filepath.VolumeName(p) != "" ||
		strings.HasPrefix(p, "/") || strings.HasPrefix(p, `\`) {
		return true
	}
	if len(p) >= 2 && p[1] == ':' {
		c := p[0] | 0x20
		return c >= 'a' && c <= 'z'
	}
	return false
}

// maxEstateBytes bounds an estate file. One lists repositories by name and
// index path, a few hundred bytes each; a megabyte is thousands of members.
const maxEstateBytes = 1 << 20

// readEstateBytes reads an estate file, which can sit in a checkout and so be
// a committed link to a device or a pipe: anything but a regular file within
// maxEstateBytes is an error rather than a read that never ends.
func readEstateBytes(path string) ([]byte, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("not a regular file")
	}
	f, err := os.Open(path) //nolint:gosec // path is operator-supplied or contained by the caller
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	raw, err := io.ReadAll(io.LimitReader(f, maxEstateBytes+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > maxEstateBytes {
		return nil, fmt.Errorf("larger than %d bytes", maxEstateBytes)
	}
	return raw, nil
}

// readEstate reads and validates an estate file, returning its members in file
// order with their index paths as written (trimmed, not resolved).
func readEstate(path string) ([]EstateMember, error) {
	raw, err := readEstateBytes(path)
	if err != nil {
		return nil, fmt.Errorf("multirepo: read estate file %s: %w", path, err)
	}
	var f EstateFile
	if err := yaml.Unmarshal(raw, &f); err != nil {
		return nil, fmt.Errorf("multirepo: parse estate file %s: %w", path, err)
	}
	if len(f.Members) == 0 {
		return nil, fmt.Errorf(
			"multirepo: %s lists no members under 'members:' — a system graph of "+
				"nothing is not a shorter answer, it is a wrong one", path)
	}

	seen := map[string]int{}
	out := make([]EstateMember, 0, len(f.Members))
	for i, m := range f.Members {
		name := strings.TrimSpace(m.Name)
		idx := strings.TrimSpace(m.Index)
		if name == "" {
			return nil, fmt.Errorf("multirepo: %s: member %d has no name", path, i+1)
		}
		if idx == "" {
			return nil, fmt.Errorf("multirepo: %s: member %q has no index path", path, name)
		}
		if prev, dup := seen[name]; dup {
			return nil, fmt.Errorf(
				"multirepo: %s: two members are both named %q (entries %d and %d); "+
					"names identify repositories in every line of the report and must be distinct",
				path, name, prev, i+1)
		}
		seen[name] = i + 1
		out = append(out, EstateMember{Name: name, Index: idx})
	}
	return out, nil
}

// ParseMemberFlag reads one `--member name=path` value.
//
// Split on the FIRST '=' only: a Windows path or a query-ish filename can
// contain another, and a name cannot.
func ParseMemberFlag(raw string) (EstateMember, error) {
	name, path, ok := strings.Cut(raw, "=")
	name, path = strings.TrimSpace(name), strings.TrimSpace(path)
	if !ok || name == "" || path == "" {
		return EstateMember{}, fmt.Errorf(
			"--member %q is not name=path (for example: --member orders-api=../orders-api/.graphlume/index.db)",
			raw)
	}
	return EstateMember{Name: name, Index: path}, nil
}
