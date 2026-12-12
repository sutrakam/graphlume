package templates

import "testing"

func has(us []Use, name, kind, owner string) bool {
	for _, u := range us {
		if u.Name == name && u.Kind == kind && u.Owner == owner {
			return true
		}
	}
	return false
}

func names(us []Use) []string {
	var o []string
	for _, u := range us {
		o = append(o, u.Kind+":"+u.Name)
	}
	return o
}

func TestAngularTemplateUsesMethod(t *testing.T) {
	src := []byte(`<h1>{{ title | uppercase }}</h1>
<button (click)="save(item.id)" [disabled]="!canSave">Go</button>
<li *ngFor="let row of rows; let i = index" (click)="select(row)">{{ row.name }}</li>
@if (visible) { <p>{{ 'x' }}</p> }
`)
	got := Angular("src/app/user-card.component.html", src)
	const o = "UserCardComponent"
	for _, c := range [][2]string{{"title", KindMember}, {"save", KindCall}, {"canSave", KindMember}, {"rows", KindMember}, {"select", KindCall}, {"visible", KindMember}} {
		if !has(got, c[0], c[1], o) {
			t.Errorf("missing %v on %s; got %v", c, o, names(got))
		}
	}
	for _, bad := range []string{"uppercase", "id", "name", "row", "i", "index", "let"} {
		for _, u := range got {
			if u.Name == bad {
				t.Errorf("%q must not be a use of the component; got %v", bad, names(got))
			}
		}
	}
	if got[0].Name != "title" || got[0].Line != 1 || got[0].Col != 7 {
		t.Errorf("first use = %+v, want title at 1:7", got[0])
	}
}

func TestERBUsesHelper(t *testing.T) {
	src := []byte(`<%# format_hidden(x) %>
<% items.each do |item| %>
  <%= format_price(item.price) %> <%= link_to "x", item_path(item) %> <%= @total %>
<% end %>
`)
	got := ERB("app/views/orders/index.html.erb", src)
	for _, n := range []string{"format_price", "link_to", "item_path"} {
		if !has(got, n, KindCall, "OrdersController") {
			t.Errorf("missing helper %s; got %v", n, names(got))
		}
	}
	if !has(got, "total", KindVar, "OrdersController") {
		t.Errorf("missing @total; got %v", names(got))
	}
	for _, u := range got {
		if u.Name == "item" || u.Name == "format_hidden" || u.Name == "price" || u.Name == "each" {
			t.Errorf("%q is not a helper use; got %v", u.Name, names(got))
		}
	}
}

func TestHEExUsesAssign(t *testing.T) {
	src := []byte(`<h1>Hello {@name}</h1>
<.button phx-click={JS.push("go")} class={classes(@size)}>Go</.button>
<%= for row <- @rows do %><%= format_row(row) %><% end %>
<%# @hidden %>
`)
	got := HEEx("lib/app_web/live/counter_live.html.heex", src)
	const o = "CounterLive"
	for _, c := range [][2]string{{"name", KindVar}, {"size", KindVar}, {"rows", KindVar}, {"classes", KindCall}, {"format_row", KindCall}, {"button", KindCall}} {
		if !has(got, c[0], c[1], o) {
			t.Errorf("missing %v; got %v", c, names(got))
		}
	}
	for _, u := range got {
		if u.Name == "hidden" || u.Name == "row" || u.Name == "push" {
			t.Errorf("%q must not be a use; got %v", u.Name, names(got))
		}
	}
	if m := HEEx("lib/app_web/controllers/page_html/home.html.heex", []byte("{@x}")); len(m) != 1 || m[0].Owner != "PageHTML" {
		t.Errorf("view module owner = %+v, want PageHTML", m)
	}
}

func TestRazorUsesModel(t *testing.T) {
	src := []byte("@page\n@model Shop.Pages.OrderModel\n<h1>@Model.Title</h1>\n@foreach (var l in Model.Lines) { <p>@l.Name</p> }\n<p>@Model.Total()</p>\n<p>The Model.Skip word</p>\n")
	got := Razor("Pages/Order.cshtml", src)
	for _, c := range [][2]string{{"Title", KindMember}, {"Lines", KindMember}, {"Total", KindCall}} {
		if !has(got, c[0], c[1], "OrderModel") {
			t.Errorf("missing %v; got %v", c, names(got))
		}
	}
	if len(got) != 3 {
		t.Errorf("prose must not be read; got %v", names(got))
	}
	if g := Razor("Pages/Index.cshtml", []byte("@Model.Items")); !has(g, "Items", KindMember, "IndexModel") {
		t.Errorf("page model not inferred: %v", names(g))
	}
	if g := Razor("Views/Home/Index.cshtml", []byte("@Model.Items")); !has(g, "Items", KindMember, "") || g[0].Typed {
		t.Errorf("a view with no @model has no proven owner: %+v", g)
	}
}

func TestBladeUsesVar(t *testing.T) {
	src := []byte("{{-- {{ $hidden }} --}}\n<h1>{{ $title }}</h1>\n@foreach ($items as $item)\n  {!! format_money($item->price) !!} {{ $loop->index }}\n@endforeach\n<x-card :user=\"$user\" />\n")
	got := Blade("resources/views/orders/show.blade.php", src)
	for _, c := range [][2]string{{"title", KindVar}, {"items", KindVar}, {"user", KindVar}, {"format_money", KindCall}} {
		if !has(got, c[0], c[1], "") {
			t.Errorf("missing %v; got %v", c, names(got))
		}
	}
	for _, u := range got {
		if u.Name == "item" || u.Name == "loop" || u.Name == "hidden" || u.Name == "price" {
			t.Errorf("%q must not be a use; got %v", u.Name, names(got))
		}
	}
}

func TestForDispatchesByName(t *testing.T) {
	if !Handles("a/b.component.html") || Handles("a/b.html") || !Handles("x.blade.php") {
		t.Error("Handles disagrees with the extractors")
	}
	if got := For("plain.html", []byte("{{ x }}")); got != nil {
		t.Errorf("a plain html file is not a template: %v", got)
	}
}
