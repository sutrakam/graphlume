package db

import "testing"

// TestORMJoinTargets: a joined table is read, in each query builder and ORM
// whose join names one. The calls after "not:" have the same shape and name
// no table.
func TestORMJoinTargets(t *testing.T) {
	for _, c := range []struct {
		name, path, src string
		want            []string
	}{
		{"sqlalchemy", "q.py", `from sqlalchemy import select
from sqlalchemy.orm import Session
from app.models import User, Order, Cart
def f(s: Session):
    s.query(User).join(Order, Order.uid == User.id).outerjoin(Cart).all()
    s.execute(select(User).join(Order))
    # not:
    s.query(User).join(User.orders).all()
    ", ".join(names)
`, []string{
			"5 sqlalchemy.query READ @entity:app.models:user certain",
			"5 sqlalchemy.join READ @entity:app.models:order certain",
			"5 sqlalchemy.outerjoin READ @entity:app.models:cart certain",
			"6 sqlalchemy.select READ @entity:app.models:user certain",
			"6 sqlalchemy.join READ @entity:app.models:order certain",
			"8 sqlalchemy.query READ @entity:app.models:user certain",
		}},
		{"gorm", "q.go", `package q
import "gorm.io/gorm"
func f(db *gorm.DB) {
	db.Table("users").Joins("LEFT JOIN shop.orders o ON o.uid = users.id JOIN carts ON true").Find(&rows)
	// not:
	db.Table("users").Joins("Company").Find(&rows)
	db.Table("users").Joins("JOIN (SELECT 1) x ON true").Find(&rows)
}
`, []string{
			"4 gorm.Joins READ orders certain",
			"4 gorm.Joins READ carts certain",
			"4 gorm.Find READ users certain",
			"6 gorm.Find READ users certain",
			"7 gorm.Find READ users certain",
		}},
		{"ecto", "q.ex", `defmodule Q do
  import Ecto.Query
  alias App.{User, Order}
  def f do
    from(u in User, join: o in Order, on: o.uid == u.id, left_join: c in "carts", on: true)
    User |> join(:inner, [u], o in Order, on: o.uid == u.id) |> Repo.all()
    # not:
    from(u in User, join: o in assoc(u, :orders))
    Enum.join(names, ", ")
  end
end
`, []string{
			"5 ecto.from READ @entity:?:app.user certain",
			"5 ecto.join READ @entity:?:app.order certain",
			"5 ecto.left_join READ carts certain",
			"6 ecto.join READ @entity:?:app.order certain",
			"6 ecto.all READ @entity:?:app.user certain",
			"8 ecto.from READ @entity:?:app.user certain",
		}},
		{"knex", "q.js", `const knex = require('knex')(config);
knex('users')
  .leftJoin('orders as o', 'users.id', 'o.uid')
  // a comment inside the chain
  .join('shop.carts', function () {});
knex.select('*').from('users').innerJoin('orders', 'a', 'b');
// not:
path.join('src', 'lib');
['a'].join('b');
`, []string{
			"3 knex.leftJoin READ orders certain",
			"5 knex.join READ carts certain",
			"2 knex.leftJoin READ users certain",
			"6 knex.innerJoin READ orders certain",
			"6 knex.from READ users certain",
		}},
		{"knex imported", "q.js", `const db = require('../db');
db('users').join('orders', 'a', 'b').select();
`, []string{
			"2 knex.join READ @entity:../db:orders certain",
			"2 knex.join READ @entity:../db:users certain",
		}},
		{"kysely", "q.ts", `import { Kysely } from 'kysely';
db.selectFrom('users')
  .innerJoin('orders as o', 'o.uid', 'users.id')
  .execute();
// not:
path.join('src', 'lib');
`, []string{
			"2 kysely.selectFrom READ users certain",
			"3 kysely.innerJoin READ orders certain",
		}},
		{"drizzle", "q.ts", `import { eq } from 'drizzle-orm';
const users = pgTable('users', {});
const orders = pgTable('shop_orders', {});
db.select().from(users).leftJoin(orders, eq(a, b));
// not:
db.select().from(users).leftJoin(sub, eq(a, b));
`, []string{
			"2 drizzle.pgTable DDL users certain",
			"3 drizzle.pgTable DDL shop_orders certain",
			"4 drizzle.select READ users certain",
			"4 drizzle.leftJoin READ shop_orders certain",
			"6 drizzle.select READ users certain",
		}},
	} {
		t.Run(c.name, func(t *testing.T) { checkSummary(t, c.path, c.src, c.want) })
	}
}

func TestLaravelQueryBuilderTables(t *testing.T) {
	checkSummary(t, "app/Report.php", `<?php
namespace App;
use Illuminate\Support\Facades\DB;
class Report {
  function f($t, $c) {
    DB::table('users')->where('id', 1)->update(['a' => 1]); DB::table('logs')->get();
    DB::connection('eu')->table('orders as o')
      ->leftJoin('carts as c', 'o.id', '=', 'c.oid')
      ->where(function ($q) {
        $q->where('a', 1);
      })
      ->delete();
    DB::table('seen')->updateOrInsert(['a' => 1]);
    // not: DB::table('old')->get();
    DB::table($t)->get();
    $q = DB::table('later');
    $c->join('a', 'b');
    $c->join(', ', ' and ');
  }
}
`, []string{
		"6 eloquent.DB::table.update WRITE users certain",
		"6 eloquent.DB::table.get READ logs certain",
		"7 eloquent.DB::table.delete WRITE orders certain",
		"13 eloquent.DB::table.updateOrInsert READ_WRITE seen certain",
		"8 eloquent.leftJoin READ carts certain",
	})
	// Another library's DB, by import and by namespace.
	for _, head := range []string{"namespace App;\nuse App\\Support\\DB;", "namespace App;"} {
		checkSummary(t, "app/Other.php", "<?php\n"+head+"\nDB::table('users')->get();\n", nil)
	}
	checkSummary(t, "routes/web.php", "<?php\nRoute::get('/', fn () => DB::table('users')->get());\n",
		[]string{"2 eloquent.DB::table.get READ users certain"})
}

func TestPrismaTransactionClient(t *testing.T) {
	checkSummary(t, "a.ts", `import { Prisma, PrismaClient } from "@prisma/client";
const prisma = new PrismaClient();
await prisma.$transaction(async (tx) => {
  await tx.user.create({ data });
  await this.tx.cart.create({ data });
}, { timeout: 1 });
await tx.order.findMany();
async function move(client: Prisma.TransactionClient, id: number): Promise<void> {
  await client.stock.update({ where: { id } });
}
function other(client: Api) { return client.stock.update({}); }
queue.$transaction(async (t) => { await t.job.create({}); });
await prisma.$transaction([prisma.log.create({ data })]);
`, []string{
		"4 prisma.create WRITE user",
		"9 prisma.update WRITE stock",
		"13 prisma.create WRITE log",
	})
	checkSummary(t, "b.ts", `import { db } from "@/lib/db";
await db.$transaction(async (tx) => { await tx.post.delete({}); });
`, []string{"2 prisma.delete WRITE @entity:@/lib/db:post"})
}
