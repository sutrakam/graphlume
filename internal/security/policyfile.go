package security

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// The OS policy file is the administrator's lock: restrictions (see
// Restrictions) that nothing a user, a shell or a repository says can relax.
//
//	{
//	  "allow_network_downloads": false,
//	  "allowed_model_sha256": ["<sha256>"],
//	  "allowed_model_hosts": ["mirror.corp.example"],
//	  "enforce_audit_redaction": true,
//	  "allow_repo_build": false
//	}
//
// It lives where only an administrator can write: /etc/graphlume/policy.json,
// root-owned and not group- or world-writable (nor is its directory), or
// %ProgramData%\GraphLume\policy.json, owned by and writable only by
// Administrators or SYSTEM. A file that fails that check, or does not parse,
// or names a key this build does not know, is refused as a whole and
// reported by `graphlume doctor`: it is never half-applied.

// ErrPolicyRefused means the policy file exists but was not applied.
var ErrPolicyRefused = errors.New("policy file refused")

// maxPolicyBytes bounds the policy file. A real one is a few hundred bytes.
const maxPolicyBytes = 64 << 10

// PolicyFile is the result of reading the OS policy file.
type PolicyFile struct {
	// Path is where the file was looked for.
	Path string `json:"path"`
	// Found means a file exists at Path.
	Found bool `json:"found"`
	// Layer is the file's restrictions. It is empty unless the file was
	// accepted.
	Layer Layer `json:"-"`
	// Err says why the file was refused; nil when it was accepted or is
	// absent.
	Err error `json:"-"`
}

// Active reports whether the policy file exists and is applied.
func (p PolicyFile) Active() bool { return p.Found && p.Err == nil }

// LoadPolicyFile reads the policy file at path, checking that only an
// administrator can write it. A missing file is no policy, not an error.
// The path is a parameter so tests can point it elsewhere; the CLI passes
// PolicyPath().
func LoadPolicyFile(path string) PolicyFile {
	return loadPolicyFile(path, checkOwnership)
}

// ownerCheck decides whether the opened file at path, with info fi, is
// writable only by an administrator.
type ownerCheck func(path string, fi os.FileInfo) error

func loadPolicyFile(path string, trusted ownerCheck) PolicyFile {
	pf := PolicyFile{Path: path}
	refuse := func(err error) PolicyFile {
		pf.Err = fmt.Errorf("%w: %s: %w", ErrPolicyRefused, path, err)
		return pf
	}
	f, err := os.Open(filepath.Clean(path))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return pf
		}
		pf.Found = true
		return refuse(err)
	}
	defer func() { _ = f.Close() }()
	pf.Found = true

	// The file judged is the file read: its own descriptor, not the path,
	// which a link or a rename could point elsewhere in between.
	fi, err := f.Stat()
	if err != nil {
		return refuse(err)
	}
	if !fi.Mode().IsRegular() {
		return refuse(errors.New("not a regular file"))
	}
	if err := trusted(path, fi); err != nil {
		return refuse(err)
	}
	b, err := io.ReadAll(io.LimitReader(f, maxPolicyBytes+1))
	if err != nil {
		return refuse(err)
	}
	if len(b) > maxPolicyBytes {
		return refuse(fmt.Errorf("larger than %d bytes", maxPolicyBytes))
	}
	var l Layer
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&l); err != nil {
		return refuse(fmt.Errorf("not a policy: %w", err))
	}
	if dec.More() {
		return refuse(errors.New("not a policy: more than one JSON value"))
	}
	if err := l.Validate(); err != nil {
		return refuse(err)
	}
	l.Name = "policy " + path
	pf.Layer = l
	return pf
}
