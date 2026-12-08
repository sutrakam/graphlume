// Command semanticmodel converts an upstream Model2Vec model directory
// (model.safetensors, tokenizer.json, config.json at a pinned commit) into a
// GraphLume glsm/1 asset. It is pure Go and deterministic: anyone can rebuild
// the asset from the same upstream commit and compare SHA-256.
//
//	go run ./scripts/release/semanticmodel -in DIR -out FILE [-model ID]
//	go run ./scripts/release/semanticmodel -check FILE [-model ID]
//	go run ./scripts/release/semanticmodel -upstream [-model ID]
//
// -check verifies an asset against the pin's size and SHA-256; -upstream
// prints the pin's upstream repository and commit, for the release step
// that fetches the weights (scripts/release/build-model.sh).
//
// -model names a pinned registry entry (internal/semantic/registry.go) whose
// upstream repository, commit and license are recorded in the header; the
// -model-id, -upstream-repo, -upstream-commit and -license flags override
// them, which is how the test fixture model is built.
package main

import (
	"crypto/sha256"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/satyendrakumarsingh/graphlume/internal/semantic"
)

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "semanticmodel:", err)
		os.Exit(1)
	}
}

func run(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("semanticmodel", flag.ContinueOnError)
	in := fs.String("in", "", "upstream model directory")
	out := fs.String("out", "", "asset file to write")
	model := fs.String("model", semantic.DefaultModelID, "pinned registry model id")
	modelID := fs.String("model-id", "", "override the model id")
	repo := fs.String("upstream-repo", "", "override the upstream repository")
	commit := fs.String("upstream-commit", "", "override the upstream commit")
	license := fs.String("license", "", "override the license")
	maxLength := fs.Int("max-length", 512, "model2vec encode max_length in tokens")
	check := fs.String("check", "", "verify this asset against the pin and exit")
	upstream := fs.Bool("upstream", false, "print the pin's upstream repository and commit and exit")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *check != "" || *upstream {
		pin, ok := semantic.LookupPin(*model)
		if !ok {
			return fmt.Errorf("no pinned model %q", *model)
		}
		if *upstream {
			fmt.Fprintf(stdout, "%s %s\n", pin.UpstreamRepo, pin.UpstreamCommit)
			return nil
		}
		b, err := os.ReadFile(*check) // #nosec G304 -- a release tool reading the file its operator named
		if err != nil {
			return err
		}
		if got := sumHex(b); int64(len(b)) != pin.Size || got != pin.SHA256 {
			return fmt.Errorf("%s is %d bytes with sha256 %s; %s pins %d bytes with sha256 %s", *check, len(b), got, pin.ModelID, pin.Size, pin.SHA256)
		}
		fmt.Fprintf(stdout, "%s  %d  %s (matches the pin)\n", pin.SHA256, pin.Size, pin.ModelID)
		return nil
	}
	if *in == "" || *out == "" {
		return errors.New("-in and -out are required")
	}
	meta := Meta{MaxLength: *maxLength}
	if *model != "" {
		pin, ok := semantic.LookupPin(*model)
		if !ok {
			return fmt.Errorf("no pinned model %q", *model)
		}
		meta.ModelID, meta.UpstreamRepo, meta.UpstreamCommit, meta.License = pin.ModelID, pin.UpstreamRepo, pin.UpstreamCommit, pin.License
	}
	for dst, src := range map[*string]string{&meta.ModelID: *modelID, &meta.UpstreamRepo: *repo, &meta.UpstreamCommit: *commit, &meta.License: *license} {
		if src != "" {
			*dst = src
		}
	}
	if meta.ModelID == "" || meta.UpstreamRepo == "" || meta.UpstreamCommit == "" || meta.License == "" {
		return errors.New("model id, upstream repository, commit and license must all be known")
	}
	asset, err := Convert(*in, meta)
	if err != nil {
		return err
	}
	if err := os.WriteFile(*out, asset, 0o600); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "%s  %d  %s\n", sumHex(asset), len(asset), meta.ModelID)
	return nil
}

func sumHex(b []byte) string {
	s := sha256.Sum256(b)
	return fmt.Sprintf("%x", s)
}
