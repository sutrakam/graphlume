package cli

import (
	"errors"
	"strings"
	"testing"
)

// CLI end-to-end CFG-1: indexed at the base, then a violating commit the
// index has not seen. policy check, ci check --fail-on violations and arch
// --fail-on exited 0 and pr-impact said APPROVE, while status --fail-if-stale
// called the same index stale.
func TestGatesRefuseAnIndexBehindHead(t *testing.T) {
	parallelTest(t)
	r := newImpactRepo(t)
	r.write(t, "src/repository/TransactionRepository.java", `package com.pay.repository;

@Repository
public class TransactionRepository {
    public Object findById(String id) { return null; }
}`)
	r.write(t, "src/service/TransactionService.java", `package com.pay.service;

public class TransactionService {
    public void updateStatus(String id) { }
}`)
	r.commit(t, "base", "src/repository/TransactionRepository.java", "src/service/TransactionService.java")
	r.index(t)
	r.write(t, "src/controller/CallbackController.java", `package com.pay.controller;

import com.pay.repository.TransactionRepository;

public class CallbackController {
    private final TransactionRepository repository = new TransactionRepository();

    public void handleCallback(String id) {
        repository.findById(id);
    }
}`)
	r.commit(t, "controller", "src/controller/CallbackController.java")
	pr := policyRepo{r}
	pr.setConfig(t, archBlock+"policy:\n  architecture: {severity: error}\n")

	for _, args := range [][]string{
		{"policy", "check", "--base", "HEAD~1"},
		{"ci", "check", "--base", "HEAD~1", "--fail-on", "violations"},
		{"arch", "--fail-on", "high"},
	} {
		out, err := run(t, r.root, args...)
		var ec *ExitCodeError
		if !errors.As(err, &ec) || ec.Code != exitCodeOperational {
			t.Errorf("%v on an index behind HEAD: %v, want exit %d\n%s", args, err, exitCodeOperational, out)
			continue
		}
		if !strings.Contains(err.Error(), "the index was built at") {
			t.Errorf("%v does not say the index is behind HEAD: %v", args, err)
		}
	}
	if out, _ := exitCode(t, r.root, "pr-impact", "--base", "HEAD~1"); strings.Contains(out, "APPROVE") {
		t.Errorf("pr-impact approved a change the index has not seen:\n%s", out)
	}

	// Indexed at HEAD, the gates judge the change and find the violation.
	r.index(t)
	if out, code := exitCode(t, r.root, "policy", "check", "--base", "HEAD~1"); code != exitCodeVerdict {
		t.Errorf("policy check on a current index: exit %d, want %d\n%s", code, exitCodeVerdict, out)
	}
}
