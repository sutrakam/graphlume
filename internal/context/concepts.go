package context

import "strings"

// conceptRule defines a trigger condition and the domain terms it maps to.
//
// Task descriptions are often phrased in prose ("how does login work", "where
// are results cached") while the code speaks in other words. The lexicon bridges
// general software domains to the words code uses for them, deterministically
// and without an external model.
//
// It holds no knowledge of any one repository. It applies only to tasks that
// name no identifier, adds a small capped number of terms at a discounted
// weight, and what it finds is tagged as a discovery mode, never a confidence.
type conceptRule struct {
	// triggers are phrases (all lowercase) that indicate this concept.
	// If any phrase appears in the task text, the rule fires.
	triggers []string

	// requiredWords, when non-empty, requires ALL of these words to appear in the task
	// (in any order) for the rule to fire.
	requiredWords []string

	// terms are the code domain terms to expand into the Intent.
	terms []string
}

// weightLexicon is below weightNoun on purpose: a word the lexicon supplied is a
// guess about vocabulary, and must never outrank a word the author wrote.
const weightLexicon = 0.5

// maxLexiconTerms caps how many terms the lexicon may add to one task, so a task
// that touches several domains cannot drown its own words.
const maxLexiconTerms = 6

// DiscoveryModeDomainLexicon tags an item found only through lexicon terms.
const DiscoveryModeDomainLexicon = "domain_lexicon"

// conceptRules is the general domain lexicon, in firing order.
var conceptRules = []conceptRule{
	{
		triggers: []string{"authentication", "authenticate", "login", "log in", "sign in", "signin", "logged in"},
		terms:    []string{"auth", "login", "session", "token", "credential"},
	},
	{
		triggers: []string{"authorization", "permission", "access control", "who can"},
		terms:    []string{"authorize", "permission", "role", "policy"},
	},
	{
		triggers: []string{"cache", "caching", "cached", "stale"},
		terms:    []string{"cache", "evict", "invalidate", "ttl"},
	},
	{
		triggers: []string{"database", "persist", "stored in", "saved to"},
		terms:    []string{"store", "repository", "schema", "query"},
	},
	{
		triggers: []string{"retry", "retries", "backoff", "transient failure"},
		terms:    []string{"retry", "backoff", "attempt", "timeout"},
	},
	{
		triggers: []string{"logging", "log message", "audit trail"},
		terms:    []string{"logger", "log", "audit"},
	},
	{
		triggers: []string{"configuration", "configured", "environment variable", "settings"},
		terms:    []string{"config", "option", "setting", "env"},
	},
	{
		triggers: []string{"validation", "validate", "invalid input", "sanitize"},
		terms:    []string{"validate", "validator", "check", "sanitize"},
	},
}

// expandConcepts returns the terms the rules add for the task text, in rule
// order, de-duplicated and cut at limit. It reads nothing but its arguments.
func expandConcepts(rules []conceptRule, taskLower string, limit int) []string {
	wordSet := make(map[string]bool)
	for _, w := range strings.Fields(taskLower) {
		wordSet[w] = true
	}

	var out []string
	seen := map[string]bool{}
	for _, rule := range rules {
		matched := false
		for _, trigger := range rule.triggers {
			if strings.Contains(taskLower, trigger) {
				matched = true
				break
			}
		}
		if !matched && len(rule.requiredWords) > 0 {
			allFound := true
			for _, rw := range rule.requiredWords {
				if !wordSet[rw] && !strings.Contains(taskLower, rw) {
					allFound = false
					break
				}
			}
			matched = allFound
		}
		if !matched {
			continue
		}
		for _, term := range rule.terms {
			if seen[term] {
				continue
			}
			seen[term] = true
			out = append(out, term)
			if len(out) >= limit {
				return out
			}
		}
	}
	return out
}

// lexiconOnly reports whether every matched term came from the lexicon, in which
// case the match is a vocabulary guess and carries no confidence of its own.
func lexiconOnly(in Intent, matched []string) bool {
	if len(matched) == 0 || len(in.Lexicon) == 0 {
		return false
	}
	for _, m := range matched {
		if !contains(in.Lexicon, m) {
			return false
		}
	}
	return true
}
