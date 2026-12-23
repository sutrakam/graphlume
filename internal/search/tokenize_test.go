package search

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestSplitIdentifier(t *testing.T) {
	cases := []struct {
		in   string
		want []string
	}{
		{"handleCallback", []string{"handle", "callback"}},
		{"TransactionService", []string{"transaction", "service"}},
		{"handle_callback", []string{"handle", "callback"}},
		{"HANDLE_CALLBACK", []string{"handle", "callback"}},
		{"HTTPServer", []string{"http", "server"}},
		{"updateStatusByID", []string{"update", "status", "by", "id"}},
		{"src/payment/CallbackController.java", []string{"src", "payment", "callback", "controller", "java"}},
		{"simple", []string{"simple"}},
		{"", nil},
		{"a", nil}, // single chars are noise
		{"_", nil}, // separators only
		{"XMLHTTPRequest", []string{"xmlhttp", "request"}},
	}
	for _, c := range cases {
		got := SplitIdentifier(c.in)
		if strings.Join(got, ",") != strings.Join(c.want, ",") {
			t.Errorf("SplitIdentifier(%q) = %v, want %v", c.in, got, c.want)
		}
	}
}

func TestExpandIdentifiers(t *testing.T) {
	got := ExpandIdentifiers("void handleCallback(String txnId) { transactionService.updateStatus(txnId); }")
	for _, want := range []string{"handle", "callback", "transaction", "service", "update", "status"} {
		if !strings.Contains(got, want) {
			t.Errorf("expansion missing %q; got %q", want, got)
		}
	}
}

func TestExpandIdentifiersDeduplicates(t *testing.T) {
	got := ExpandIdentifiers("callbackHandler callbackHandler callbackHandler")
	n := 0
	for _, w := range strings.Fields(got) {
		if w == "callback" {
			n++
		}
	}
	if n != 1 {
		t.Errorf("expected 'callback' once, got %d in %q", n, got)
	}
}

// FuzzSplitIdentifier ensures hostile or malformed source can never panic or
// hang the indexer. Parser-adjacent code runs over untrusted repositories.
func FuzzSplitIdentifier(f *testing.F) {
	for _, s := range []string{"handleCallback", "", "_", "ÜberService", "a_B_c", "😀Emoji", strings.Repeat("aB", 500)} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		parts := SplitIdentifier(s)
		for _, p := range parts {
			if utf8.RuneCountInString(p) < 2 {
				t.Fatalf("emitted sub-2-char fragment %q from %q", p, s)
			}
			if p != strings.ToLower(p) {
				t.Fatalf("emitted non-lowercased fragment %q from %q", p, s)
			}
		}
		_ = ExpandIdentifiers(s)
	})
}

// TestCodeTokenizerSplits pins the words an identifier is indexed under:
// its camelCase, snake_case, kebab-case and letter/digit parts, then the
// whole identifier, lowercased with its separators removed, so a search for
// the exact name and a search for one of its words both find it.
func TestCodeTokenizerSplits(t *testing.T) {
	cases := []struct {
		in   string
		want []string
	}{
		{"getUserID", []string{"get", "user", "id", "getuserid"}},
		{"get_user_id", []string{"get", "user", "id", "getuserid"}},
		{"user-id-map", []string{"user", "id", "map", "useridmap"}},
		{"utf8Decode", []string{"utf", "decode", "utf8decode"}},
		{"sha256_sum", []string{"sha", "256", "sha256", "sum", "sha256sum"}},
		{"HTTP2Server", []string{"http", "server", "http2server"}},
		{"simple", []string{"simple"}},
		{"v2", []string{"v2"}},
		{"x", nil},
		{"", nil},
	}
	for _, c := range cases {
		got := CodeTokens(c.in)
		if strings.Join(got, " ") != strings.Join(c.want, " ") {
			t.Errorf("CodeTokens(%q) = %v, want %v", c.in, got, c.want)
		}
	}
	if got := ExpandIdentifiers("getUserID"); got != "get user id getuserid" {
		t.Errorf("ExpandIdentifiers(getUserID) = %q, want %q", got, "get user id getuserid")
	}
}
