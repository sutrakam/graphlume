package bridges

import (
	"testing"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

const jsCaller = `import { NativeModules } from 'react-native';
export function save() {
  return NativeModules.Calendar.addEvent('x', 'y');
}
`

func link(t *testing.T, files map[string]string) []Edge {
	t.Helper()
	var calls []Call
	var exports []Export
	for p, s := range files {
		calls = append(calls, Calls(p, []byte(s))...)
		exports = append(exports, Exports(p, []byte(s))...)
	}
	return Link(calls, exports)
}

func find(es []Edge, toFile, method string) *Edge {
	for i := range es {
		if es[i].To.File == toFile && es[i].To.Method == method {
			return &es[i]
		}
	}
	return nil
}

func TestBridgeJSToObjCExport(t *testing.T) {
	m := `@implementation RCTCalendar
RCT_EXPORT_MODULE(Calendar)
RCT_EXPORT_METHOD(addEvent:(NSString *)name location:(NSString *)loc)
{
}
@end
`
	es := link(t, map[string]string{"app/cal.ts": jsCaller, "ios/Cal.m": m})
	e := find(es, "ios/Cal.m", "addEvent")
	if e == nil || e.From.File != "app/cal.ts" || e.From.Line != 3 || e.To.Lang != "objc" {
		t.Fatalf("got %+v", es)
	}
}

func TestBridgeJSToSwiftObjcName(t *testing.T) {
	sw := `@objc(Calendar)
class CalendarModule: NSObject {
  @objc(addEvent:location:)
  func create(_ name: String, location: String) {}
}
`
	es := link(t, map[string]string{"app/cal.ts": jsCaller, "ios/Cal.swift": sw})
	e := find(es, "ios/Cal.swift", "addEvent")
	if e == nil || e.To.Lang != "swift" {
		t.Fatalf("got %+v", es)
	}
	// A plain @objc func is exported under its own name.
	sw2 := "@objc(Calendar)\nclass C: NSObject {\n  @objc func addEvent(_ n: String) {}\n}\n"
	es = link(t, map[string]string{"app/cal.ts": jsCaller, "ios/C.swift": sw2})
	if find(es, "ios/C.swift", "addEvent") == nil {
		t.Fatalf("got %+v", es)
	}
}

func TestBridgeJSToKotlinModule(t *testing.T) {
	kt := `class CalendarModule(ctx: ReactApplicationContext) : ReactContextBaseJavaModule(ctx) {
    override fun getName() = "Calendar"

    @ReactMethod
    fun addEvent(name: String, loc: String) {}
}
`
	java := `public class CalendarModule extends ReactContextBaseJavaModule {
    @Override public String getName() { return "Calendar"; }
    @ReactMethod
    public void addEvent(String n, String l) {}
}
`
	es := link(t, map[string]string{"app/cal.ts": jsCaller, "android/CalendarModule.kt": kt, "android/J.java": java})
	if e := find(es, "android/CalendarModule.kt", "addEvent"); e == nil || e.To.Lang != "kotlin" {
		t.Fatalf("kotlin: %+v", es)
	}
	if e := find(es, "android/J.java", "addEvent"); e == nil || e.To.Lang != "java" {
		t.Fatalf("java: %+v", es)
	}
}

func TestBridgeUnmatchedNameMakesNoEdge(t *testing.T) {
	m := "RCT_EXPORT_MODULE(Other)\nRCT_EXPORT_METHOD(addEvent:(NSString *)n)\n"
	kt := "class M { override fun getName() = \"Calendar\"\n @ReactMethod fun removeEvent() {} }\n"
	if es := link(t, map[string]string{"a.ts": jsCaller, "b.m": m, "c.kt": kt}); len(es) != 0 {
		t.Fatalf("want none, got %+v", es)
	}
}

func TestBridgeEdgesAreMedium(t *testing.T) {
	m := "RCT_EXPORT_MODULE(Calendar)\nRCT_EXPORT_METHOD(addEvent:(NSString *)n)\n"
	es := link(t, map[string]string{"a.ts": jsCaller, "b.m": m})
	if len(es) == 0 {
		t.Fatal("no edge")
	}
	for _, e := range es {
		if e.Confidence != model.ConfidenceMedium {
			t.Fatalf("confidence %s", e.Confidence)
		}
	}
}

func TestBridgeAliasedLookups(t *testing.T) {
	js := "const { Calendar } = NativeModules;\nCalendar.addEvent(1);\nconst T = TurboModuleRegistry.getEnforcing('Calendar');\nT.addEvent(2);\n"
	got := Calls("a.js", []byte(js))
	if len(got) != 2 || got[0].Line != 2 || got[1].Line != 4 || got[1].Module != "Calendar" {
		t.Fatalf("got %+v", got)
	}
}

func TestBridgeSameCallTwiceOnOneLineIsOneCall(t *testing.T) {
	js := "NativeModules.Calendar.addEvent(1); NativeModules.Calendar.addEvent(2);\nconst { Calendar } = NativeModules;\nCalendar.addEvent(3) || Calendar.addEvent(4);\n"
	got := Calls("a.js", []byte(js))
	if len(got) != 2 || got[0].Line != 1 || got[1].Line != 3 {
		t.Fatalf("got %+v", got)
	}
}
