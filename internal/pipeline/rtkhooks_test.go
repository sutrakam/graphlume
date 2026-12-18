package pipeline

import (
	"context"
	"path/filepath"
	"slices"
	"testing"

	"github.com/sutrakam/graphlume/internal/store"
)

// A generated RTK Query hook runs the endpoint it is named after.
func TestBindRTKHooks(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"src/api/apiSlice.js": "import { createApi, fetchBaseQuery } from '@reduxjs/toolkit/query/react'\n\n" +
			"export const apiSlice = createApi({\n  baseQuery: fetchBaseQuery({ baseUrl: '/api' }),\n  endpoints: (builder) => ({\n" +
			"    getPost: builder.query({\n      query: (id) => `/posts/${id}`,\n    }),\n" + // line 6
			"    addPost: builder.mutation({ query: (p) => ({ url: '/posts', method: 'POST', body: p }) }),\n" + // line 9
			"  }),\n})\n\nexport const { useGetPostQuery, useLazyGetPostQuery, useAddPostMutation } = apiSlice\n",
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
		 WHERE e.index_run_id = ? AND e.kind = 'CALLS' AND e.detail LIKE 'RTK Query hook%'`, runID)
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
	want := []string{"useAddPostMutation -> addPost 9", "useGetPostQuery -> getPost 6", "useLazyGetPostQuery -> getPost 6"}
	if !slices.Equal(got, want) {
		t.Fatalf("hook edges %q, want %q", got, want)
	}
}
