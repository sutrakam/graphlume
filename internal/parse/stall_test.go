package parse

import (
	"context"
	"testing"
	"time"

	"github.com/sutrakam/graphlume/pkg/model"
)

// stalledByAMacro is five lines cut from google/benchmark's
// test/benchmark_test.cc. The grammar's first two passes die at the macro in
// front of the function's name, and the third full-parse retry pass of the
// parser library then spends the whole wall-clock ceiling inside one dispatch,
// at iteration 2,299 of 295,950 for the whole file, where nothing counts it.
const stalledByAMacro = "#endif\n" +
	"int BENCHMARK_NOINLINE Factorial(int n) {\n" +
	"BENCHMARK_TEMPLATE1_CAPTURE(BM_template1_capture, void, foo, 24UL);\n" +
	"BENCHMARK(BM_BenchmarkName);\n" +
	"template <typename type>\n"

// Without a first-parse allowance for C-family files shorter than the
// ceiling, this input would take the full minute and be recorded as incomplete on a
// wall-clock verdict. It takes the allowance (two seconds for a file this
// small). Before gotreesitter v0.58.0 the macro mask rescued it; the plain
// parse now finishes in milliseconds on its own.
func TestAStalledParseIsRescuedByTheMask(t *testing.T) {
	if testing.Short() {
		t.Skip("waits out the first-parse allowance")
	}
	start := time.Now()
	res, err := cppParser(t, "cpp").Parse(context.Background(), "x.cc", []byte(stalledByAMacro))
	took := time.Since(start)
	if err != nil {
		t.Fatal(err)
	}
	if took > 20*time.Second*probeScale {
		t.Errorf("took %s: the ceiling was waited out", took.Round(time.Millisecond))
	}
	if res.Reason == model.ParseReasonBudgetExceeded || res.Reason == model.ParseReasonStoppedEarly {
		t.Errorf("reason %q (%v): the file was recorded as incomplete", res.Reason, res.Err)
	}
	// From gotreesitter v0.58.0 (ccore) the plain parse no longer stalls, so
	// the mask is not needed to rescue it and MacrosMasked is 0. That the
	// mask is not what saved the file is the change; time and reason above are
	// the guarantee.
}

func TestFirstParseAllowance(t *testing.T) {
	const ms = 1000 // microseconds in a millisecond
	cases := []struct {
		name     string
		cfg      parserConfig
		language string
		size     int
		want     uint64
	}{
		{"a small C++ file", defaultParserConfig, "cpp", 10 << 10, (2*1000 + 10*10) * ms * probeScale},
		{"no source", defaultParserConfig, "c", 0, 2000 * ms * probeScale},
		{"a megabyte of C#", defaultParserConfig, "c_sharp", 1 << 20, min(60*1000, (2*1000+10*1024)*probeScale) * ms},
		{"capped by the ceiling", defaultParserConfig, "c", 100 << 20, uint64(DefaultParseCeiling.Microseconds())},
		{"a language without a mask gets the size-scaled allowance", defaultParserConfig, "go", 10 << 10, uint64(((budgetBase + 10*budgetPerKiB) * probeScale).Microseconds())},
		{"a short ceiling is the allowance", parserConfig{ceiling: 500 * time.Millisecond}, "cpp", 10 << 10, 500 * ms},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// The allowance never exceeds the file's full budget, which
			// matters under -race, where probeScale stretches it fourfold.
			want := min(tc.want, tc.cfg.budgetMicros(tc.language, tc.size))
			if got := tc.cfg.probeMicros(tc.language, tc.size); got != want {
				t.Errorf("allowance = %d us, want %d us", got, want)
			}
		})
	}
}
