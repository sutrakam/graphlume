package main

import "testing"

func TestVerdictNeedsEightOfTen(t *testing.T) {
	mk := func(wins int) []Result {
		var rs []Result
		for i := 0; i < 10; i++ {
			a := 10
			if i >= wins {
				a = 200
			}
			rs = append(rs, score("t", "explore", 100, a))
		}
		return rs
	}
	if err := verdict(mk(8), 10, 8); err != nil {
		t.Fatalf("8 wins must pass: %v", err)
	}
	if err := verdict(mk(7), 10, 8); err == nil {
		t.Fatal("7 wins must fail")
	}
	if err := verdict(mk(10)[:9], 10, 8); err == nil {
		t.Fatal("an unmeasured task must fail")
	}
}

func TestScoreRatio(t *testing.T) {
	r := score("a", "explore", 200, 50)
	if r.Ratio != 0.25 || !r.Smaller {
		t.Fatalf("got %+v", r)
	}
	if score("a", "explore", 0, 5).Smaller {
		t.Fatal("zero baseline is never a win")
	}
}
