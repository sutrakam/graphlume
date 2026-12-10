package pipeline

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
)

// TestNativeBridgeLinksJSCallToObjCExport reads a mixed tree and returns the
// native file and method each JS call reaches.
func TestNativeBridgeLinksJSCallToObjCExport(t *testing.T) {
	root := t.TempDir()
	write := func(rel, body string) {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("ios/Calendar.m", "@implementation RCTCalendar\nRCT_EXPORT_MODULE(Calendar)\nRCT_EXPORT_METHOD(addEvent:(NSString *)n)\n{\n}\n@end\n")
	write("app/main.ts", "import { NativeModules } from 'react-native';\nfunction run() {\n  NativeModules.Calendar.addEvent('x');\n  NativeModules.Calendar.nope('x');\n}\n")
	hook := nativeBridge(root, []string{"ios/Calendar.m", "app/main.ts"})
	if hook == nil {
		t.Fatal("no hook for a tree with a native file")
	}
	got := hook(registry.FileRefs{Path: "app/main.ts", Language: "typescript"})
	if len(got) != 1 || got[0].Path != "ios/Calendar.m" || got[0].Method != "addEvent" || got[0].Line != 3 {
		t.Fatalf("links = %+v", got)
	}
}
