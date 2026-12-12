package cli

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

// W-5: on the private corpus doctor exited 1 with one [warn] (files over the size limit),
// printed no summary, and rendered the "and 28 more" line as "at and 28 more".
func TestDoctorWarningsAloneExitZeroUnlessStrict(t *testing.T) {
	parallelTest(t)
	checks := []check{
		{Name: "go runtime", Status: "ok", Detail: "go1.26"},
		{Name: "size limit", Status: "warn", Detail: "38 files over the size limit are not in the index",
			Examples: []string{"db/big.sql (62.9 MiB)", `and 28 more; list them with: graphlume query "SELECT path FROM files"`}},
	}
	for _, tc := range []struct {
		strict bool
		want   int
	}{{false, 0}, {true, doctorDegraded}} {
		var out bytes.Buffer
		cmd := &cobra.Command{}
		cmd.SetOut(&out)
		err := renderDoctor(cmd, &Global{}, checks, nil, tc.strict)
		if got := doctorCode(t, err); got != tc.want {
			t.Errorf("strict=%v: exit %d, want %d", tc.strict, got, tc.want)
		}
		text := out.String()
		if strings.Contains(text, "at and") {
			t.Errorf("the cut-list line is printed as a location:\n%s", text)
		}
		if !strings.Contains(text, "1 of 2 checks need attention") {
			t.Errorf("no summary line:\n%s", text)
		}
		if !tc.strict && !strings.Contains(text, "--fail-on warn") {
			t.Errorf("a warn-only run must say how to make warnings fail:\n%s", text)
		}

		var js bytes.Buffer
		cmd.SetOut(&js)
		_ = renderDoctor(cmd, &Global{JSON: true}, checks, nil, tc.strict)
		var doc map[string]any
		if err := json.Unmarshal(js.Bytes(), &doc); err != nil {
			t.Fatal(err)
		}
		if got, _ := doc["exit_code"].(float64); int(got) != tc.want {
			t.Errorf("strict=%v: JSON exit_code %v, want %d", tc.strict, doc["exit_code"], tc.want)
		}
	}
}
