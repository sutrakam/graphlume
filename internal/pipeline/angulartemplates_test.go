package pipeline

import (
	"context"
	"path/filepath"
	"slices"
	"testing"

	"github.com/sutrakam/graphlume/internal/store"
)

// An Angular component's template file calls the component's methods and
// renders other components by selector; an inline template does the same
// from the class.
func TestBindAngularTemplates(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"src/app/article.component.ts": `import { Component } from '@angular/core';

@Component({
  selector: 'app-article-page',
  templateUrl: './article.component.html',
})
export class ArticleComponent {
  canModify = false;
  deleteArticle(): void {}
  onToggleFavorite(f: boolean): void {}
  private hidden(): void {}
}
`,
		"src/app/article.component.html": `<div>
  <button (click)="deleteArticle()">Delete</button>
  @if (canModify) {
    <app-favorite-button (toggle)="onToggleFavorite($event)"></app-favorite-button>
  }
  {{ unknown() }}
</div>
`,
		"src/app/favorite-button.component.ts": `import { Component } from '@angular/core';

@Component({
  selector: 'app-favorite-button',
  template: ` + "`" + `<button (click)="toggleFavorite()">Fav</button>` + "`" + `,
})
export class FavoriteButtonComponent {
  toggleFavorite(): void {}
}
`,
		"src/app/preview.component.ts": `import { Component } from '@angular/core';

@Component({
  selector: 'app-article-preview',
  template: ` + "`" + `
    <div>
      <app-favorite-button></app-favorite-button>
    </div>` + "`" + `,
})
export class ArticlePreviewComponent {}
`,
	})
	dbPath := filepath.Join(t.TempDir(), "index.db")
	_, runID, _ := indexTree(t, root, dbPath)
	db, err := store.Open(context.Background(), store.Options{Path: dbPath})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	rows, err := db.QueryContext(context.Background(), `
		SELECT e.kind || ' ' || a.name || ' -> ' || b.name || ' ' || e.evidence_line || ' ' || e.confidence
		  FROM edges_v e
		  JOIN symbols a ON a.id = e.src_id JOIN symbols b ON b.id = e.dst_id
		 WHERE e.index_run_id = ? AND e.detail LIKE 'template%'`, runID)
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
	want := []string{
		"CALLS (top level of src/app/article.component.html) -> deleteArticle 2 high",
		"CALLS (top level of src/app/article.component.html) -> onToggleFavorite 4 high",
		"CALLS FavoriteButtonComponent -> toggleFavorite 5 high",
		"INSTANTIATES (top level of src/app/article.component.html) -> FavoriteButtonComponent 4 high",
		"INSTANTIATES ArticlePreviewComponent -> FavoriteButtonComponent 7 high",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("template edges:\n got  %q\n want %q", got, want)
	}
}

// A component registered with app.component is rendered by templates that do
// not import it.
func TestBindVueGlobalComponents(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"src/plugins/global-components.ts": "import type { App } from 'vue'\nimport AppLink from 'src/components/AppLink.vue'\n\nexport default function register(app: App): void {\n  app.component('AppLink', AppLink)\n}\n",
		"src/components/AppLink.vue":       "<template><a><slot /></a></template>\n<script setup lang=\"ts\">\nconst to = 1\n</script>\n",
		"src/components/Nav.vue":           "<template>\n  <nav>\n    <AppLink name=\"home\">Home</AppLink>\n  </nav>\n</template>\n<script setup lang=\"ts\">\nconst x = 1\n</script>\n",
		"src/components/Footer.vue":        "<template>\n  <app-link name=\"about\" />\n</template>\n",
		"src/components/Plain.vue":         "<template>\n  <p>no link</p>\n</template>\n<script setup lang=\"ts\">\nconst s = '<AppLink>'\n</script>\n",
	})
	dbPath := filepath.Join(t.TempDir(), "index.db")
	_, runID, _ := indexTree(t, root, dbPath)
	db, err := store.Open(context.Background(), store.Options{Path: dbPath})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	rows, err := db.QueryContext(context.Background(), `
		SELECT a.name || ' -> ' || b.name || ' ' || e.evidence_line
		  FROM edges_v e JOIN symbols a ON a.id = e.src_id JOIN symbols b ON b.id = e.dst_id
		 WHERE e.index_run_id = ? AND e.kind = 'INSTANTIATES' AND e.detail LIKE 'global component%'`, runID)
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
	if want := []string{"Footer -> AppLink 2", "Nav -> AppLink 3"}; !slices.Equal(got, want) {
		t.Fatalf("global component edges %q, want %q", got, want)
	}
}
