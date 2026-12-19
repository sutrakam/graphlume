package parse

import (
	"strings"
	"testing"
)

func gx21Calls(res *Result) map[string]bool {
	got := map[string]bool{}
	for _, r := range res.References {
		if strings.HasPrefix(r.Kind, "reference.call") {
			got[r.Name] = true
		}
	}
	return got
}

// TestCOBOLParagraphCalls: PERFORM names a paragraph or section, CALL names a
// program; both are call references, a CALL's quotes are not part of the name.
func TestCOBOLParagraphCalls(t *testing.T) {
	src := `       IDENTIFICATION DIVISION.
       PROGRAM-ID. PAYROLL.
       PROCEDURE DIVISION.
       MAIN-PARA.
           PERFORM INIT-PARA.
           PERFORM READ-LOOP UNTIL 1 = 2.
           CALL "AUDITLOG" USING WS-TOTAL.
           STOP RUN.
       INIT-PARA.
           MOVE 0 TO WS-TOTAL.
       READ-LOOP.
           DISPLAY "X".
`
	res := parseScript(t, "cobol", "payroll.cob", src)
	got := gx21Calls(res)
	for _, want := range []string{"INIT-PARA", "READ-LOOP", "AUDITLOG"} {
		if !got[want] {
			t.Errorf("no call reference to %s; got %v", want, got)
		}
	}
	for _, no := range []string{"MOVE", "DISPLAY", "WS-TOTAL"} {
		if got[no] {
			t.Errorf("%s is not a call", no)
		}
	}
}

// TestRFunctionDefs: functions, S4 generics and methods, R6 and reference
// class methods are definitions.
func TestRFunctionDefs(t *testing.T) {
	src := `area <- function(s) s$w * s$h
setClass("Shape", representation(w = "numeric"))
setGeneric("describe", function(x) standardGeneric("describe"))
setMethod("describe", "Shape", function(x) cat("shape"))
Acc <- R6Class("Acc", public = list(add = function(n) n))
total <- area(1)
`
	res := parseScript(t, "r", "a.R", src)
	kinds := map[string]string{}
	for _, s := range res.Symbols {
		kinds[s.Name] = string(s.Kind)
	}
	for name, kind := range map[string]string{"area": "function", "Shape": "class", "Acc": "class", "add": "method"} {
		if kinds[name] != kind {
			t.Errorf("%s is %q, want %q (all: %v)", name, kinds[name], kind, kinds)
		}
	}
	if !gx21Calls(res)["area"] {
		t.Errorf("no call reference to area")
	}
}

// TestObjCMessages: a message send is a call named by its whole selector;
// classes and methods are definitions.
func TestObjCMessages(t *testing.T) {
	src := `@interface Shape : NSObject
- (void)scaleBy:(int)f animated:(BOOL)a;
@end
@implementation Shape
- (void)scaleBy:(int)f animated:(BOOL)a { [self log:f]; }
- (void)log:(int)x {}
@end
void run(Shape *s) { [s scaleBy:2 animated:YES]; }
`
	res := parseScript(t, "objc", "Shape.m", src)
	got := gx21Calls(res)
	for _, want := range []string{"scaleBy:animated:", "log:"} {
		if !got[want] {
			t.Errorf("no message reference to %s; got %v", want, got)
		}
	}
	kinds := map[string]string{}
	for _, s := range res.Symbols {
		kinds[s.Name] = string(s.Kind)
	}
	if kinds["Shape"] != "class" || kinds["scaleBy:animated:"] != "method" {
		t.Errorf("symbols: %v", kinds)
	}
}
