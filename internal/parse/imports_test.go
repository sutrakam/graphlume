package parse

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/pkg/model"
)

func importPaths(res *Result) []string {
	out := make([]string, 0, len(res.Imports))
	for _, i := range res.Imports {
		out = append(out, i.Path)
	}
	return out
}

func hasImport(res *Result, path string) bool {
	for _, i := range res.Imports {
		if i.Path == path {
			return true
		}
	}
	return false
}

// TestImportExtraction covers the languages the resolver will target first.
// Imports are what let a binding be high-confidence rather than a name match,
// so a regression here silently degrades every downstream edge.
func TestImportExtraction(t *testing.T) {
	cases := []struct {
		file string
		src  string
		want []string
	}{
		{
			"service.go",
			`package pay

import (
	"context"
	"fmt"

	"github.com/pay/repository"
	notify "github.com/pay/notification"
)

func A() {}`,
			[]string{"context", "fmt", "github.com/pay/repository", "github.com/pay/notification"},
		},
		{
			"Service.java",
			`package com.pay;

import com.pay.repository.TransactionRepository;
import java.util.List;

class A {}`,
			[]string{"com.pay.repository.TransactionRepository", "java.util.List"},
		},
		{
			"service.py",
			`import os
from app.service import TransactionService
`,
			[]string{"os", "app.service"},
		},
		{
			"service.ts",
			`import { TransactionService } from "./service";
import * as fs from "fs";`,
			[]string{"./service", "fs"},
		},
		{
			"service.rb",
			`require "json"
require_relative "./helpers"

class TransactionService
  def initialize; end
end
`,
			[]string{"json", "./helpers"},
		},
		{
			"Service.php",
			`<?php
namespace App;

use App\Repository\TransactionRepository;
use App\Notification\NotificationService;

require 'bootstrap.php';
include 'config.php';

class TransactionService {}
`,
			// `use` paths are written with dots, the form the resolver splits.
			[]string{"App.Repository.TransactionRepository", "App.Notification.NotificationService", "bootstrap.php", "config.php"},
		},
		{
			"Service.cs",
			`using System;
using System.Collections.Generic;
using Pay = Pay.Repository;

namespace Pay {
    class TransactionService {}
}
`,
			[]string{"System", "System.Collections.Generic"},
		},
		{
			"Service.kt",
			`package pay

import pay.repository.TransactionRepository
import pay.notification.NotificationService

class TransactionService
`,
			[]string{"pay.repository.TransactionRepository", "pay.notification.NotificationService"},
		},
		{
			// The scala grammar has no node spanning a whole dotted import
			// path, so scalaImports (lang_scala.go) reads the siblings. A
			// selector import is one row per name, and a `_` wildcard is the
			// package.
			"Service.scala",
			`package pay

import pay.repository.TransactionRepository
import pay.notification.{NotificationService, Alerter}
import pay.util._

class TransactionService
`,
			[]string{"pay.repository.TransactionRepository", "pay.notification.NotificationService", "pay.notification.Alerter", "pay.util"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.file, func(t *testing.T) {
			res := parse(t, tc.file, tc.src)
			for _, want := range tc.want {
				if !hasImport(res, want) {
					t.Errorf("missing import %q; got %v", want, importPaths(res))
				}
			}
		})
	}
}

// TestImportQuotesAreStripped: a path stored as `"fmt"` would never match a
// package name during resolution.
func TestImportQuotesAreStripped(t *testing.T) {
	res := parse(t, "x.go", "package p\nimport \"context\"\n")
	for _, i := range res.Imports {
		if len(i.Path) > 0 && (i.Path[0] == '"' || i.Path[0] == '`' || i.Path[0] == '\'') {
			t.Errorf("import path retains quoting: %q", i.Path)
		}
	}
	if !hasImport(res, "context") {
		t.Errorf("expected unquoted 'context'; got %v", importPaths(res))
	}
}

func TestImportAliasCaptured(t *testing.T) {
	res := parse(t, "x.go", `package p

import notify "github.com/pay/notification"
`)
	var found bool
	for _, i := range res.Imports {
		if i.Path == "github.com/pay/notification" {
			found = true
			if i.Alias != "notify" {
				t.Errorf("alias = %q, want notify", i.Alias)
			}
		}
	}
	if !found {
		t.Errorf("aliased import not captured; got %v", importPaths(res))
	}
}

// TestGoDotImportKeepsItsDot: `import . "pkg"` puts the package's exported
// names in the file's scope, and the resolver can only honour that if the row
// says so.
func TestGoDotImportKeepsItsDot(t *testing.T) {
	res := parse(t, "x.go", `package p

import (
	. "github.com/pay/matchers"
	_ "github.com/pay/driver"
)
`)
	got := map[string]string{}
	for _, i := range res.Imports {
		got[i.Path] = i.Alias
	}
	if a, ok := got["github.com/pay/matchers"]; !ok || a != "." {
		t.Errorf("dot import = %q (present %v), want alias \".\"", a, ok)
	}
}

// TestImportsAreDeduplicated guards the overlapping Go patterns: the aliased
// and unaliased import_spec rules both match an aliased import.
func TestImportsAreDeduplicated(t *testing.T) {
	res := parse(t, "x.go", `package p

import (
	alias "github.com/a/b"
	"github.com/c/d"
)
`)
	seen := map[string]int{}
	for _, i := range res.Imports {
		seen[i.Path]++
	}
	for path, n := range seen {
		if n > 1 {
			t.Errorf("import %q appears %d times; deduplication failed", path, n)
		}
	}
}

func TestImportsDeterministic(t *testing.T) {
	src := `package p

import (
	"zebra"
	"alpha"
	"middle"
)
`
	first := importPaths(parse(t, "x.go", src))
	for i := 0; i < 10; i++ {
		got := importPaths(parse(t, "x.go", src))
		if len(got) != len(first) {
			t.Fatalf("run %d: count changed", i)
		}
		for j := range got {
			if got[j] != first[j] {
				t.Fatalf("run %d: order changed\n first=%v\n got  =%v", i, first, got)
			}
		}
	}
}

func TestNoImportsIsNotAnError(t *testing.T) {
	res := parse(t, "x.go", "package p\n\nfunc A() {}\n")
	if len(res.Imports) != 0 {
		t.Errorf("expected no imports, got %v", importPaths(res))
	}
	if res.Status == StatusFailed {
		t.Error("a file without imports must not be a failure")
	}
}

// TestMalformedImportsDoNotFail: a half-typed import in an editor buffer is a
// normal state for the file watcher to encounter.
func TestMalformedImportsDoNotFail(t *testing.T) {
	p := parserFor(t, "x.go")
	for _, src := range []string{
		"package p\nimport (",
		"package p\nimport \"unterminated",
		"package p\nimport ( \"a\" \"b\"",
	} {
		res, err := p.Parse(context.Background(), "x.go", []byte(src))
		if err != nil {
			t.Fatalf("run-level error on malformed import: %v", err)
		}
		if res == nil {
			t.Fatal("nil result")
		}
	}
}

// importPathsFor maps a language name to a probe filename and returns the
// import paths extracted from src. Reuses the parse/importPaths harness
// above rather than adding a second one.
func importPathsFor(t *testing.T, lang, src string) []string {
	t.Helper()
	files := map[string]string{
		"typescript": "probe.ts",
		"tsx":        "probe.tsx",
		"javascript": "probe.js",
	}
	file, ok := files[lang]
	if !ok {
		t.Fatalf("importPathsFor: no probe file for language %q", lang)
	}
	return importPaths(parse(t, file, src))
}

// containsPath reports whether want is present in paths.
func containsPath(paths []string, want string) bool {
	for _, p := range paths {
		if p == want {
			return true
		}
	}
	return false
}

// A barrel file re-exports its package's public surface. Without an edge for
// `export ... from`, the barrel imports nothing, so every consumer that goes
// through it dead-ends — which in a frontend package is most consumers.
func TestReExportsProduceImportEdges(t *testing.T) {
	cases := []struct {
		lang string
		src  string
		want []string
	}{
		{
			lang: "typescript",
			src: `export { Button } from './button'
export * from './icons'
export type { Props } from './types'
`,
			want: []string{"./button", "./icons", "./types"},
		},
		{
			lang: "tsx",
			src: `export { Button } from './button'
export * from './icons'
`,
			want: []string{"./button", "./icons"},
		},
		{
			lang: "javascript",
			src: `export { handler } from './handler'
export * from './util'
`,
			want: []string{"./handler", "./util"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.lang, func(t *testing.T) {
			paths := importPathsFor(t, tc.lang, tc.src)
			for _, want := range tc.want {
				if !containsPath(paths, want) {
					t.Errorf("%s: no import edge for %q; got %v", tc.lang, want, paths)
				}
			}
		})
	}
}

// A local re-export names no module and must produce no edge.
func TestLocalReExportProducesNoImportEdge(t *testing.T) {
	paths := importPathsFor(t, "typescript", "const x = 1\nexport { x }\n")
	if len(paths) != 0 {
		t.Errorf("export without a from clause must produce no import edge; got %v", paths)
	}
}

// parseAs parses source as a named grammar, for the files whose extension does
// not say it (an Objective-C .m is also a MATLAB one).
func parseAs(t *testing.T, language, path, src string) *Result {
	t.Helper()
	res, err := NewRegistry().ForLanguage(language).Parse(context.Background(), path, []byte(src))
	if err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}
	return res
}

func importAlias(res *Result, path string) (string, bool) {
	for _, i := range res.Imports {
		if i.Path == path {
			return i.Alias, true
		}
	}
	return "", false
}

// A Swift import names a module and no file. Every form reduces to the module,
// and a framework is recorded like any other: it is the resolver, which knows
// the repository's directories, that finds no module of that name.
func TestSwiftImports(t *testing.T) {
	res := parse(t, "Sources/App/Cart.swift", `import Foundation
import UIKit
@testable import Core
import struct Billing.Money
import Shop.Models

final class Cart {}
`)
	for _, want := range []string{"Foundation", "UIKit", "Core", "Billing", "Shop"} {
		if !hasImport(res, want) {
			t.Errorf("missing import %q; got %v", want, importPaths(res))
		}
	}
	if hasImport(res, "Billing.Money") || hasImport(res, "Shop.Models") {
		t.Errorf("a declaration or a submodule was recorded as the module: %v", importPaths(res))
	}
}

// A Dart URI names a file. The parser rewrites it to the file's repository
// path without the extension, resolving a relative one against the importing
// file and a package: one against lib/, and drops the SDK.
func TestDartImports(t *testing.T) {
	res := parse(t, "lib/src/cart.dart", `import 'dart:io';
import 'package:flutter/material.dart';
import 'package:shop/src/util.dart' as u;
import '../pricing.dart' show discount, Tax;
import 'models/item.dart';
export 'api.dart';
part 'cart.g.dart';

class Cart {}
`)
	for _, want := range []string{"lib/material", "lib/src/util", "lib/pricing", "lib/src/models/item", "lib/src/api", "lib/src/cart.g"} {
		if !hasImport(res, want) {
			t.Errorf("missing import %q; got %v", want, importPaths(res))
		}
	}
	for _, p := range importPaths(res) {
		if p == "dart:io" || p == "io" || strings.HasSuffix(p, ".dart") {
			t.Errorf("import %q was not rewritten", p)
		}
	}
	if alias, ok := importAlias(res, "lib/src/util"); !ok || alias != "u" {
		t.Errorf("`as u` alias = %q, want u", alias)
	}
	// An export and a part name a file without importing it: the row says so.
	if alias, ok := importAlias(res, "lib/src/api"); !ok || alias != ModuleExport {
		t.Errorf("`export` alias = %q, want %q", alias, ModuleExport)
	}
	if alias, ok := importAlias(res, "lib/src/cart.g"); !ok || alias != ModuleInclude {
		t.Errorf("`part` alias = %q, want %q", alias, ModuleInclude)
	}
	if alias, ok := importAlias(res, "lib/src/models/item"); !ok || alias != "" {
		t.Errorf("a plain import has alias %q, want none", alias)
	}
}

// A quoted include names a header of the repository. A framework header is
// recorded by the header's name alone (where the framework keeps it is the
// build's choice); a system header with no framework and an `@import` module
// are not recorded. The path is
// kept as written and also joined to the importing file's directory, because a
// quoted include is looked for there first.
func TestObjCImports(t *testing.T) {
	res := parseAs(t, "objc", "Shop/Cart.m", `#import <Foundation/Foundation.h>
#import "Models/Item.h"
#include "util.h"
#include <stdio.h>
@import UIKit;

@implementation Cart
@end
`)
	for _, want := range []string{"Models/Item", "Shop/Models/Item", "util", "Shop/util", "Foundation"} {
		if !hasImport(res, want) {
			t.Errorf("missing import %q; got %v", want, importPaths(res))
		}
	}
	for _, p := range importPaths(res) {
		if strings.Contains(p, "/Foundation") || strings.Contains(p, "<") || strings.Contains(p, "stdio") || strings.Contains(p, "UIKit") || strings.HasSuffix(p, ".h") {
			t.Errorf("unexpected import %q", p)
		}
	}
}

// C and C++: a quoted include names the file it reaches by its stem, so that
// `#include "util.h"` covers util.h and the util.c beside it. The path is kept as
// written and also joined to the including file's directory (a header on the
// include path, and one beside the file); `..` is resolved in the joined one. An
// angle-bracket include is kept as written only, and an absolute one names nothing.
func TestCAndCPPIncludeImports(t *testing.T) {
	for _, lang := range []string{"c", "cpp"} {
		res := parseAs(t, lang, "src/app/main.c", `#include <stdio.h>
#include <util/log.hh>
#include "util.h"
#include "../include/shape.hpp"
#include "detail/math.inl"
#include "/abs/path.h"

int main(void) { return 0; }
`)
		for _, want := range []string{"stdio", "util/log", "util", "src/app/util", "src/include/shape", "detail/math", "src/app/detail/math"} {
			if !hasImport(res, want) {
				t.Errorf("%s: missing import %q; got %v", lang, want, importPaths(res))
			}
		}
		for _, p := range importPaths(res) {
			if strings.HasSuffix(p, ".h") || strings.HasSuffix(p, ".hpp") || strings.HasSuffix(p, ".inl") || strings.HasPrefix(p, "..") || strings.HasPrefix(p, "/") || strings.Contains(p, "src/app/stdio") || strings.Contains(p, "src/app/util/log") {
				t.Errorf("%s: unexpected import %q", lang, p)
			}
		}
	}
}

// `require` is a function call, so the path is the string argument, and the
// alias is the local the module is bound to.
func TestLuaImports(t *testing.T) {
	res := parse(t, "src/app/cart.lua", `local json = require("cjson")
local util = require "app.util"
local Order = require('app.models.order')
require("app.boot")
Shared = require("app.shared")

local function f()
  return require(name)
end
`)
	cases := map[string]string{
		"cjson": "json", "app.util": "util", "app.models.order": "Order", "app.boot": "", "app.shared": "Shared",
	}
	for path, alias := range cases {
		got, ok := importAlias(res, path)
		if !ok {
			t.Errorf("missing import %q; got %v", path, importPaths(res))
		} else if got != alias {
			t.Errorf("import %q has alias %q, want %q", path, got, alias)
		}
	}
	if len(res.Imports) != len(cases) {
		t.Errorf("imports = %v, want exactly %d (a computed require names no module)", importPaths(res), len(cases))
	}
}

// `source` and `.` name a file. A path relative to the script, or opened by one
// of the spellings of the script's own directory, names a file of the
// repository; a path built from any other variable, an absolute one and a home
// directory name none.
func TestBashImports(t *testing.T) {
	res := parse(t, "scripts/deploy.sh", `source ./lib/log.sh
. lib/net.sh
source "$(dirname "$0")/common.sh"
source "$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/paths.sh"
. "${BASH_SOURCE%/*}/env.bash"
source "$SCRIPT_DIR/lib/retry.sh"
source "${SCRIPT_DIR}"/lib/quote.sh
source ../shared/util.sh

source "$HOME/.profile"
source "$LIB_DIR/x.sh"
source /etc/profile
source ~/.bashrc
source "$1"
echo source other.sh
`)
	for _, want := range []string{
		"scripts/lib/log", "lib/log", "scripts/lib/net", "lib/net", "scripts/common", "scripts/paths",
		"scripts/env", "scripts/lib/retry", "scripts/lib/quote", "shared/util",
	} {
		if !hasImport(res, want) {
			t.Errorf("missing import %q; got %v", want, importPaths(res))
		}
	}
	// A path from the script's directory is not also read as the working
	// directory's.
	for _, bad := range []string{"common", "paths", "env", "lib/retry", "lib/quote"} {
		if hasImport(res, bad) {
			t.Errorf("import %q is relative to the script and was also recorded as written: %v", bad, importPaths(res))
		}
	}
	if len(res.Imports) != 10 {
		t.Errorf("imports = %v, want 10 (a variable, absolute or home path names no file)", importPaths(res))
	}
}

// bats's `load` names a file beside the test, and only in a .bats file: in any
// other it is a command of the script's own.
func TestBashLoadIsBats(t *testing.T) {
	bats := parseAs(t, "bash", "test/deploy.bats", "load helper\nload '../scripts/lib/net'\nsource \"$BATS_TEST_DIRNAME/../deploy.sh\"\n")
	for _, want := range []string{"test/helper", "scripts/lib/net", "deploy"} {
		if !hasImport(bats, want) {
			t.Errorf("missing import %q; got %v", want, importPaths(bats))
		}
	}
	if len(bats.Imports) != 3 {
		t.Errorf("imports = %v, want 3", importPaths(bats))
	}
	plain := parse(t, "scripts/run.sh", "load helper\n")
	if len(plain.Imports) != 0 {
		t.Errorf("`load` outside a .bats file is no import: %v", importPaths(plain))
	}
}

// `source` names a file, relative to the script and as written; `library`
// names a package; a package that ships with R and a path built at run time
// name nothing.
func TestRImports(t *testing.T) {
	res := parse(t, "analysis/run.R", `source("helpers.R")
source('R/util.R', local = TRUE)
source(file.path("R", "paths.R"))
sys.source(here::here("R", "io.R"), envir = env)
library(dplyr)
library("jsonlite")
require(testthat)
requireNamespace("cli", quietly = TRUE)
library(stats)
library(utils)
source(paste0(dir, "/x.R"))
source("/abs/y.R")
source("~/z.R")
library(pkg, character.only = TRUE)
`)
	for _, want := range []string{
		"analysis/helpers", "helpers", "analysis/R/util", "R/util", "analysis/R/paths", "R/paths",
		"analysis/R/io", "R/io", "dplyr", "jsonlite", "testthat", "cli", "pkg",
	} {
		if !hasImport(res, want) {
			t.Errorf("missing import %q; got %v", want, importPaths(res))
		}
	}
	if len(res.Imports) != 13 {
		t.Errorf("imports = %v, want 13 (a base package, a computed path and an absolute one name no file)", importPaths(res))
	}
	for _, i := range res.Imports {
		if i.Alias != "" {
			t.Errorf("import %q kept alias %q", i.Path, i.Alias)
		}
	}
}

// Every Elixir directive is a row that names a module, with the directive in
// the alias, and the functions of a module are qualified by it.
func TestElixirImports(t *testing.T) {
	res := parse(t, "lib/shop/cart.ex", `defmodule Shop.Cart do
  alias Shop.Money
  alias Shop.Billing.Invoice, as: Inv
  alias Shop.{Tax, Billing.Order}
  import Shop.Util
  import Shop.Fmt, only: [fmt: 1, pad: 2]
  require Logger
  require Shop.Mod, as: M
  use Shop.Worker, retries: 3
  import :lists

  def total(c), do: c

  defmodule Line do
    def price(l), do: l
  end
end
`)
	want := map[string]string{
		"Shop.Money": "alias:Money", "Shop.Billing.Invoice": "alias:Inv", "Shop.Tax": "alias:Tax",
		"Shop.Billing.Order": "alias:Order", "Shop.Util": "import", "Shop.Fmt": "import:fmt,pad",
		"Shop.Mod": "alias:M", "Shop.Worker": "use",
	}
	for path, alias := range want {
		got, ok := importAlias(res, path)
		if !ok {
			t.Errorf("missing import %q; got %v", path, importPaths(res))
		} else if got != alias {
			t.Errorf("import %q has alias %q, want %q", path, got, alias)
		}
	}
	if len(res.Imports) != len(want) {
		t.Errorf("imports = %v, want exactly %d (a plain require and an atom name no module)", importPaths(res), len(want))
	}
	// A function is qualified by its module and a nested module by its parent; a
	// symbol with no qualified name of its own is `path:name`.
	fqns := map[string]bool{}
	for _, s := range res.Symbols {
		fqns[s.Name+" "+s.FQN] = true
	}
	for _, f := range []string{
		"Shop.Cart ", "Line lib/shop/cart.ex:Shop.Cart.Line",
		"total lib/shop/cart.ex:Shop.Cart.total", "price lib/shop/cart.ex:Shop.Cart.Line.price",
	} {
		if !fqns[f] {
			t.Errorf("missing symbol %q; got %v", f, fqns)
		}
	}
}

// A dot-source, Import-Module and `using module` name a file or a module; the
// script's own directory is spelled several ways; a path built from anything
// else names nothing.
func TestPowerShellImports(t *testing.T) {
	res := parse(t, "scripts/deploy.ps1", `. ./lib/util.ps1
. "$PSScriptRoot\lib\log.ps1"
. (Join-Path $PSScriptRoot 'net.ps1')
Import-Module ./M.psm1
Import-Module "$PSScriptRoot\Mod.psm1" -Force
Import-Module -Name Billing -Force
Import-Module Pester
using module ./Types.psm1
using namespace System.IO
. $env:HOME\profile.ps1
. $Config.Path
. C:\tools\x.ps1
& ./run.ps1
`)
	for _, want := range []string{
		"scripts/lib/util", "lib/util", "scripts/lib/log", "scripts/net",
		"scripts/M", "M", "scripts/Mod", "Billing", "Pester", "scripts/Types", "Types",
	} {
		if !hasImport(res, want) {
			t.Errorf("missing import %q; got %v", want, importPaths(res))
		}
	}
	for _, bad := range []string{"lib/log", "net", "Mod"} {
		if hasImport(res, bad) {
			t.Errorf("import %q is relative to the script and was also recorded as written: %v", bad, importPaths(res))
		}
	}
	if len(res.Imports) != 11 {
		t.Errorf("imports = %v, want 11 (a variable, a drive path, `using namespace` and `&` name no file)", importPaths(res))
	}

	pester := parse(t, "tests/Deploy.Tests.ps1", "BeforeAll { . $PSCommandPath.Replace('.Tests.ps1', '.ps1') }\n")
	if !hasImport(pester, "tests/Deploy") || len(pester.Imports) != 1 {
		t.Errorf("a Pester test names the file under test: %v", importPaths(pester))
	}
}

// A Groovy import names a class by its package path, a package with a wildcard, a
// static member, and may rename the class. The renamed one keeps both rows: the
// class, and the alias.
func TestGroovyImports(t *testing.T) {
	res := parse(t, "src/main/groovy/com/acme/shop/Cart.groovy", `package com.acme.shop

import com.acme.money.Money
import com.acme.tax.*
import static com.acme.util.Strings.slug
import com.acme.fmt.Formatter as Fmt
import groovy.json.JsonOutput

class Cart {
    def total() { Money.zero() }
}
`)
	want := []struct{ path, alias string }{
		{"com.acme.money.Money", ""}, {"com.acme.tax", ""}, {"com.acme.util.Strings.slug", ""},
		{"com.acme.fmt.Formatter", ""}, {"com.acme.fmt.Formatter", "Fmt"}, {"groovy.json.JsonOutput", ""},
	}
	if len(res.Imports) != len(want) {
		t.Fatalf("imports = %v, want %d rows", res.Imports, len(want))
	}
	for _, w := range want {
		found := false
		for _, i := range res.Imports {
			found = found || (i.Path == w.path && i.Alias == w.alias)
		}
		if !found {
			t.Errorf("missing import %q alias %q; got %v", w.path, w.alias, res.Imports)
		}
	}
}

// A method written with modifiers and no return type is read by the grammar as a
// call, and is a declaration: it must not call itself from the line that
// declares it. `new` is a construction, recorded on the type's name.
func TestGroovyCallShapes(t *testing.T) {
	refs, res := shapeOf(t, "src/main/groovy/a/Cart.groovy", `package a

class Cart {
    def total(items) {
        helper(items)
        this.helper(items)
        Money.zero()
        def t = new TaxCalc()
        t.rate(1)
        x?.go()
    }

    private helper(x) { x }
}
`)
	for _, r := range res.References {
		if r.Name == "helper" && r.Range.Start.Line == 12 {
			t.Errorf("the declaration of helper on line 12 was recorded as a call: %+v", r)
		}
	}
	for name, want := range map[string]struct{ kind, recv string }{
		"zero": {model.ReceiverName, "Money"},
		"go":   {model.ReceiverName, "x"},
	} {
		got, ok := refs[name]
		if !ok || got.ReceiverKind != want.kind || got.Receiver != want.recv {
			t.Errorf("%s = %+v, want %s %q", name, got, want.kind, want.recv)
		}
	}
	if got := refs["TaxCalc"]; got.Kind != "reference.call.new" {
		t.Errorf("new TaxCalc() = %+v, want a construction", got)
	}
}

// Erlang: only `-import` names functions; `m:f()` needs no import. The arity is
// written, and part of what is named.
func TestErlangImports(t *testing.T) {
	res := parse(t, "src/shop_cart.erl", `-module(shop_cart).
-export([total/1]).
-import(shop_util, [slug/1, pad/2]).
-import('odd-mod', [f/0]).
-include("shop.hrl").
-behaviour(gen_server).

total(X) -> shop_util:slug(X).
`)
	want := map[string]string{"shop_util": "import:slug/1,pad/2", "odd-mod": "import:f/0"}
	for path, alias := range want {
		got, ok := importAlias(res, path)
		if !ok {
			t.Errorf("missing import %q; got %v", path, importPaths(res))
		} else if got != alias {
			t.Errorf("import %q has alias %q, want %q", path, got, alias)
		}
	}
	if len(res.Imports) != len(want) {
		t.Errorf("imports = %v, want exactly %d (an include and a behaviour name no function)", importPaths(res), len(want))
	}
}

// Erlang calls: a remote call names its module, `?MODULE` is the module the call
// is in, a variable module names nothing; the arity of a call and of a function
// is counted; a call inside a -spec is a type.
func TestErlangCallShapes(t *testing.T) {
	res := parse(t, "src/m.erl", `-module(m).
-spec f(integer()) -> ok.
f(X) ->
    money:zero(),
    ?MODULE:g(X, 1),
    Mod:h(X),
    g(X, 2).
g(_, _) -> ok.
`)
	type shape struct {
		name, recv, kind string
		args             int
	}
	var got []shape
	for _, r := range res.References {
		n := -1
		if r.ArgCount.Known() {
			n = r.ArgCount.Count()
		}
		got = append(got, shape{r.Name, r.Receiver, r.ReceiverKind, n})
	}
	want := []shape{
		{"zero", "money", model.ReceiverName, 0},
		{"g", "?MODULE", model.ReceiverSelf, 2},
		{"h", model.OpaqueReceiver, model.ReceiverExpr, 1},
		{"g", "", model.ReceiverBare, 2},
	}
	if len(got) != len(want) {
		t.Fatalf("references = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("reference %d = %v, want %v", i, got[i], want[i])
		}
	}
	for _, s := range res.Symbols {
		if s.Name == "g" && (!s.ParamCount.Known() || s.ParamCount.Count() != 2) {
			t.Errorf("g/2 has ParamCount %v", s.ParamCount)
		}
	}
}

// Clojure: one row per namespace a form loads, each saying what the directive
// does with it. `:import` and `:refer-clojure` name no namespace.
func TestClojureImports(t *testing.T) {
	res := parse(t, "src/shop/cart.clj", `(ns shop.cart
  (:require [shop.money :as money :refer [zero]]
            [shop.util :refer :all]
            [shop.tax :refer [rate apply-tax]]
            [shop.data
             [db :as db]
             [cache]]
            shop.plain)
  (:use [shop.fmt :only [fmt]]
        shop.all)
  (:refer-clojure :exclude [first])
  (:import (java.util Date)))

(require '[shop.late :as late])
(defn total [x] x)
`)
	want := map[string]string{
		"shop.money": "alias:money;import:zero", "shop.util": "import", "shop.tax": "import:rate,apply-tax",
		"shop.data.db": "alias:db", "shop.data.cache": "", "shop.plain": "",
		"shop.fmt": "import:fmt", "shop.all": "import", "shop.late": "alias:late",
	}
	for path, alias := range want {
		got, ok := importAlias(res, path)
		if !ok {
			t.Errorf("missing import %q; got %v", path, importPaths(res))
		} else if got != alias {
			t.Errorf("import %q has alias %q, want %q", path, got, alias)
		}
	}
	if len(res.Imports) != len(want) {
		t.Errorf("imports = %v, want exactly %d", importPaths(res), len(want))
	}
}

// Clojure calls: `(f x)` is bare, `(m/f x)` is qualified by an alias or a
// namespace, a special form and a Java method are not calls of the repository.
func TestClojureCallShapes(t *testing.T) {
	refs, res := shapeOf(t, "src/shop/cart.clj", `(ns shop.cart)

(defn total [items]
  (let [s (money/zero)]
    (when-let [x (slugify s)] x)
    (shop.tax/rate s)
    (.getTime (Date.))
    (Math/abs 1)
    '(not-a-call 1)
    #(helper %)))
`)
	for name, want := range map[string]struct{ kind, recv string }{
		"zero":    {model.ReceiverName, "money"},
		"slugify": {model.ReceiverBare, ""},
		"rate":    {model.ReceiverPath, "shop.tax"},
		"abs":     {model.ReceiverName, "Math"},
		"helper":  {model.ReceiverBare, ""},
	} {
		got, ok := refs[name]
		if !ok || got.ReceiverKind != want.kind || got.Receiver != want.recv {
			t.Errorf("%s = %+v, want %s %q", name, got, want.kind, want.recv)
		}
	}
	for _, r := range res.References {
		switch r.Name {
		case "let", "when-let", "defn", "getTime", "Date.", "not-a-call":
			t.Errorf("%q was recorded as a call", r.Name)
		}
	}
}

// Julia: a module by name, a list of names, an alias, and an include rooted at the
// repository. A leading dot says "a module of this one" and is dropped.
func TestJuliaImports(t *testing.T) {
	res := parse(t, "src/Shop.jl", `module Shop

using LinearAlgebra
using .Money, Base.Fmt
using Stats: mean, median
import .Tax: rate, apply as ap
import Geo
import Geo.Shapes as Sh

include("cart.jl")
include(joinpath("util", "format.jl"))
include(path)

end
`)
	want := map[string]string{
		"LinearAlgebra": "import", "Money": "import", "Base.Fmt": "import", "Stats": "import:mean,median",
		"Tax": "import:rate", "Geo": "", "Geo.Shapes": "alias:Sh",
		"src/cart.jl": "include", "src/util/format.jl": "include",
	}
	for path, alias := range want {
		got, ok := importAlias(res, path)
		if !ok {
			t.Errorf("missing import %q; got %v", path, importPaths(res))
		} else if got != alias {
			t.Errorf("import %q has alias %q, want %q", path, got, alias)
		}
	}
	if len(res.Imports) != len(want) {
		t.Errorf("imports = %v, want exactly %d (a computed include names no file)", importPaths(res), len(want))
	}
}

// Julia calls: a short-form definition and a signature are not calls; a
// definition is qualified by the modules around it.
func TestJuliaCallShapes(t *testing.T) {
	refs, res := shapeOf(t, "src/Shop.jl", `module Shop

helper(x) = x * 2
fmt(x::Int)::String = string(x)
conv(x::T) where T = x

function total(items)
    s = Money.zero_money()
    helper(s)
    A.B.deep(s)
    Dict{String,Int}()
    if helper(s) == 3
    end
    s
end

module Inner
    deep(x) = x
end

end
`)
	for _, r := range res.References {
		if r.Name == "conv" || (r.Name == "fmt" && r.Range.Start.Line == 4) || (r.Name == "helper" && r.Range.Start.Line == 3) {
			t.Errorf("the definition of %s on line %d was recorded as a call", r.Name, r.Range.Start.Line)
		}
	}
	for name, want := range map[string]struct{ kind, recv string }{
		"zero_money": {model.ReceiverName, "Money"},
		"deep":       {model.ReceiverPath, "A.B"},
		"Dict":       {model.ReceiverBare, ""},
	} {
		got, ok := refs[name]
		if !ok || got.ReceiverKind != want.kind || got.Receiver != want.recv {
			t.Errorf("%s = %+v, want %s %q", name, got, want.kind, want.recv)
		}
	}
	fqns := map[string]bool{}
	for _, s := range res.Symbols {
		fqns[s.FQN] = true
	}
	for _, f := range []string{"src/Shop.jl:Shop.total", "src/Shop.jl:Shop.Inner", "src/Shop.jl:Shop.Inner.deep", "src/Shop.jl:Shop.helper"} {
		if !fqns[f] {
			t.Errorf("missing symbol %q; got %v", f, fqns)
		}
	}
}

// A single-file component's template renders the components its script
// imported, and only those: a tag nothing imports is a global registration, a
// framework component or an HTML element.
func TestSFCTemplateComponents(t *testing.T) {
	vue := `<script setup lang="ts">
import Badge from './Badge.vue'
import Pill from './Chip.vue'
import PriceTag from './PriceTag.vue'
import { fmt } from '../lib/fmt'
</script>

<template>
  <Badge />
  <Pill :n="1" />
  <price-tag />
  <RouterLink to="/" />
  <button>fmt</button>
  <!-- <PriceTag /> in a comment -->
</template>
`
	res := parse(t, "src/CartView.vue", vue)
	var got []string
	for _, r := range res.References {
		if r.Kind == "reference.call" && r.Range.Start.Line >= 8 {
			got = append(got, fmt.Sprintf("%d %s", r.Range.Start.Line, r.Name))
		}
	}
	want := []string{"9 Badge", "10 Chip", "11 PriceTag"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("template references: got %q, want %q", got, want)
	}
	// The renamed default import is also stated under the component's own name.
	if !hasImportAlias(res, "./Chip.vue", ".Chip") {
		t.Errorf("no import of ./Chip.vue as .Chip: %+v", res.Imports)
	}

	svelte := `<script>
  import Icon from '$lib/Icon.svelte'
</script>

<Icon />
<Missing />
<div>{#if x}<Icon />{/if}</div>
`
	res = parse(t, "src/routes/Page.svelte", svelte)
	got = nil
	for _, r := range res.References {
		if r.Range.Start.Line >= 5 {
			got = append(got, fmt.Sprintf("%d %s", r.Range.Start.Line, r.Name))
		}
	}
	if strings.Join(got, ",") != "5 Icon" {
		t.Errorf("svelte template references: got %q, want [5 Icon]", got)
	}
	if !hasImport(res, "$lib/Icon.svelte") {
		t.Errorf("svelte import not recorded: %+v", res.Imports)
	}
}

func hasImportAlias(res *Result, path, alias string) bool {
	for _, i := range res.Imports {
		if i.Path == path && i.Alias == alias {
			return true
		}
	}
	return false
}

// Solidity names a file by the string that ends an import directive, in four
// forms. The path is rewritten to the file's repository path without the
// extension, and the names a directive binds are rows of their own.
func TestSolidityImports(t *testing.T) {
	src := `pragma solidity ^0.8.0;

import "./A.sol";
import {B, C as D} from "../lib/x.sol";
import * as L from "./L.sol";
import "./Lib.sol" as Lib;
import {IERC20} from "@openzeppelin/contracts/token/ERC20/IERC20.sol";
import "forge-std/Test.sol";

contract T {}
`
	res := parse(t, "src/core/T.sol", src)
	got := map[string]bool{}
	for _, i := range res.Imports {
		got[i.Path+" "+i.Alias] = true
	}
	for _, want := range []string{
		"src/core/A ",
		"src/lib/x ",
		"src/lib/x .B",
		"src/lib/x .D=C",
		"src/core/L ",
		"src/core/L L",
		"src/core/Lib Lib",
		"@openzeppelin/contracts/token/ERC20/IERC20 .IERC20",
		"forge-std/Test ",
	} {
		if !got[want] {
			t.Errorf("missing import row %q in %+v", want, res.Imports)
		}
	}
	// A path that climbs out of the repository names no file in it.
	res = parse(t, "T.sol", "import \"../outside.sol\";\ncontract T {}\n")
	if len(res.Imports) != 0 {
		t.Errorf("an import above the root was kept: %+v", res.Imports)
	}
}

// What a Solidity file calls, constructs and inherits is a reference, and a
// function in a contract is a member of it.
func TestSolidityReferences(t *testing.T) {
	src := `contract T is Base, IFoo {
    using Math for uint;
    Other private other;
    constructor() Base() {}
    function go(Vault v) public onlyOwner {
        Math.max(1, 2);
        this.go(v);
        super.go(v);
        helper();
        new Vault();
        emit Sent(msg.sender);
        require(true);
        abi.encode(1);
    }
    function helper() internal {}
}
`
	res := parse(t, "src/T.sol", src)
	got := map[string]bool{}
	for _, r := range res.References {
		got[r.Kind+" "+r.Receiver+"."+r.Name] = true
	}
	for _, want := range []string{
		"reference.extends .Base", "reference.extends .IFoo", "reference.type .Math",
		"reference.type .Other", "reference.type .Vault", "reference.call .Base",
		"reference.call .onlyOwner", "reference.call Math.max", "reference.call this.go",
		"reference.call super.go", "reference.call .helper", "reference.call.new .Vault",
		"reference.call .Sent", "reference.call .require", "reference.call abi.encode",
	} {
		if !got[want] {
			t.Errorf("missing reference %q in %v", want, got)
		}
	}
	var fqns []string
	for _, s := range res.Symbols {
		fqns = append(fqns, s.FQN)
	}
	for _, want := range []string{"src/T.sol:T.go", "src/T.sol:T.helper"} {
		found := false
		for _, f := range fqns {
			found = found || f == want
		}
		if !found {
			t.Errorf("missing member %q in %q", want, fqns)
		}
	}
}

// Apex has no imports and no packages: a class is global by name. The import
// query exists to say the language's imports are read, and binds nothing; what
// a file constructs and extends is a reference.
func TestApexNoImportsAndConstruction(t *testing.T) {
	if ImportQuery("apex") == "" {
		t.Fatal("no import query for apex")
	}
	src := `public class Foo extends Base implements IFoo, IBar {
    private Bar b;
    public void run(Baz z) {
        Bar x = new Bar();
        new Map<String, Qux>();
        x.go(1);
        Util.helper('a');
    }
}
`
	res := parse(t, "classes/Foo.cls", src)
	if len(res.Imports) != 0 {
		t.Errorf("apex has no imports, got %+v", res.Imports)
	}
	got := map[string]bool{}
	for _, r := range res.References {
		got[r.Kind+" "+r.Receiver+"."+r.Name] = true
	}
	for _, want := range []string{
		"reference.extends .Base", "reference.implementation .IFoo", "reference.implementation .IBar",
		"reference.type .Bar", "reference.type .Baz", "reference.type .Qux",
		"reference.call.new .Bar", "reference.call.new .Map", "reference.call Bar.go", "reference.call Util.helper",
	} {
		if !got[want] {
			t.Errorf("missing reference %q in %v", want, got)
		}
	}
}

// importRows lists every import row as "path alias", for a language whose
// directives keep several rows of one path.
func importRows(res *Result) map[string]bool {
	got := map[string]bool{}
	for _, i := range res.Imports {
		got[i.Path+" "+i.Alias] = true
	}
	return got
}

func wantRows(t *testing.T, res *Result, want []string) {
	t.Helper()
	got := importRows(res)
	for _, w := range want {
		if !got[w] {
			t.Errorf("missing import row %q in %+v", w, res.Imports)
		}
	}
	if len(res.Imports) != len(want) {
		t.Errorf("import rows = %d, want exactly %d: %+v", len(res.Imports), len(want), res.Imports)
	}
}

// Haskell: a module by its dotted name, and what the statement does with it. A
// list names the functions it brings in (the lower-case entries, and a class's
// methods under it), hiding names those it leaves out, and a qualified import
// brings in no bare name.
func TestHaskellImports(t *testing.T) {
	res := parse(t, "src/Shop/Cart.hs", `module Shop.Cart (total) where

import Data.List (sortBy, (\\))
import qualified Data.Map.Strict as M
import Shop.Util (slug, pad, Shape(area, perimeter), Config(..))
import Shop.Tax hiding (apply)
import Shop.Types
import Shop.Money as Money
import Shop.Fmt qualified as Fmt
import {-# SOURCE #-} Shop.Loop
import safe "pkg" Shop.Pkg (go)

total :: Int
total = 0
`)
	wantRows(t, res, []string{
		"Data.List import:sortBy",
		"Data.Map.Strict alias:M",
		"Shop.Util import:slug,pad,area,perimeter",
		"Shop.Tax hiding:apply",
		"Shop.Types import",
		"Shop.Money import;alias:Money",
		"Shop.Fmt alias:Fmt",
		"Shop.Loop import",
		"Shop.Pkg import:go",
		"Shop.Cart export;show:total",
	})
}

// Haskell re-exports: the export list of the module header. `module X` passes on
// what the module imports from X, and the functions it lists are passed on
// whichever module they come from, written as one row of the module's own name.
// A header with no list exports only the module's own definitions: no row.
func TestHaskellExports(t *testing.T) {
	res := parse(t, "src/Shop.hs", `module Shop
  ( -- * The cart
    module Shop.Cart
  , module Shop.Tax
    {- | helpers -}
  , -- | A slug.
    slug
  , Shape(area)
  , Config(..)
  , (<+>)
  ) where

import Shop.Cart
import Shop.Tax
import Shop.Util (slug)
`)
	wantRows(t, res, []string{
		"Shop.Cart import", "Shop.Tax import", "Shop.Util import:slug",
		"Shop.Cart export", "Shop.Tax export", "Shop export;show:slug,area",
	})
	res = parse(t, "src/Plain.hs", "module Plain where\n\nimport Shop.Cart\n")
	wantRows(t, res, []string{"Shop.Cart import"})
}

// Haskell calls: the function of an application, a qualified name wherever it is
// written, a function beside an operator that applies or composes, and one in
// backquotes. A name passed as an argument is not a call. A constructor applied
// as the right-hand side of an equation is (it constructs its type, where one has
// its name), and one in a pattern is not.
func TestHaskellCallShapes(t *testing.T) {
	refs, _ := shapeOf(t, "src/Shop/Cart.hs", `module Shop.Cart where

f xs = Money.add (sum xs) (slug xs)
g = map (Shop.Util.pad 3) . filter keep $ run 1
h = fmap parse <$> load
k a b = a `+"`plus`"+` b
m = Just total
n (Box v) = v
`)
	for name, want := range map[string]struct{ kind, recv string }{
		"add":    {model.ReceiverName, "Money"},
		"slug":   {model.ReceiverBare, ""},
		"pad":    {model.ReceiverPath, "Shop.Util"},
		"filter": {model.ReceiverBare, ""},
		"plus":   {model.ReceiverBare, ""},
		"Just":   {model.ReceiverBare, ""},
	} {
		got, ok := refs[name]
		if !ok || got.ReceiverKind != want.kind || got.Receiver != want.recv {
			t.Errorf("%s = %+v, want %s %q", name, got, want.kind, want.recv)
		}
	}
	for _, name := range []string{"keep", "total", "Box"} {
		if _, ok := refs[name]; ok {
			t.Errorf("%q is passed or matched, not called, and was recorded as a call", name)
		}
	}
}

// A name a function binds is not a call of the module's function: a parameter, a
// lambda's argument, a case arm, a do binding and a where. The function that
// calls itself is a call.
func TestShadowedCallsAreIndirect(t *testing.T) {
	cases := []struct{ file, src string }{
		{"src/A.hs", "module A where\nf slug = slug 3\n"},
		{"src/A.hs", "module A where\nf = \\slug -> slug 3\n"},
		{"src/A.hs", "module A where\nf m = case m of\n  Just slug -> slug 3\n  Nothing -> 0\n"},
		{"src/A.hs", "module A where\nf = do\n  slug <- load\n  slug 3\n"},
		{"src/A.hs", "module A where\nf = slug 3\n  where slug = id\n"},
		{"src/a.ml", "let f slug = slug 3\n"},
		{"src/a.ml", "let f = fun slug -> slug 3\n"},
		{"src/a.ml", "let f m = match m with Some slug -> slug 3 | None -> 0\n"},
		{"src/a.ml", "let f x = let slug y = y in slug x\n"},
		{"src/A.fsx", "module A\nlet f slug = slug 3\n"},
		{"src/A.fsx", "module A\nlet f = fun slug -> slug 3\n"},
		{"src/A.fsx", "module A\nlet f m =\n    match m with\n    | Some slug -> slug 3\n    | None -> 0\n"},
		{"src/A.fsx", "module A\nlet f x =\n    let slug y = y\n    slug x\n"},
	}
	for _, c := range cases {
		res := parse(t, c.file, c.src)
		found := false
		for _, r := range res.References {
			if r.Name == "slug" {
				found = true
				if !strings.HasSuffix(r.Kind, IndirectCallSuffix) {
					t.Errorf("%s: slug is a bound name and was recorded as a call (%s):\n%s", c.file, r.Kind, c.src)
				}
			}
		}
		if !found {
			t.Errorf("%s: no reference to slug:\n%s", c.file, c.src)
		}
	}
	for _, c := range []struct{ file, src string }{
		{"src/A.hs", "module A where\nself n = self (n - 1)\n"},
		{"src/a.ml", "let rec self n = self (n - 1)\n"},
		{"src/A.fsx", "module A\nlet rec self n = self (n - 1)\n"},
	} {
		for _, r := range parse(t, c.file, c.src).References {
			if r.Name == "self" && strings.HasSuffix(r.Kind, IndirectCallSuffix) {
				t.Errorf("%s: a function calls itself, and it was marked a bound name:\n%s", c.file, c.src)
			}
		}
	}
}

// OCaml: `open` and `include` bring a module's names in, `module X = A.B`
// renames it, and a local open names a module for one expression and is not an
// import. Each definition is qualified by the struct modules around it.
func TestOCamlImports(t *testing.T) {
	res := parse(t, "src/cart.ml", `open Util
open! Shop.Fmt
include Extra
module M = Money
module T = Shop.Tax
module Inner = struct
  let deep x = x
end
module F (X : S) = struct
  let g x = x
end

let a = let open Money in zero ()
let b = Money.(add 1 2)
`)
	wantRows(t, res, []string{
		"Util import", "Shop.Fmt import", "Extra import", "Money alias:M", "Shop.Tax alias:T",
	})
	for _, s := range res.Symbols {
		if s.Name == "deep" && !strings.HasSuffix(s.FQN, "cart.ml:Inner.deep") {
			t.Errorf("deep = %q, want it qualified by Inner", s.FQN)
		}
		if s.Name == "g" && !strings.HasSuffix(s.FQN, "cart.ml:F.g") {
			t.Errorf("g = %q, want it qualified by F", s.FQN)
		}
	}
}

// OCaml calls: the function of an application, however qualified, and the right
// of `|>`. A name passed as an argument is not a call.
func TestOCamlCallShapes(t *testing.T) {
	refs, _ := shapeOf(t, "src/cart.ml", `let f xs =
  let z = Money.zero () in
  List.iter print_item xs;
  Shop.Tax.rate z + helper z;
  xs |> List.map pad |> sum
`)
	for name, want := range map[string]struct{ kind, recv string }{
		"zero":   {model.ReceiverName, "Money"},
		"iter":   {model.ReceiverName, "List"},
		"rate":   {model.ReceiverPath, "Shop.Tax"},
		"helper": {model.ReceiverBare, ""},
		"sum":    {model.ReceiverBare, ""},
	} {
		got, ok := refs[name]
		if !ok || got.ReceiverKind != want.kind || got.Receiver != want.recv {
			t.Errorf("%s = %+v, want %s %q", name, got, want.kind, want.recv)
		}
	}
	if _, ok := refs["print_item"]; ok {
		t.Errorf("print_item is passed, not called, and was recorded as a call")
	}
}

// F#: `open` brings a module's names in and `module X = A.B` renames it. A
// definition is qualified by the namespaces and modules around it, whichever way
// the file declares them, and a member of a type keeps the type's own name.
func TestFSharpImports(t *testing.T) {
	res := parse(t, "src/Cart.fsx", `namespace Shop

open System
open Shop.Util
open type Shop.Types.Kind
module M = Shop.Money

module Cart =
    let total x = x

    module Inner =
        let deep x = x

type Order() =
    member this.Run() = 1
`)
	wantRows(t, res, []string{"System import", "Shop.Util import", "Shop.Money alias:M"})
	quals := map[string]string{}
	for _, s := range res.Symbols {
		quals[s.Name] = strings.TrimPrefix(s.FQN, "src/Cart.fsx:")
	}
	for name, want := range map[string]string{
		"total": "Shop.Cart.total", "deep": "Shop.Cart.Inner.deep", "Inner": "Shop.Cart.Inner", "Order": "Shop.Order",
	} {
		if quals[name] != want {
			t.Errorf("%s = %q, want %q", name, quals[name], want)
		}
	}

	res = parse(t, "src/Money.fsx", "module Shop.Money\n\nlet zero () = 0\n")
	for _, s := range res.Symbols {
		if s.Name == "zero" && s.FQN != "src/Money.fsx:Shop.Money.zero" {
			t.Errorf("zero = %q, want it qualified by the file's module", s.FQN)
		}
	}
}

// F# calls: the function of an application, however qualified; the grammar reads
// `f a + g b` as `(f a + g) b` and the call of g is still found; and the right of
// `|>`.
func TestFSharpCallShapes(t *testing.T) {
	refs, _ := shapeOf(t, "src/Cart.fsx", `module Cart

let f xs =
    let z = Money.zero ()
    let t = Shop.Tax.rate z + helper z
    xs |> List.map pad |> ignore
    xs |> finish
`)
	for name, want := range map[string]struct{ kind, recv string }{
		"zero":   {model.ReceiverName, "Money"},
		"rate":   {model.ReceiverPath, "Shop.Tax"},
		"helper": {model.ReceiverBare, ""},
		"map":    {model.ReceiverName, "List"},
		"finish": {model.ReceiverBare, ""},
	} {
		got, ok := refs[name]
		if !ok || got.ReceiverKind != want.kind || got.Receiver != want.recv {
			t.Errorf("%s = %+v, want %s %q", name, got, want.kind, want.recv)
		}
	}
}

// Perl: a package by its name, what a statement imports from it, and the package
// a `use parent` inherits from. A pragma names no package.
func TestPerlImports(t *testing.T) {
	res := parse(t, "lib/Shop/Cart.pm", `package Shop::Cart;
use strict;
use warnings;
use constant DEBUG => 0;
use lib 'lib';
use parent -norequire, 'Shop::Base', "Shop::Mixin";
use base qw(Shop::Legacy);
use Shop::Money;
use Shop::Util qw(slug pad);
use Shop::Fmt ('fmt', 'indent');
use Shop::Tax ();
use Shop::Flags qw(:all);
use List::Util 1.45 qw(sum);
require Shop::Extra;
require "helpers.pl";

sub total { 1 }
`)
	wantRows(t, res, []string{
		"Shop::Base parent", "Shop::Mixin parent", "Shop::Legacy parent",
		"Shop::Money import", "Shop::Util import:slug,pad", "Shop::Fmt import:fmt,indent",
		"Shop::Tax ", "Shop::Flags import", "List::Util import:sum", "Shop::Extra ",
	})
}

// Perl calls: a function by its package, a method by a class name, `$self`,
// `$class` and `__PACKAGE__` by the package the call is written in, and
// `SUPER::` by the one inherited from. Any other variable is a value and names
// no package. The sigil of `&f()` is not part of the name.
func TestPerlCallShapes(t *testing.T) {
	refs, res := shapeOf(t, "lib/Shop/Cart.pm", `package Shop::Cart;

sub total {
    my ($self, $m) = @_;
    Shop::Money::zero();
    Shop::Tax->rate(1);
    $self->checkout();
    __PACKAGE__->helper();
    $class->SUPER::build();
    $m->fmt();
    slug($m);
    &pad(1);
    main::go();
}
`)
	for name, want := range map[string]struct{ kind, recv string }{
		"zero":     {model.ReceiverScope, "Shop::Money"},
		"rate":     {model.ReceiverScope, "Shop::Tax"},
		"checkout": {model.ReceiverSelf, "$self"},
		"helper":   {model.ReceiverSelf, "__PACKAGE__"},
		"build":    {model.ReceiverSuper, "SUPER"},
		"fmt":      {model.ReceiverValue, "$m"},
		"slug":     {model.ReceiverBare, ""},
		"pad":      {model.ReceiverBare, ""},
		"go":       {model.ReceiverScope, "main"},
	} {
		got, ok := refs[name]
		if !ok || got.ReceiverKind != want.kind || got.Receiver != want.recv {
			t.Errorf("%s = %+v, want %s %q", name, got, want.kind, want.recv)
		}
	}
	for _, s := range res.Symbols {
		if s.Name == "total" && s.FQN != "lib/Shop/Cart.pm:Shop::Cart.total" {
			t.Errorf("total = %q, want it qualified by its package", s.FQN)
		}
	}

	// A package block and a package statement are both packages; code before
	// either is main's and keeps its name.
	res = parse(t, "bin/run.pl", "sub run { 1 }\npackage Foo { sub a { 1 } }\npackage Bar;\nsub b { 1 }\n")
	owners := map[string]string{}
	for _, s := range res.Symbols {
		owners[s.Name] = s.FQN
	}
	for name, want := range map[string]string{"run": "", "a": "bin/run.pl:Foo.a", "b": "bin/run.pl:Bar.b"} {
		if owners[name] != want {
			t.Errorf("%s = %q, want %q", name, owners[name], want)
		}
	}
}

// Zig: `@import("x.zig")` names a file relative to the importer, bound to a local
// name, to one of its members, or to nothing (`_ = @import`). The standard library
// and the build's packages name no file here.
func TestZigImports(t *testing.T) {
	res := parse(t, "src/app/cart.zig", `const std = @import("std");
const builtin = @import("builtin");
const money = @import("money.zig");
const util = @import("../lib/util.zig");
const Money = @import("money.zig").Money;
pub const add = @import("money.zig").add;
const dep = @import("dep");
comptime {
    _ = @import("tax.zig");
}

pub fn total() void {}
`)
	wantRows(t, res, []string{
		"src/app/money money", "src/lib/util util", "src/app/money .Money", "src/app/money .add", "src/app/tax ",
	})

	// A path that climbs out of the repository names no file in it.
	res = parse(t, "cart.zig", "const o = @import(\"../outside.zig\");\n")
	if len(res.Imports) != 0 {
		t.Errorf("an import above the root was kept: %+v", res.Imports)
	}
}

// Zig calls: a function by name, a member by the value or the file it is called
// on. A builtin is not a call, and a member of a declared type is qualified by it.
func TestZigCallShapes(t *testing.T) {
	refs, res := shapeOf(t, "src/cart.zig", `const std = @import("std");
const money = @import("money.zig");

pub const Cart = struct {
    n: i64,

    pub fn init() Cart {
        return .{ .n = money.zero() };
    }
};

pub fn total(x: i64) i64 {
    std.debug.print("{}", .{x});
    return add(x, @as(i64, 1)) + helper(x);
}
`)
	for name, want := range map[string]struct{ kind, recv string }{
		"zero":  {model.ReceiverName, "money"},
		"print": {model.ReceiverPath, "std.debug"},
		"add":   {model.ReceiverBare, ""},
	} {
		got, ok := refs[name]
		if !ok || got.ReceiverKind != want.kind || got.Receiver != want.recv {
			t.Errorf("%s = %+v, want %s %q", name, got, want.kind, want.recv)
		}
	}
	if _, ok := refs["as"]; ok {
		t.Errorf("@as is a builtin, not a call")
	}
	for _, s := range res.Symbols {
		if s.Name == "init" && s.FQN != "src/cart.zig:Cart.init" {
			t.Errorf("init = %q, want it qualified by Cart", s.FQN)
		}
	}
}

// Fortran: `use` names a module, lowercased, and what of it comes in. A name brought
// in under another name is not listed, a renaming `use` brings every public name,
// and an intrinsic module names nothing of the repository.
func TestFortranImports(t *testing.T) {
	res := parse(t, "src/stats.f90", `module stats
  use geometry
  use Shapes, only: area, Circle, sq => square, operator(+)
  use util, loc => other
  use, intrinsic :: iso_c_binding
  use, non_intrinsic :: tools
  use iso_fortran_env, only: dp => real64
  use long_module, only: first, &   ! the list continues
                         second
contains
  subroutine s()
    use inner_mod, only: thing
  end subroutine s
end module stats
`)
	wantRows(t, res, []string{
		"geometry import",
		"shapes import:area,circle",
		"util import",
		"tools import",
		"iso_fortran_env ",
		"long_module import:first,second",
		"inner_mod import:thing",
	})
}

// Fortran definitions are qualified by the unit around them, which is what a `use`
// names; a private procedure, an internal one and an interface body are not
// reachable through one.
func TestFortranOwners(t *testing.T) {
	res := parse(t, "src/m.f90", `module m
  implicit none
  private
  public :: shown
  type :: box
    real :: w
  contains
    procedure :: grow => box_grow
  end type box
  interface area
    module procedure shown
  end interface area
  interface
    function ext(x) result(y)
      real :: x, y
    end function ext
  end interface
contains
  function shown(a) result(b)
    real :: a, b
    b = a
  end function shown
  subroutine hidden()
  contains
    subroutine inside()
    end subroutine inside
  end subroutine hidden
  subroutine box_grow(self)
    class(box) :: self
  end subroutine box_grow
end module m
program p
  call run()
contains
  subroutine run()
  end subroutine run
end program p
subroutine outside()
end subroutine outside
`)
	want := map[string]string{
		"area":     "src/m.f90:m.area",
		"shown":    "src/m.f90:m.shown",
		"hidden":   "src/m.f90:m.<private>.hidden",
		"inside":   "src/m.f90:m.hidden.<locals>.inside",
		"box_grow": "src/m.f90:m.<private>.box_grow",
		"grow":     "src/m.f90:m.box.grow",
		"ext":      "src/m.f90:m.<interface>.ext",
		"run":      "src/m.f90:p.run",
		"outside":  "outside",
	}
	got := map[string]string{}
	for _, s := range res.Symbols {
		got[s.Name] = s.FQN
	}
	for name, fqn := range want {
		// A definition with no owner keeps its plain name (the pipeline qualifies it by its file).
		if got[name] != fqn && (got[name] != "" || fqn != name) {
			t.Errorf("%s = %q, want %q", name, got[name], fqn)
		}
	}
}

// Fortran calls: `call f(x)` and `f(x)` by name. A call on a value (`call c%grow()`)
// is no call of a name.
func TestFortranCallShapes(t *testing.T) {
	refs, _ := shapeOf(t, "a.f90", `program p
  use geometry
  call run(1)
  x = area(c) + size(v)
  call c%grow(2.0)
end program p
`)
	for _, name := range []string{"run", "area", "size"} {
		if got, ok := refs[name]; !ok || got.ReceiverKind != model.ReceiverBare {
			t.Errorf("%s = %+v, want a bare call", name, got)
		}
	}
	if _, ok := refs["grow"]; ok {
		t.Errorf("a type-bound call on a value was recorded as a call of a name")
	}
}

// MATLAB: `import pkg.sub.*` brings a package folder's functions in, `import
// pkg.sub.f` one of them; the statement is not itself a call.
func TestMatlabImports(t *testing.T) {
	refs, res := shapeOf(t, "scripts/run.m", `import report.*
import tools.stats.zscore
import java.util.ArrayList
x = zscore(data);
`)
	wantRows(t, res, []string{
		"report import",
		"tools.stats import:zscore",
		"java.util import:ArrayList",
	})
	if _, ok := refs["import"]; ok {
		t.Errorf("`import` was recorded as a call")
	}
	if got, ok := refs["zscore"]; !ok || got.ReceiverKind != model.ReceiverBare {
		t.Errorf("zscore = %+v, want a bare call", got)
	}
}

// MATLAB calls: a function, a package function, a command, a handle; and the
// names a function binds, which index a variable and call nothing.
func TestMatlabCallShapes(t *testing.T) {
	refs, res := shapeOf(t, "src/a.m", `function out = run(data, k)
  clean = prep(data);
  out = clean(k) + total(clean);
  y(3) = prep(1);
  r = pkg.sub.thing(2);
  hold on
  cellfun(@scale, {1});
  g = @(v) v(2) + other(v);
  for i = 1:3
    i(1);
  end
  [a, ~] = split(out);
  a(2);
end

function out = other_fn()
  out = clean(1);
end
`)
	bare := func(name string) bool {
		got, ok := refs[name]
		return ok && got.ReceiverKind == model.ReceiverBare && !strings.HasSuffix(got.Kind, ".indirect")
	}
	for _, name := range []string{"prep", "total", "hold", "scale", "other", "split"} {
		if !bare(name) {
			t.Errorf("%s = %+v, want a bare call", name, refs[name])
		}
	}
	// Bound in the function that calls them: a variable that is indexed.
	for _, name := range []string{"clean", "y", "v", "i", "a"} {
		if got, ok := refs[name]; ok && !strings.HasSuffix(got.Kind, ".indirect") {
			t.Errorf("%s = %+v, want an indexed variable (indirect)", name, got)
		}
	}
	// `clean` in another function is a call: its own workspace did not bind it.
	var inOther bool
	for _, r := range res.References {
		if r.Name == "clean" && r.Range.Start.Line == 17 && !strings.HasSuffix(r.Kind, ".indirect") {
			inOther = true
		}
	}
	if !inOther {
		t.Errorf("clean in the second function should be a call")
	}
	if got := refs["thing"]; got.ReceiverKind != model.ReceiverPath || got.Receiver != "pkg.sub" {
		t.Errorf("thing = %+v, want a call on the path pkg.sub", got)
	}
	// A classdef's functions are methods of the class.
	cls := parse(t, "src/Account.m", `classdef Account
  methods
    function obj = Account(b)
    end
    function deposit(obj, x)
    end
  end
end
function helper()
end
`)
	for name, want := range map[string]model.EntityKind{"Account": model.KindMethod, "deposit": model.KindMethod, "helper": model.KindFunction} {
		found := false
		for _, s := range cls.Symbols {
			if s.Name == name && s.Kind == want {
				found = true
			}
		}
		if !found {
			t.Errorf("%s: want a %s among %v", name, want, symbolNames(cls))
		}
	}
}

// CMake: include, add_subdirectory and find_package name files that run in this
// one's scope, by the file's repository path where the code gives one, and by the
// end of it where it starts with a variable the code does not define.
func TestCMakeImports(t *testing.T) {
	res := parse(t, "app/CMakeLists.txt", `include(cmake/helpers.cmake)
include("${CMAKE_CURRENT_LIST_DIR}/x.cmake" OPTIONAL)
include("${CMAKE_SOURCE_DIR}/cmake/root.cmake")
include("${SOME_DIR}/tail.cmake")
Include(FooModule)
include(CMakePackageConfigHelpers)
include(${CMAKE_BINARY_DIR}/generated.cmake)
add_subdirectory(src EXCLUDE_FROM_ALL)
add_subdirectory("${CMAKE_CURRENT_SOURCE_DIR}/ext")
add_subdirectory(${OTHER}/lib)
find_package(Fmt REQUIRED)
find_package(Boost 1.70 COMPONENTS system)
`)
	wantRows(t, res, []string{
		"cmake/helpers.cmake include", "app/cmake/helpers.cmake include",
		"app/x.cmake include",
		"cmake/root.cmake include",
		"tail.cmake include-end",
		"FooModule module",
		"CMakePackageConfigHelpers module",
		"generated.cmake include-end",
		"app/src/CMakeLists.txt include",
		"app/ext/CMakeLists.txt include",
		"lib/CMakeLists.txt include-end",
		"FindFmt module",
		"FindBoost module",
	})
}

// CMake calls: every command, the program's and a function's alike.
func TestCMakeCallShapes(t *testing.T) {
	refs, res := shapeOf(t, "CMakeLists.txt", `function(my_helper target)
  target_link_libraries(${target} PRIVATE m)
endfunction()
macro(my_macro)
endmacro()
if(FOO)
  my_helper(a)
endif()
My_Macro()
`)
	for _, name := range []string{"target_link_libraries", "my_helper", "My_Macro"} {
		if got, ok := refs[name]; !ok || got.ReceiverKind != model.ReceiverBare {
			t.Errorf("%s = %+v, want a bare call", name, got)
		}
	}
	for _, name := range []string{"my_helper", "my_macro"} {
		if !hasSymbol(res, name, model.KindFunction) {
			t.Errorf("%s should be a function among %v", name, symbolNames(res))
		}
	}
}

// CUDA, GLSL and HLSL: `#include` names a file by its stem, beside the including file
// and on the include path; an angle-bracket include names the path only; a kernel
// launch is a call of the kernel.
func TestIncludeImports(t *testing.T) {
	for _, tc := range []struct {
		file, src string
		want      []string
	}{
		{"src/main.cu", "#include \"vec.cuh\"\n#include \"../common/util.h\"\n#include <cuda_runtime.h>\n#include <thrust/sort.h>\n", []string{
			"vec ", "src/vec ", "src/../common/util ", "common/util ", "cuda_runtime ", "thrust/sort ",
		}},
		{"shaders/pbr.frag", "#version 450\n#include \"common/lighting.glsl\"\n", []string{"common/lighting ", "shaders/common/lighting "}},
		{"shaders/pbr.hlsl", "#include \"lighting.hlsli\"\n#include \"../x.hlsli\"\n", []string{"lighting ", "shaders/lighting ", "x "}},
		{"top.cu", "#include \"vec.cuh\"\n#include \"../outside.cuh\"\n", []string{"vec "}},
	} {
		res := parse(t, tc.file, tc.src)
		got := importRows(res)
		// path.Join cleans the rooted rows.
		for _, w := range tc.want {
			if w == "src/../common/util " {
				w = "common/util "
			}
			if !got[w] {
				t.Errorf("%s: missing import row %q in %+v", tc.file, w, res.Imports)
			}
		}
	}
	refs, _ := shapeOf(t, "k.cu", "__global__ void kern(float* a) {}\nvoid run(float* d) { kern<<<4, 32>>>(d); cudaMalloc(&d, 4); }\n")
	if got, ok := refs["kern"]; !ok || got.ReceiverKind != model.ReceiverBare {
		t.Errorf("a kernel launch was not recorded as a call of kern: %+v", got)
	}
}

// Nim: a module is a file, written by its path. A relative path is the repository path of
// the file it names, a module of the standard library or a package is no file here, a
// list in brackets is several modules, `as` names a qualifier, `except` hides names, and
// `from m import f` lists the names it brings.
func TestNimImports(t *testing.T) {
	res := parse(t, "src/app/cart.nim", `import std/[strutils, os], tables
import money, ./util as u, ../lib/fmt
import shop/[tax, base]
import a except f, g
from shop/cart import add, total
from shop/stack import nil
from shop/other import f as g
include extras
export money
`)
	wantRows(t, res, []string{
		"tables import", "money import", "src/app/util alias:u;import", "src/lib/fmt import",
		"shop/tax import", "shop/base import", "a hiding:f,g", "shop/cart import:add,total",
		"extras include", "money export",
	})

	// A name without the export marker is the module's own.
	res = parse(t, "m.nim", "proc shown*(a: int): int = a\nproc own(a: int): int = a\ntype\n  Pub* = object\n  Priv = object\nlet hidden = 1\nvar open* = 2\n")
	private := map[string]bool{}
	for _, s := range res.Symbols {
		private[s.Name] = s.Private
	}
	for name, want := range map[string]bool{"shown": false, "own": true, "Pub": false, "Priv": true, "hidden": true, "open": false} {
		if got, ok := private[name]; !ok || got != want {
			t.Errorf("%s: private = %v (present %v), want %v", name, got, ok, want)
		}
	}
}

// Nim calls: `f(x)`, `x.f()` and `f x` are one node, and the text before the name is the
// receiver; a constructor call and a generic call are calls of the name.
func TestNimCallShapes(t *testing.T) {
	refs, _ := shapeOf(t, "src/cart.nim", `import money, ./util as u

proc total*(c: Cart): int =
  let m = Money(cents: 1)
  echo helper(3)
  c.items.add(4)
  c.fmt()
  u.slug "x"
  printAll c
  var s = newSeq[int](3)
`)
	for name, want := range map[string]struct{ kind, recv string }{
		"Money":    {model.ReceiverBare, ""},
		"helper":   {model.ReceiverBare, ""},
		"add":      {model.ReceiverPath, "c.items"},
		"fmt":      {model.ReceiverValue, "c"},
		"slug":     {model.ReceiverName, "u"},
		"printAll": {model.ReceiverBare, ""},
		"newSeq":   {model.ReceiverBare, ""},
	} {
		got, ok := refs[name]
		if !ok || got.ReceiverKind != want.kind || got.Receiver != want.recv {
			t.Errorf("%s = %+v, want %s %q", name, got, want.kind, want.recv)
		}
	}
}

// D: a module by its dotted name, written with slashes, and what the statement does with
// it. The standard library and the runtime are no file here.
func TestDImports(t *testing.T) {
	res := parse(t, "src/shop/cart.d", `module shop.cart;

import std.stdio;
import core.thread;
import shop.money, shop.util : slug, pad;
import fmt = shop.format;
import shop.rename : q = r;
public import shop.base;
static import shop.stat;
private import shop.priv;
`)
	wantRows(t, res, []string{
		"shop/money import", "shop/util import:slug,pad", "shop/format alias:fmt", "shop/rename static",
		"shop/base import", "shop/base export", "shop/stat static", "shop/priv import",
	})

	// A `private` name is the module's own, written on the declaration or as a section.
	res = parse(t, "m.d", "int a() { return 1; }\nprivate int b() { return 2; }\nclass C {\n    private int c;\n    int d() { return 3; }\n}\nprivate:\nint e() { return 4; }\n")
	private := map[string]bool{}
	for _, s := range res.Symbols {
		private[s.Name] = s.Private
	}
	for name, want := range map[string]bool{"a": false, "b": true, "c": true, "d": false, "e": true} {
		if got, ok := private[name]; !ok || got != want {
			t.Errorf("%s: private = %v (present %v), want %v", name, got, ok, want)
		}
	}
}

// D definitions and calls: a member is qualified by its aggregate, a constructor is
// `this`, and a call is a free function, a method or a member of a module.
func TestDCallShapes(t *testing.T) {
	refs, res := shapeOf(t, "src/shop/cart.d", `module shop.cart;
import shop.money;

class Cart {
    this(int t) {}
    int total(Money m) {
        auto z = zero();
        shop.util.slug("a");
        Cart c = make();
        c.again();
        return new Cart(1).pub();
    }
}
`)
	for name, want := range map[string]struct{ kind, recv string }{
		"zero":  {model.ReceiverBare, ""},
		"slug":  {model.ReceiverPath, "shop.util"},
		"make":  {model.ReceiverBare, ""},
		"again": {model.ReceiverType, "Cart"},
		"pub":   {model.ReceiverType, "Cart"},
	} {
		got, ok := refs[name]
		if !ok || got.ReceiverKind != want.kind || got.Receiver != want.recv {
			t.Errorf("%s = %+v, want %s %q", name, got, want.kind, want.recv)
		}
	}
	for _, s := range res.Symbols {
		if s.Name == "total" && s.FQN != "src/shop/cart.d:Cart.total" {
			t.Errorf("total = %q, want it qualified by Cart", s.FQN)
		}
	}
}

// Crystal: a `require` names a file by a path relative to this one, a glob, or a lookup.
func TestCrystalImports(t *testing.T) {
	res := parse(t, "src/shop/cart.cr", `require "json"
require "./money"
require "../lib/util.cr"
require "./shop/*"
require "shop/util"
`)
	wantRows(t, res, []string{"json ", "src/shop/money ", "src/lib/util ", "src/shop/shop/* ", "shop/util "})
}

// Crystal definitions and calls: a type is qualified by the namespaces around it, a
// method by the type, a private method is flagged, and a typed local is a call on its type.
func TestCrystalCallShapes(t *testing.T) {
	refs, res := shapeOf(t, "src/shop/cart.cr", `module Shop
  class Cart
    def total(other : Money)
      x : Fmt = Fmt.new
      x.pad(3)
      other.plus(1)
      Util::Strings.slug("a")
      helper(1)
      puts "hi"
      self.again
    end

    private def helper(x)
      x
    end
  end
end

class Shop::Item
  def price
    1
  end
end
`)
	for name, want := range map[string]struct{ kind, recv string }{
		"pad":    {model.ReceiverType, "Fmt"},
		"plus":   {model.ReceiverType, "Money"},
		"slug":   {model.ReceiverScope, "Util::Strings"},
		"helper": {model.ReceiverBare, ""},
		"puts":   {model.ReceiverBare, ""},
		"again":  {model.ReceiverSelf, "self"},
	} {
		got, ok := refs[name]
		if !ok || got.ReceiverKind != want.kind || got.Receiver != want.recv {
			t.Errorf("%s = %+v, want %s %q", name, got, want.kind, want.recv)
		}
	}
	quals := map[string]string{}
	private := map[string]bool{}
	for _, s := range res.Symbols {
		quals[s.Name] = s.FQN
		private[s.Name] = s.Private
	}
	for name, want := range map[string]string{
		"total": "src/shop/cart.cr:Shop.Cart.total", "Cart": "src/shop/cart.cr:Shop.Cart",
		"Item": "src/shop/cart.cr:Shop.Item", "price": "src/shop/cart.cr:Shop.Item.price",
	} {
		if quals[name] != want {
			t.Errorf("%s = %q, want %q", name, quals[name], want)
		}
	}
	if !private["helper"] || private["total"] {
		t.Errorf("private: helper = %v, total = %v", private["helper"], private["total"])
	}
}

// ReScript: `open`, `include` and `module X = A.B` bring a module in or rename it, and a
// call is made on a module path; the right of a pipe is a call, and a parameter that
// the function applies is a call of a value.
func TestReScriptImports(t *testing.T) {
	res := parse(t, "src/Cart.res", `open Money
open! Util.Strings
include Base
module M = Money
module Fmt = Util.Format
module Inner = {
  open Hidden
  let go = () => 1
}

let apply = (f, x) => f(x)
let total = items => {
  let z = Money.zero()
  items->Belt.Array.length->ignore
  z->Money.fmt
  Util.slug("a")
}
`)
	wantRows(t, res, []string{
		"Money import", "Util.Strings import", "Base import", "Money alias:M", "Util.Format alias:Fmt",
	})
	refs, _ := shapeOf(t, "src/Cart.res", `let apply = (f, x) => f(x)
let total = items => {
  let z = Money.zero()
  items->Belt.Array.length->ignore
  z->Money.fmt
  helper(1)
}
`)
	for name, want := range map[string]struct{ kind, recv string }{
		"zero":   {model.ReceiverName, "Money"},
		"length": {model.ReceiverPath, "Belt.Array"},
		"fmt":    {model.ReceiverName, "Money"},
		"ignore": {model.ReceiverBare, ""},
		"helper": {model.ReceiverBare, ""},
	} {
		got, ok := refs[name]
		if !ok || got.ReceiverKind != want.kind || got.Receiver != want.recv {
			t.Errorf("%s = %+v, want %s %q", name, got, want.kind, want.recv)
		}
	}
	if got, ok := refs["f"]; !ok || !strings.HasSuffix(got.Kind, IndirectCallSuffix) {
		t.Errorf("f(x) where f is a parameter should be an indirect call: %+v", got)
	}
}

// GDScript: what names another script. A res:// path is the path beneath the project, a
// path relative to the script is its repository path, and `extends` by a class_name is
// kept by the name. Every definition is qualified by its script.
func TestGDScriptImports(t *testing.T) {
	res := parse(t, "scripts/player.gd", `class_name Player
extends Base

const Weapon = preload("res://scripts/weapon.gd")
const Local = preload("./local.gd")
const Scene = preload("res://scenes/main.tscn")
var Enemy = load("res://enemies/enemy.gd")
@onready var Hud = preload("res://ui/hud.gd")

class Inner:
	func ping():
		pass

func helper():
	pass
`)
	wantRows(t, res, []string{
		"class:Base include", "scripts/weapon alias:Weapon", "scripts/local alias:Local",
		"enemies/enemy alias:Enemy", "ui/hud alias:Hud",
	})
	quals := map[string]string{}
	for _, s := range res.Symbols {
		quals[s.Name] = s.FQN
	}
	for name, want := range map[string]string{
		"helper": "scripts/player.gd:Player.helper", "Inner": "scripts/player.gd:Player.Inner",
		"ping": "scripts/player.gd:Player.Inner.ping", "Player": "",
	} {
		if quals[name] != want {
			t.Errorf("%s = %q, want %q", name, quals[name], want)
		}
	}

	// A script with no class_name is qualified by its file's name, and extends a path.
	res = parse(t, "scripts/weapon.gd", "extends \"res://scripts/base.gd\"\n\nfunc _init():\n\tpass\n\nfunc fire():\n\tpass\n")
	wantRows(t, res, []string{"scripts/base include"})
	got := map[string]string{}
	for _, s := range res.Symbols {
		got[s.Name] = s.FQN
	}
	if got["fire"] != "scripts/weapon.gd:weapon.fire" || got["_init"] != "scripts/weapon.gd:weapon._init" {
		t.Errorf("members of a script with no class_name: %+v", got)
	}
}

// GDScript calls: a member is called bare, on self, on super, on a type by its name or on
// a value whose type the source states.
func TestGDScriptCallShapes(t *testing.T) {
	refs, _ := shapeOf(t, "scripts/player.gd", `class_name Player
extends Base

const Weapon = preload("res://scripts/weapon.gd")
var hp: Health

func _ready(other: Player):
	var w := Weapon.new()
	w.fire()
	hp.hurt(1)
	other.helper(1)
	helper(1)
	self.helper(2)
	super._ready()
	Util.slug("a")
`)
	for name, want := range map[string]struct{ kind, recv string }{
		"new":    {model.ReceiverName, "Weapon"},
		"fire":   {model.ReceiverType, "Weapon"},
		"hurt":   {model.ReceiverType, "Health"},
		"helper": {model.ReceiverType, "Player"},
		"_ready": {model.ReceiverSuper, "super"},
		"slug":   {model.ReceiverName, "Util"},
	} {
		got, ok := refs[name]
		if !ok || got.ReceiverKind != want.kind || got.Receiver != want.recv {
			t.Errorf("%s = %+v, want %s %q", name, got, want.kind, want.recv)
		}
	}
}

// HCL: a reference is the traversal's address, and a module block is a row of its source.
func TestHCLReferencesAndModules(t *testing.T) {
	res := parse(t, "infra/main.tf", `module "net" {
  source = "./modules/net"
  cidr   = var.cidr
}

module "up" {
  source = "../shared"
}

module "vpc" {
  source = "terraform-aws-modules/vpc/aws"
}

module "out" {
  source = "../../../outside"
}

resource "aws_instance" "web" {
  ami       = data.aws_ami.ubuntu.id
  subnet_id = module.net.subnet_id
  tags      = merge(local.tags, { Name = "${var.name}-${each.key}" })
  sgs       = [aws_security_group.web.id, aws_security_group.db[0].id]
  count     = length(var.names)
  provider  = aws.west

  dynamic "ebs" {
    for_each = var.disks
    content {
      size = ebs.value.size
      name = "${count.index}-${self.id}-${path.module}"
    }
  }
}
`)
	got := map[string]bool{}
	for _, r := range res.References {
		got[r.Name] = true
	}
	for _, want := range []string{
		"var.cidr", "data.aws_ami.ubuntu", "module.net", "module.net.subnet_id", "local.tags", "var.name",
		"aws_security_group.web", "aws_security_group.db", "var.names", "provider.aws.west", "var.disks",
	} {
		if !got[want] {
			t.Errorf("no reference %q in %v", want, got)
		}
	}
	for _, not := range []string{"each.key", "count.index", "self.id", "path.module", "ebs.value", "aws_instance.web"} {
		if got[not] {
			t.Errorf("%q is no address and was read", not)
		}
	}
	wantRows(t, res, []string{
		"net=infra/modules/net include", "up=shared include", "vpc=remote:terraform-aws-modules/vpc/aws include",
	})

	// A .tfvars sets the variables of its own directory.
	res = parse(t, "envs/prod/terraform.tfvars", "region = \"eu\"\nsize   = 3\n")
	got = map[string]bool{}
	for _, r := range res.References {
		got[r.Name] = true
	}
	if !got["var.region"] || !got["var.size"] {
		t.Errorf("tfvars references = %v, want var.region and var.size", got)
	}
}

// Rust `use`: a list, a nested list, a rename, `self` and a glob each leave one
// row per leaf, and the plain forms are unchanged.
func TestRustUseImports(t *testing.T) {
	res := parse(t, "src/main.rs", `use crate::core::utils::{resolved_command, tool_exists};
use a::{b::{c, d}, e};
use x::y::{self, z as w};
use p::q as r;
use serde_json as json;
use m::n::*;
use super::*;
use std::fmt::Display as _;
use ::std::io;
pub use crate::api::{Client, error::{Error as ApiError}};
use plain::path::item;

mod inner {
    use crate::deep::{one, two};
    fn f() { use crate::in_fn::helper; }
}
`)
	wantRows(t, res, []string{
		"crate::core::utils::resolved_command ",
		"crate::core::utils::tool_exists ",
		"a::b::c ", "a::b::d ", "a::e ",
		"x::y ",
		"x::y .w=z",
		"p .r=q",
		"serde_json json",
		"m::n::* ",
		"super::* ",
		"std::io ",
		"crate::api::Client ",
		"crate::api::error .ApiError=Error",
		"plain::path::item ",
		"crate::deep::one ", "crate::deep::two ",
		"crate::in_fn::helper ",
	})
	got := importRows(res)
	for _, bad := range []string{"std::fmt::Display ", "std::fmt .Display=_", "x::y::z "} {
		if got[bad] {
			t.Errorf("unexpected import row %q in %+v", bad, res.Imports)
		}
	}
}

// Dart's show and hide combinators are recorded on the row, on imports and on
// exports, beside a prefix when there is one. A URI or a comment that holds the
// word is not a combinator.
func TestDartCombinators(t *testing.T) {
	res := parse(t, "lib/app.dart", `import 'a.dart' show f, g;
import 'b.dart' hide h;
import 'c.dart' as c show k;
import 'd/show hide.dart'; // show nothing
export 'e.dart' show m hide n;
export 'f.dart';
`)
	for path, want := range map[string]string{
		"lib/a":           "show:f,g",
		"lib/b":           "hiding:h",
		"lib/c":           "c;show:k",
		"lib/d/show hide": "",
		"lib/e":           "export;show:m;hiding:n",
		"lib/f":           "export",
	} {
		if got, ok := importAlias(res, path); !ok || got != want {
			t.Errorf("%s: alias = %q (found %v), want %q; rows %v", path, got, ok, want, importPaths(res))
		}
	}
}
