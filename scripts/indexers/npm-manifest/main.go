// Command npm-manifest prints the Go literal for one npm-distributed
// indexer's closure, from the public registry: the top package at the pinned
// version, and each dependency resolved to the highest version its range
// allows, with each package's SHA-512 integrity and licence. It refuses a
// closure that is not flat (a dependency with dependencies of its own) or that
// has an install script.
//
//	go run ./scripts/indexers/npm-manifest @sourcegraph/scip-typescript 0.3.14 typescript=5.9.3
//
// A name=version argument pins that dependency exactly instead of resolving
// its range. Paste the output into internal/indexer/npmmanifest.go.
package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
	"time"
)

type version struct {
	Version      string            `json:"version"`
	License      any               `json:"license"`
	Dependencies map[string]string `json:"dependencies"`
	Bin          any               `json:"bin"`
	Scripts      map[string]string `json:"scripts"`
	Dist         struct {
		Integrity string `json:"integrity"`
	} `json:"dist"`
}

var client = &http.Client{Timeout: 30 * time.Second}

func get(name, ver string) (version, error) {
	var v version
	u := "https://registry.npmjs.org/" + strings.Replace(url.PathEscape(name), "%40", "@", 1) + "/" + url.PathEscape(ver)
	resp, err := client.Get(u) //nolint:gosec // G704: the host is the constant npm registry; name and ver are path-escaped into the path of a dev tool
	if err != nil {
		return v, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return v, fmt.Errorf("%s: %s", u, resp.Status)
	}
	return v, json.NewDecoder(resp.Body).Decode(&v)
}

func license(l any) string {
	switch x := l.(type) {
	case string:
		return x
	case map[string]any:
		if s, ok := x["type"].(string); ok {
			return s
		}
	}
	return "NOASSERTION"
}

func main() {
	if len(os.Args) < 3 {
		fmt.Fprintln(os.Stderr, "usage: npm-manifest <package> <version> [dep=version ...]")
		os.Exit(2)
	}
	exact := map[string]string{}
	for _, a := range os.Args[3:] {
		k, v, _ := strings.Cut(a, "=")
		exact[k] = v
	}
	top, err := get(os.Args[1], os.Args[2])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	check := func(name string, v version) {
		for _, s := range []string{"preinstall", "install", "postinstall", "prepare"} {
			if _, ok := v.Scripts[s]; ok {
				fmt.Fprintf(os.Stderr, "%s@%s has a %s script: refusing\n", name, v.Version, s)
				os.Exit(1)
			}
		}
	}
	check(os.Args[1], top)
	fmt.Printf("Top: NPMPackage{Name: %q, Version: %q, Integrity: %q, License: %q},\n", os.Args[1], top.Version, top.Dist.Integrity, license(top.License))
	names := make([]string, 0, len(top.Dependencies))
	for n := range top.Dependencies {
		names = append(names, n)
	}
	sort.Strings(names)
	fmt.Println("Deps: []NPMPackage{")
	for _, n := range names {
		tag := exact[n]
		if tag == "" {
			// The registry resolves a range for /<name>/<range> requests.
			tag = top.Dependencies[n]
		}
		d, err := get(n, tag)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		check(n, d)
		if len(d.Dependencies) > 0 {
			fmt.Fprintf(os.Stderr, "%s@%s has dependencies %v: the closure is not flat, extend this tool first\n", n, d.Version, d.Dependencies)
			os.Exit(1)
		}
		fmt.Printf("\t{Name: %q, Version: %q, Integrity: %q, License: %q},\n", n, d.Version, d.Dist.Integrity, license(d.License))
	}
	fmt.Println("},")
}
