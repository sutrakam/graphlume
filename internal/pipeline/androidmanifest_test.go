package pipeline

import (
	"context"
	"path/filepath"
	"slices"
	"testing"

	"github.com/sutrakam/graphlume/internal/store"
)

// The manifest instantiates the classes it declares, named relative to the
// module's namespace or in full.
func TestBindAndroidManifests(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"app/build.gradle.kts": "android {\n    namespace = \"com.example.todo\"\n}\n",
		"app/src/main/AndroidManifest.xml": "<manifest xmlns:android=\"http://schemas.android.com/apk/res/android\">\n" +
			"    <application\n        android:name=\".TodoApplication\"\n        android:label=\"Todo\">\n" + // name at line 3
			"        <activity\n            android:name=\"com.example.todo.ui.TodoActivity\"\n            android:exported=\"true\">\n" + // line 6
			"            <intent-filter>\n                <action android:name=\"android.intent.action.MAIN\" />\n            </intent-filter>\n" +
			"        </activity>\n        <service android:name=\"SyncService\" />\n" + // line 12
			"        <receiver android:name=\".Missing\" />\n" +
			"    </application>\n</manifest>\n",
		"app/src/main/java/com/example/todo/TodoApplication.kt":  "package com.example.todo\n\nclass TodoApplication : Application()\n",
		"app/src/main/java/com/example/todo/ui/TodoActivity.kt":  "package com.example.todo.ui\n\nclass TodoActivity : ComponentActivity()\n",
		"app/src/main/java/com/example/todo/sync/SyncService.kt": "package com.example.todo.sync\n\nclass SyncService : Service()\n",
	})
	dbPath := filepath.Join(t.TempDir(), "index.db")
	_, runID, _ := indexTree(t, root, dbPath)
	db, err := store.Open(context.Background(), store.Options{Path: dbPath})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	rows, err := db.QueryContext(context.Background(), `
		SELECT a.kind || ' -> ' || b.name || ' ' || e.evidence_line || ' ' || e.confidence
		  FROM edges_v e JOIN symbols a ON a.id = e.src_id JOIN symbols b ON b.id = e.dst_id
		 WHERE e.index_run_id = ? AND e.kind = 'INSTANTIATES' AND e.detail LIKE 'AndroidManifest%'`, runID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		got = append(got, s)
	}
	slices.Sort(got)
	// SyncService is not in com.example.todo, where its bare name puts it;
	// it is the one class of that name, so medium.
	want := []string{"file -> SyncService 12 medium", "file -> TodoActivity 6 high", "file -> TodoApplication 3 high"}
	if !slices.Equal(got, want) {
		t.Fatalf("manifest edges %q, want %q", got, want)
	}
}
