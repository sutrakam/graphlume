package fetch

import (
	"context"
	"fmt"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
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
	Result  Result
}

// Enable is the consent flow behind `init` and `semantic enable`:
//
//   - --no-semantic: nothing.
//   - consent already covers the pinned asset: make sure it is cached.
//   - otherwise --semantic / `semantic enable` or --yes is consent; a
//     terminal is asked (a changed pinned SHA-256 asks again); with neither,
//     nothing is fetched and Skipped says how to enable it.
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
	userConfig, err := o.userConfig()
	if err != nil {
		return Outcome{}, err
	}
	current, err := config.ReadSemanticConsent(userConfig)
	if err != nil {
		return Outcome{}, err
	}
	covered := current.Covers(pin.ModelID, pin.SHA256)
	if !covered {
		offer := Offer{
			ModelID: pin.ModelID, AssetName: pin.AssetName, UpstreamRepo: pin.UpstreamRepo, UpstreamCommit: pin.UpstreamCommit,
			License: pin.License, SHA256: pin.SHA256, URL: o.url(), Size: pin.Size,
		}
		if o.ModelDir != "" {
			offer.URL = "--model-dir " + o.ModelDir
		}
		switch {
		case ask.Explicit || ask.AssumeYes:
		case ask.Interactive && ask.Prompt != nil:
			ok, err := ask.Prompt(ctx, offer)
			if err != nil {
				return Outcome{}, err
			}
			if !ok {
				return Outcome{Skipped: "semantic search not enabled; run `graphlume semantic enable` at any time"}, nil
			}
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
