//go:build darwin

package power

import (
	"context"
	"os/exec"
	"time"
)

func readSystem() Status {
	st := Status{Percent: -1}
	if out, ok := pmset("batt"); ok {
		st = parsePmsetBatt(out)
	}
	if out, ok := pmset("therm"); ok {
		st.Thermal = parsePmsetTherm(out)
	}
	return st
}

func pmset(what string) (string, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "pmset", "-g", what).Output()
	return string(out), err == nil
}
