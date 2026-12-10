// Package flags finds feature-flag checks in source text: the places where
// code asks a flag service (LaunchDarkly, Unleash, OpenFeature, GrowthBook) or
// a home-grown helper whether a named flag is on.
//
// Detection is textual and per line, and only a check whose flag name is a
// string literal is reported: a flag read from a variable cannot be named, so
// it is not guessed at. Confidence follows the evidence: a call shape that
// belongs to one SDK is high; the same shape in a file that also names the SDK
// is high; a bare isEnabled("x")-style call with no SDK named is medium.
package flags

import (
	"sort"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/relazy"
)

// SDK names reported in Check.SDK.
const (
	LaunchDarkly = "launchdarkly"
	Unleash      = "unleash"
	OpenFeature  = "openfeature"
	GrowthBook   = "growthbook"
	Generic      = "generic"
)

// Confidence grades, as the rest of GraphLume uses them.
const (
	High   = "high"
	Medium = "medium"
)

// Check is one flag check found in a file.
type Check struct {
	Flag       string
	SDK        string
	File       string
	Line       int // 1-based
	Call       string
	Confidence string
}

// maxLineBytes bounds the text examined per line, so a minified bundle cannot
// make detection slow.
const maxLineBytes = 4096

// lit matches the first argument when it is a quoted literal.
const lit = `\(\s*(?:[A-Za-z_][\w.]*\s*,\s*)?["'` + "`" + `]([A-Za-z0-9_.:/\- ]{1,120})["'` + "`" + `]`

var (
	// LaunchDarkly's typed evaluation methods in every client SDK
	// (variation, boolVariation, BoolVariation, StringVariationDetail, ...).
	ldCall = relazy.New(`\b((?:[bB]ool|[sS]tring|[iI]nt|[jJ]son|[nN]umber|[fF]loat64|[dD]ouble)?[vV]ariation(?:Detail)?)` + lit)

	// OpenFeature's typed getters (getBooleanValue, BooleanValue,
	// get_boolean_value, ...Details).
	ofCall = relazy.New(`\b((?:get_?)?(?:[bB]oolean|[sS]tring|[nN]umber|[oO]bject|[iI]nteger|[dD]ouble|[fF]loat|[iI]nt)_?[vV]alue(?:_?[dD]etails)?)` + lit)

	// GrowthBook's evaluation methods.
	gbCall = relazy.New(`\b(isOn|isOff|IsOn|IsOff|is_on|is_off|getFeatureValue|GetFeatureValue|get_feature_value|evalFeature|EvalFeature|eval_feature|[fF]eature)` + lit)

	// Unleash and home-grown helpers: isEnabled("x"), IsEnabled, is_enabled,
	// getVariant("x").
	enCall = relazy.New(`\b(isEnabled|IsEnabled|is_enabled|getVariant|GetVariant|get_variant)` + lit)

	ofMention = relazy.New(`(?i)open-?feature`)
	gbMention = relazy.New(`(?i)growth-?book`)
	unMention = relazy.New(`(?i)unleash`)
	ldMention = relazy.New(`(?i)launch-?darkly|ldclient|ld-client|launchdarkly`)
)

// Detect returns the flag checks in src, in line order. path is recorded in
// each Check and is used only as a label.
func Detect(path string, src []byte) []Check {
	text := string(src)
	hasOF := ofMention.MatchString(text)
	hasGB := gbMention.MatchString(text)
	hasUN := unMention.MatchString(text)
	hasLD := ldMention.MatchString(text)

	var out []Check
	for i, line := range strings.Split(text, "\n") {
		if len(line) > maxLineBytes {
			line = line[:maxLineBytes]
		}
		if !strings.ContainsAny(line, "\"'`") {
			continue
		}
		seen := map[string]bool{} // flag names already claimed by an SDK on this line
		add := func(sdk, call, flag, conf string) {
			flag = strings.TrimSpace(flag)
			if flag == "" || seen[flag] {
				return
			}
			seen[flag] = true
			out = append(out, Check{Flag: flag, SDK: sdk, File: path, Line: i + 1, Call: call, Confidence: conf})
		}
		for _, m := range ldCall.FindAllStringSubmatch(line, -1) {
			conf := High
			// variation( alone is a common word; with no SDK named it is a guess.
			if !hasLD && strings.EqualFold(m[1], "variation") {
				conf = Medium
			}
			add(LaunchDarkly, m[1], m[2], conf)
		}
		// The typed getters are generic names (StringValue, IntValue): only
		// report them where the file names OpenFeature.
		if hasOF {
			for _, m := range ofCall.FindAllStringSubmatch(line, -1) {
				add(OpenFeature, m[1], m[2], High)
			}
		}
		if hasGB {
			for _, m := range gbCall.FindAllStringSubmatch(line, -1) {
				add(GrowthBook, m[1], m[2], High)
			}
		}
		for _, m := range enCall.FindAllStringSubmatch(line, -1) {
			if hasUN {
				add(Unleash, m[1], m[2], High)
			} else {
				add(Generic, m[1], m[2], Medium)
			}
		}
	}
	return out
}

// Where returns the checks of one flag, ordered by file then line.
func Where(checks []Check, flag string) []Check {
	var out []Check
	for _, c := range checks {
		if c.Flag == flag {
			out = append(out, c)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].File != out[j].File {
			return out[i].File < out[j].File
		}
		return out[i].Line < out[j].Line
	})
	return out
}
