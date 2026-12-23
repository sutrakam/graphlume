package db

import (
	"fmt"
	"strings"
	"testing"
)

// ormSummary renders each statement as "line verb ACCESS table [certain]".
func ormSummary(path, src string) []string {
	var out []string
	for _, s := range ORMStatements(path, []byte(src)) {
		c := ""
		if s.Certain {
			c = " certain"
		}
		out = append(out, fmt.Sprintf("%d %s %s %s%s", s.Line, s.Verb, s.Access, strings.Join(s.Tables, ","), c))
	}
	return out
}

func checkSummary(t *testing.T, path, src string, want []string) {
	t.Helper()
	got := ormSummary(path, src)
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("%s:\n got:\n  %s\nwant:\n  %s", path, strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
}

func TestORMDjangoTables(t *testing.T) {
	src := `from django.db import models

class Order(models.Model):
    total = models.IntegerField()

class Invoice(models.Model):
    class Meta:
        db_table = "billing_invoices"

def run(pk):
    Order.objects.filter(pk=pk).first()
    Order.objects.create(total=1)
    Invoice.objects.filter(a=1).update(b=2)
    Order.objects.get_or_create(total=2)
`
	checkSummary(t, "shop/models.py", src, []string{
		"3 django.model DDL shop_order",
		"6 django.model DDL billing_invoices certain",
		"11 django.filter READ shop_order",
		"12 django.create WRITE shop_order",
		"13 django.update WRITE billing_invoices certain",
		"14 django.get_or_create READ_WRITE shop_order",
	})
	checkSummary(t, "x.py", "class Order(Base):\n    pass\n\ndef f():\n    Order.objects.all()\n", nil)
}

func TestORMEFCoreTables(t *testing.T) {
	src := `using Microsoft.EntityFrameworkCore;

[Table("customers")]
public class Customer { }
public class Order { }

public class AppDb : DbContext {
    public DbSet<Customer> Customers { get; set; }
    public DbSet<Order> Orders { get; set; }
}

public class Svc {
    void Run() {
        var x = _db.Orders.Where(o => o.Id == 1).ToList();
        _db.Orders.Add(new Order());
        _db.Customers.Remove(c);
    }
}
`
	checkSummary(t, "Svc.cs", src, []string{
		"8 efcore.DbSet DDL customers certain",
		"9 efcore.DbSet DDL orders",
		"14 efcore.Where READ orders",
		"15 efcore.Add WRITE orders",
		"16 efcore.Remove WRITE customers certain",
	})
}

func TestORMTypeORMTables(t *testing.T) {
	src := `import { Entity, Repository } from "typeorm";

@Entity("people")
export class Person {}

@Entity()
export class OrderItem {}

class Svc {
  constructor(@InjectRepository(Person) private people: Repository<Person>, private items: Repository<OrderItem>) {}
  run() {
    this.people.find();
    this.items.save(x);
  }
}
`
	checkSummary(t, "a.ts", src, []string{
		"4 typeorm.entity DDL people certain",
		"7 typeorm.entity DDL order_item",
		"12 typeorm.find READ people certain",
		"13 typeorm.save WRITE order_item",
	})
}

func TestORMActiveRecordTables(t *testing.T) {
	src := `class Order < ApplicationRecord
end

class Person < ApplicationRecord
  self.table_name = "ppl"
end

Order.where(a: 1).first
Person.create(name: "x")
Order.where(a: 1).update_all(b: 2)
`
	checkSummary(t, "app/models/order.rb", src, []string{
		"1 activerecord.model DDL orders",
		"4 activerecord.model DDL ppl certain",
		"8 activerecord.where READ orders",
		"9 activerecord.create WRITE ppl certain",
		"10 activerecord.update_all WRITE orders",
	})
}

func TestORMEloquentTables(t *testing.T) {
	src := `<?php
use Illuminate\Database\Eloquent\Model;

class Flight extends Model {}

class Legacy extends Model {
    protected $table = 'old_flights';
}

Flight::where('a', 1)->get();
Flight::create(['a' => 1]);
Legacy::find(1);
`
	checkSummary(t, "app/Flight.php", src, []string{
		"4 eloquent.model DDL flights",
		"6 eloquent.model DDL old_flights certain",
		"10 eloquent.where READ flights",
		"11 eloquent.create WRITE flights",
		"12 eloquent.find READ old_flights certain",
	})
}

func TestORMSequelizeTables(t *testing.T) {
	src := `const { Sequelize, Model } = require('sequelize');
const User = sequelize.define('User', { name: DataTypes.STRING });
const Post = sequelize.define('Post', {}, { tableName: 'blog_posts' });

async function f() {
  await User.findAll();
  await Post.destroy({ where: {} });
}
`
	checkSummary(t, "m.js", src, []string{
		"2 sequelize.define DDL users",
		"3 sequelize.define DDL blog_posts certain",
		"6 sequelize.findAll READ users",
		"7 sequelize.destroy WRITE blog_posts certain",
	})
}

func TestORMDrizzleTables(t *testing.T) {
	src := `import { pgTable } from "drizzle-orm/pg-core";
export const users = pgTable("users", { id: serial("id") });

async function f() {
  await db.select().from(users);
  await db.insert(users).values({});
  await db.delete(users);
}
`
	checkSummary(t, "s.ts", src, []string{
		"2 drizzle.pgTable DDL users certain",
		"5 drizzle.select READ users certain",
		"6 drizzle.insert WRITE users certain",
		"7 drizzle.delete WRITE users certain",
	})
}

func TestORMMongooseTables(t *testing.T) {
	src := `const mongoose = require('mongoose');
const Cat = mongoose.model('Cat', schema);
const Dog = mongoose.model('Dog', schema, 'doggos');
async function f() {
  await Cat.find({});
  await Dog.deleteMany({});
}
`
	checkSummary(t, "m.js", src, []string{
		"2 mongoose.model DDL cats",
		"3 mongoose.model DDL doggos certain",
		"5 mongoose.find READ cats",
		"6 mongoose.deleteMany WRITE doggos certain",
	})
}

func TestORMEntTables(t *testing.T) {
	src := `package schema

import "entgo.io/ent"

type User struct{ ent.Schema }

type Pet struct{ ent.Schema }

func (Pet) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "pets_tbl"}}
}

func f(client *ent.Client) {
	client.User.Query().All(ctx)
	client.Pet.Create().Save(ctx)
}
`
	checkSummary(t, "schema/u.go", src, []string{
		"5 ent.schema DDL users",
		"7 ent.schema DDL pets_tbl certain",
		"14 ent.Query READ users",
		"15 ent.Create WRITE pets_tbl certain",
	})
}

// The entity is declared in user.entity.ts and its repository is a property
// of the service in user.service.ts. The service's queries are staged as
// references to the imported class.
func TestORMTypeORMRepositoryOfAnImportedEntity(t *testing.T) {
	src := `import { InjectRepository } from '@nestjs/typeorm';
import { Repository, getRepository } from 'typeorm';
import { UserEntity } from './user.entity';
import { Comment as C, ArticleEntity } from '../article/article.entity';

export class UserService {
  constructor(
    @InjectRepository(UserEntity)
    private readonly userRepository: Repository<UserEntity>,
    private readonly comments: Repository<C>,
  ) {}

  async findAll() {
    await this.comments.delete({ id: 1 });
    return await this.userRepository.find();
  }

  async one() {
    return getRepository(ArticleEntity).findOne({ id: 1 });
  }
}
`
	checkSummary(t, "src/user/user.service.ts", src, []string{
		"14 typeorm.delete WRITE @entity:../article/article.entity:comment certain",
		"15 typeorm.find READ @entity:./user.entity:userentity certain",
		"19 typeorm.findOne READ @entity:../article/article.entity:articleentity certain",
	})
}
