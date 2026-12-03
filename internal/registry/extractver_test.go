package registry

import (
	"context"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/extractver"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

func TestFilesCarryTheirExtractorVersion(t *testing.T) {
	r, _ := newTestRegistry(t)
	ctx := context.Background()
	run := seedRun(t, r)
	if err := r.ReplaceFile(ctx, run, &model.File{Path: "a.go", Language: "go", ContentHash: "h"}, nil, nil); err != nil {
		t.Fatal(err)
	}
	f, err := r.FileByPath(ctx, run, "a.go")
	if err != nil {
		t.Fatal(err)
	}
	if f.ExtractorVersion != extractver.Of("go") {
		t.Errorf("FileByPath version = %q, want %q", f.ExtractorVersion, extractver.Of("go"))
	}
	all, err := r.Files(ctx, run)
	if err != nil || len(all) != 1 || all[0].ExtractorVersion != extractver.Of("go") {
		t.Errorf("Files = %+v (%v)", all, err)
	}
}
