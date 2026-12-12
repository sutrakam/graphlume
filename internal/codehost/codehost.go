// Package codehost is the one interface GraphLume talks to a code host
// through: comment on a change request, set a commit status, fetch a CI
// artifact. Each host is one file. Tokens come only from the environment
// variables named here and in the docs; they are never read from a file,
// never printed and never sent to a host other than the one asked.
package codehost

import (
	"context"
	"errors"
	"fmt"
)

// State is a commit status.
type State string

const (
	StatePending State = "pending"
	StateRunning State = "running"
	StateSuccess State = "success"
	StateFailed  State = "failed"
)

// Status is what SetStatus records on a commit.
type Status struct {
	State State
	// Name is the check's name, e.g. "graphlume".
	Name        string
	Description string
}

// ChangeRef names a change request (a merge or pull request) by its number.
type ChangeRef struct {
	Project string // "group/project"
	Number  int
}

// ArtifactRef names the CI artifact to fetch.
type ArtifactRef struct {
	Project string
	Ref     string // branch, tag or commit; "HEAD" when empty
	Job     string
	// SHA256 pins the zip; the fetch fails when the bytes differ.
	SHA256 string
}

// Host is a code host.
type Host interface {
	// Name is the host as messages call it.
	Name() string
	Comment(ctx context.Context, change ChangeRef, body string) error
	SetStatus(ctx context.Context, project, sha string, st Status) error
	// FetchArtifact downloads the artifact zip to dest, verified against
	// a.SHA256.
	FetchArtifact(ctx context.Context, a ArtifactRef, dest string) error
}

// ErrNoToken means the operation needs a token and the environment has none.
var ErrNoToken = errors.New("no token")

// ErrAPI is a host refusing a request.
var ErrAPI = errors.New("code host refused the request")

func apiError(host, what string, status int) error {
	return fmt.Errorf("%w: %s %s: HTTP %d", ErrAPI, host, what, status)
}
