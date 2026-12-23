package parse

import (
	"fmt"
	"slices"
	"testing"
)

// templateRefs renders the bare calls of a result as "line name".
func templateRefs(res *Result) []string {
	var out []string
	for _, r := range res.References {
		if r.Kind == "reference.call" && r.Receiver == "" {
			out = append(out, fmt.Sprintf("%d %s", r.Range.Start.Line, r.Name))
		}
	}
	slices.Sort(out)
	return out
}

// A Vue template's event handlers, bindings and interpolations call the
// script's own functions and imported ones; template locals, globals and
// member calls are not read.
func TestVueTemplateCalls(t *testing.T) {
	src := `<template>
  <button @click="onDelete">x</button>
  <form v-on:submit.prevent="save(form)" :title="fmt(date)">
    <li v-for="item in items" :key="item.id">{{ label(item) }} {{ $t('x') }} {{ store.load() }}</li>
  </form>
</template>
<script setup lang="ts">
import { fmt } from './fmt'
const onDelete = async () => {}
function save(f) {}
function label(i) { return i }
const items = []
</script>
`
	got := templateRefs(parse(t, "src/components/Meta.vue", src))
	for _, want := range []string{"2 onDelete", "3 save", "3 fmt", "4 label"} {
		if !slices.Contains(got, want) {
			t.Errorf("no call %q in %q", want, got)
		}
	}
	for _, r := range got {
		switch r[2:] {
		case "items", "item", "$t", "load":
			t.Errorf("%q is not a call of the script", r)
		}
	}
}

func TestSvelteTemplateCalls(t *testing.T) {
	src := `<script>
	import { format } from '$lib/fmt';
	function toggle() {}
	function remove(id) {}
	export let items = [];
</script>

<button on:click={toggle}>t</button>
<button onclick={() => remove(1)}>r</button>
{#each items as item}
	<p>{format(item.date)}</p>
{/each}
`
	got := templateRefs(parse(t, "src/lib/List.svelte", src))
	for _, want := range []string{"8 toggle", "9 remove", "11 format"} {
		if !slices.Contains(got, want) {
			t.Errorf("no call %q in %q", want, got)
		}
	}
}

// ArticleList/index.svelte defines ArticleList, and a page that imports it by
// that path renders ArticleList.
func TestIndexComponentIsNamedByItsDirectory(t *testing.T) {
	res := parse(t, "src/lib/ArticleList/index.svelte", "<script>\n\texport let articles;\n</script>\n<ul>{articles.length}</ul>\n")
	if !hasSymbol(res, "ArticleList", "") || hasSymbol(res, "index", "") {
		t.Fatalf("index.svelte symbols: %v", symbolNames(res))
	}
	page := parse(t, "src/routes/+page.svelte", "<script>\n\timport ArticleList from '$lib/ArticleList/index.svelte';\n</script>\n<ArticleList articles={[]} />\n")
	if got := templateRefs(page); !slices.Contains(got, "4 ArticleList") {
		t.Fatalf("page refs: %q", got)
	}
}
