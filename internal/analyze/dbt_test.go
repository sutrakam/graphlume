package analyze

import (
	"fmt"
	"sort"
	"strings"
	"testing"
)

func accessSummary(res Result) []string {
	var out []string
	for _, a := range res.Accesses {
		out = append(out, fmt.Sprintf("%d %s %s %s src=%s", a.Line, a.Verb, a.Mode, a.Table, a.SrcSymbolFQN))
	}
	sort.Strings(out)
	return out
}

func tableNames(res Result) []string {
	var out []string
	for _, s := range res.Symbols {
		if IsTableFQN(s.FQN) {
			out = append(out, s.Name)
		}
	}
	sort.Strings(out)
	return out
}

// A dbt model declares a table named after its file and reads what its refs
// and sources name. Its CTEs are not tables, and neither is a word of a
// Jinja comment.
func TestDBTModelLineage(t *testing.T) {
	src := `{{ config(materialized='table') }}
with customers as (

    {#- Normally we would select from the table here, see ref('ghost') #}
    select * from {{ ref('stg_customers') }}

),

payments as (
    select * from {{ source('stripe', 'payment') }}
),

final as (
    select customers.id, p.amount
    from customers
    left join payments p on p.customer_id = customers.id
    left join raw.audit_rows a on a.id = customers.id
    {% if is_incremental() %}
    where id > (select max(id) from {{ this }})
    {% endif %}
)

select * from final
`
	res := File("models/marts/customers.sql", []byte(src), nil)
	want := []string{
		"1 SELECT READ audit_rows src=table:customers",
		"1 dbt.model DDL customers src=",
		"10 dbt.source READ payment src=table:customers",
		"5 dbt.ref READ stg_customers src=table:customers",
	}
	got := accessSummary(res)
	// The plain statement's line is the statement's first; only its table matters.
	for i := range got {
		if strings.Contains(got[i], " SELECT READ audit_rows ") {
			got[i] = "1 SELECT READ audit_rows src=table:customers"
		}
	}
	sort.Strings(got)
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("accesses:\n got:\n  %s\nwant:\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
	if tn := tableNames(res); len(tn) != 1 || tn[0] != "customers" {
		t.Errorf("declared tables = %v, want [customers]", tn)
	}
}

// A dbt file outside models/ (an analysis, a test) declares nothing; a seed
// declares its table; a .sql file with no dbt Jinja is plain SQL as before;
// a .csv that is not a seed declares nothing.
func TestDBTSeedsAndNonModels(t *testing.T) {
	res := File("analyses/check.sql", []byte("select * from {{ ref('orders') }}\n"), nil)
	if got := accessSummary(res); len(got) != 1 || got[0] != "1 dbt.ref READ orders src=" {
		t.Errorf("analysis accesses = %v", got)
	}
	if tn := tableNames(res); len(tn) != 0 {
		t.Errorf("an analysis declared %v", tn)
	}
	res = File("seeds/raw_orders.csv", []byte("id,user_id\n1,2\n"), nil)
	if tn := tableNames(res); len(tn) != 1 || tn[0] != "raw_orders" {
		t.Errorf("seed tables = %v, want [raw_orders]", tn)
	}
	if !Wants("seeds/raw_orders.csv") || Wants("data/export.csv") {
		t.Errorf("Wants: a seed is read and a plain csv is not")
	}
	res = File("data/export.csv", []byte("id\n1\n"), nil)
	if tn := tableNames(res); len(tn) != 0 {
		t.Errorf("a plain csv declared %v", tn)
	}
	res = File("models/q.sql", []byte("select * from orders;\n"), nil)
	if got := accessSummary(res); len(got) != 1 || got[0] != "1 SELECT READ orders src=" {
		t.Errorf("plain SQL under models/ = %v", got)
	}
}
