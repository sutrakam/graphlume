package mcp

import (
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/codeowners"
)

// attachCodeowners adds what the repository's CODEOWNERS file names for the
// given repository-relative files. It adds nothing when there is no file.
func (s *Server) attachCodeowners(resp *Response, files []string) {
	// Who owns a file the caller may not read says something about it.
	files = keepIn(s.deps.PathScope, append([]string(nil), files...), func(p string) string { return p })
	co := codeowners.Load(s.deps.Config.RepoRoot)
	if co == nil || len(files) == 0 {
		return
	}
	m := co.Union(files)
	resp.Codeowners, resp.RequiredReviewers = m.Owners, m.Required
	if len(m.Owners) == 0 {
		resp.Notes = append(resp.Notes, "CODEOWNERS names nobody for these files.")
	}
}

// attachFolderCodeowners names, per listed folder, who CODEOWNERS names for a
// file directly inside it.
func (s *Server) attachFolderCodeowners(rep *folderReport) {
	co := codeowners.Load(s.deps.Config.RepoRoot)
	if co == nil {
		return
	}
	for i := range rep.Folders {
		f := &rep.Folders[i]
		m := co.Match(strings.TrimSuffix(f.Path, "/") + "/x")
		f.Codeowners, f.RequiredReviewers = m.Owners, m.Required
	}
}
