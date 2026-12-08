package fetch

import (
	"context"
	"fmt"
	"path/filepath"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/download"
	"github.com/satyendrakumarsingh/graphlume/internal/semantic/builtin"
)

// Ask is how the caller may obtain consent. Every field is something the
// person at the keyboard did; none is inferred.
type Ask struct {
	// Interactive means Prompt can reach a person.
	Interactive bool
	// AssumeYes is --yes: accept the pinned asset without a question.
	AssumeYes bool
	// Explicit is --semantic or `semantic enable`: the command is the
	// consent.
	Explicit bool
	// Decline is --no-semantic. It wins over everything else.
	Decline bool
	// Prompt asks one question. Returning false is an answer, not an error.
	Prompt func(context.Context, Offer) (bool, error)
}

// Offer is what the user is asked to approve. Every field comes from the
// compile-time pin and the user's own environment (a mirror), never from a
// repository.
type Offer struct {
	ModelID, AssetName, UpstreamRepo, UpstreamCommit, License, SHA256, URL string
	Size                                                                   int64
}

// String is the question, naming the model, size, source and SHA-256.
func (o Offer) String() string {
	return fmt.Sprintf("download the semantic search model %s (%s, %.1f MB, %s license, from %s@%.7s) from %s, sha256 %s",
		o.ModelID, o.AssetName, float64(o.Size)/1e6, o.License, o.UpstreamRepo, o.UpstreamCommit, o.URL, o.SHA256)
}

// Outcome is what Enable did.
type Outcome struct {
	// Enabled means the asset is cached and verified and the user config
	// records consent for it.
	Enabled bool
	// Skipped is one line saying why nothing was enabled, when it was not.
	Skipped string
	// Declined means a person was asked and said no.
	Declined bool
	Result   Result
}

// Enable is the consent flow behind `init` and `semantic enable`:
//
//   - --no-semantic: nothing.
//   - an asset or a download a restriction forbids: an error, before anyone
//     is asked; no consent (--yes, --semantic) overrides it.
//   - the model is built into this binary: nothing is downloaded, so nobody
//     is asked; consent is recorded and the built-in bytes are used.
//   - consent already covers the pinned asset and the asset is in the cache
//     (or --model-dir holds it): use it. Nothing is fetched and nobody is
//     asked.
//   - otherwise the network would be needed, which is asked for every time:
//     --semantic / `semantic enable` or --yes is consent; a terminal is asked
//     (a changed pinned SHA-256 asks again); with neither, nothing is fetched
//     and Skipped says how to enable it. Consent recorded earlier does not
//     stand in for this: without a terminal and without --yes, `init` never
//     dials, even to fetch again a model the user agreed to once.
//
// Consent is recorded in the user config only after the asset is verified
// in the cache, so a failed or cancelled download leaves no consent behind.
func Enable(ctx context.Context, ask Ask, o Options) (Outcome, error) {
	pin := o.Pin
	if err := checkPin(pin); err != nil {
		return Outcome{}, err
	}
	if ask.Decline {
		return Outcome{Skipped: "semantic search skipped (--no-semantic)"}, nil
	}
	if err := Permitted(o.Restrictions, pin); err != nil {
		return Outcome{}, err
	}
	userConfig, err := o.userConfig()
	if err != nil {
		return Outcome{}, err
	}
	current, err := config.ReadSemanticConsent(userConfig)
	if err != nil {
		return Outcome{}, err
	}
	covered := current.Covers(pin.ModelID, pin.SHA256)
	if builtin.Has(pin) {
		// The model is part of this binary: there is no download to ask
		// about, and no file to put in the cache.
		if !covered {
			if err := config.RecordSemanticConsent(userConfig, pin.ModelID, pin.SHA256); err != nil {
				return Outcome{}, err
			}
		}
		return Outcome{Enabled: true, Result: Result{Source: SourceBuiltin}}, nil
	}
	if !o.available() && o.url() == "" {
		// Nothing to download from: asking would offer a download that
		// cannot happen. An explicit request fails; anything else skips.
		if ask.Explicit {
			return Outcome{}, o.noSource()
		}
		return Outcome{Skipped: "semantic search is off: " + o.noSource().Error()}, nil
	}
	if !covered || !o.available() {
		// A restriction is final: nobody is asked to approve a download
		// that cannot happen, and --yes or --semantic does not lift it.
		if !o.available() && !o.offline() {
			if err := o.downloadPermitted(); err != nil {
				return Outcome{}, err
			}
		}
		switch {
		case ask.Explicit || ask.AssumeYes:
		case ask.Interactive && ask.Prompt != nil:
			ok, err := ask.Prompt(ctx, o.offer())
			if err != nil {
				return Outcome{}, err
			}
			if !ok {
				return Outcome{Declined: true, Skipped: "semantic search not enabled; run `graphlume semantic enable` at any time"}, nil
			}
		case covered:
			return Outcome{Skipped: fmt.Sprintf("semantic search is on, but its model %s is not in the cache and there is no "+
				"terminal to ask before downloading it; run `graphlume semantic enable` to fetch it (%.1f MB, sha256 %.12s)",
				pin.ModelID, float64(pin.Size)/1e6, pin.SHA256)}, nil
		default:
			return Outcome{Skipped: fmt.Sprintf("semantic search is off (no terminal to ask); run `graphlume semantic enable` "+
				"to download %s (%.1f MB, sha256 %.12s)", pin.ModelID, float64(pin.Size)/1e6, pin.SHA256)}, nil
		}
	}
	res, err := Ensure(ctx, o)
	if err != nil {
		return Outcome{}, err
	}
	if !covered {
		if err := config.RecordSemanticConsent(userConfig, pin.ModelID, pin.SHA256); err != nil {
			return Outcome{}, err
		}
	}
	return Outcome{Enabled: true, Result: res}, nil
}

// offer is what the user is asked to approve, with any credentials in a
// mirror's URL redacted.
func (o Options) offer() Offer {
	pin := o.Pin
	offer := Offer{
		ModelID: pin.ModelID, AssetName: pin.AssetName, UpstreamRepo: pin.UpstreamRepo, UpstreamCommit: pin.UpstreamCommit,
		License: pin.License, SHA256: pin.SHA256, URL: download.Redact(o.url()), Size: pin.Size,
	}
	if o.ModelDir != "" {
		offer.URL = "--model-dir " + o.ModelDir
	}
	return offer
}

// available reports whether Ensure can succeed without the network: the
// verified asset is in the cache, or --model-dir names a directory to
// install it from.
func (o Options) available() bool {
	if o.ModelDir != "" {
		return true
	}
	dir, err := o.cacheDir()
	if err != nil {
		return false
	}
	return Verify(filepath.Join(dir, o.Pin.AssetName), o.Pin) == nil
}
