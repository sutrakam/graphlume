package context

import "testing"

func TestIntentCallersQuestion(t *testing.T) {
	got := Classify("who calls BeginRun")
	if got.Kind != QuestionCallers || got.Subject != "BeginRun" {
		t.Fatalf("got %+v", got)
	}
}

func TestIntentDefinitionQuestion(t *testing.T) {
	got := Classify("where is BeginRun defined")
	if got.Kind != QuestionDefinition || got.Subject != "BeginRun" {
		t.Fatalf("got %+v", got)
	}
}

func TestIntentTestsQuestion(t *testing.T) {
	got := Classify("which tests cover BeginRun")
	if got.Kind != QuestionTests || got.Subject != "BeginRun" {
		t.Fatalf("got %+v", got)
	}
}

func TestIntentOpenTaskStaysOpen(t *testing.T) {
	got := Classify("Add idempotency to payment callback processing")
	if got.Kind != QuestionTask {
		t.Fatalf("got %+v", got)
	}
}

func TestIntentOpenTaskNamesSubject(t *testing.T) {
	got := Classify("make sure we never print a password from a config file")
	if got.Kind != QuestionTask {
		t.Fatalf("got %+v", got)
	}
	if got.Subject != "password" {
		t.Fatalf("subject = %q, want password (got %+v)", got.Subject, got)
	}
}

func TestIntentMissingSubjectStaysOpen(t *testing.T) {
	got := Classify("who calls")
	if got.Kind != QuestionTask {
		t.Fatalf("got %+v", got)
	}
}
