// Command npm-manifest prints the Go literal for one npm-distributed
// indexer's closure, from the public registry: the top package at the pinned
// version, and every transitive dependency resolved to the highest plain
// release its range allows that was published on or before -before (default
// today minus 14 days, UTC), each with its SHA-512 integrity and licence. A
// dependency whose version conflicts with the one Node would find higher up is
// nested under its dependant. It refuses a package with a preinstall, install
// or postinstall script, or a native addon (binding.gyp).
//
//	go run ./scripts/indexers/npm-manifest -before 2026-11-22 svelte2tsx 0.7.63 svelte=5.57.3 typescript=5.9.3
//
// A name=version argument pins that package exactly instead of resolving its
// range; a pin the top package names as a peer dependency is listed in Peers.
// Paste the output into internal/indexer/npmmanifest.go.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

type version struct {
	Version              string            `json:"version"`
	License              any               `json:"license"`
	Dependencies         map[string]string `json:"dependencies"`
	OptionalDependencies map[string]string `json:"optionalDependencies"`
	PeerDependencies     map[string]string `json:"peerDependencies"`
	Scripts              map[string]string `json:"scripts"`
	GypFile              any               `json:"gypfile"`
	OS                   []string          `json:"os"`
	CPU                  []string          `json:"cpu"`
	Dist                 struct {
		Integrity string `json:"integrity"`
	} `json:"dist"`
}

type packument struct {
	Versions map[string]version `json:"versions"`
	Time     map[string]string  `json:"time"`
}

var client = &http.Client{Timeout: 30 * time.Second}

// httpRegistry reads packuments from the public npm registry.
type httpRegistry struct{}

func (httpRegistry) Releases(name string) (map[string]Release, error) {
	u := "https://registry.npmjs.org/" + strings.Replace(url.PathEscape(name), "%40", "@", 1)
	resp, err := client.Get(u) //nolint:gosec // G704: the host is the constant npm registry; name is path-escaped into the path of a dev tool
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: %s", u, resp.Status)
	}
	var doc packument
	if err := json.NewDecoder(resp.Body).Decode(&doc); err != nil {
		return nil, fmt.Errorf("%s: %w", u, err)
	}
	out := make(map[string]Release, len(doc.Versions))
	for v, d := range doc.Versions {
		r := Release{
			Version:              v,
			License:              license(d.License),
			Integrity:            d.Dist.Integrity,
			Dependencies:         d.Dependencies,
			OptionalDependencies: d.OptionalDependencies,
			PeerDependencies:     d.PeerDependencies,
			Scripts:              d.Scripts,
			OS:                   d.OS,
			CPU:                  d.CPU,
			GypFile:              d.GypFile == true,
		}
		if t, err := time.Parse(time.RFC3339, doc.Time[v]); err == nil {
			r.Published = t
		} else {
			// No publish time: treat it as too new to pick from a range.
			r.Published = time.Date(9999, 1, 1, 0, 0, 0, 0, time.UTC)
		}
		out[v] = r
	}
	return out, nil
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
	defBefore := time.Now().UTC().AddDate(0, 0, -14).Format("2006-01-02")
	beforeFlag := flag.String("before", defBefore, "pick only releases published on or before this date (YYYY-MM-DD, UTC)")
	flag.Usage = func() {
		fmt.Fprintln(os.Stderr, "usage: npm-manifest [-before YYYY-MM-DD] <package> <version> [name=version ...]")
	}
	flag.Parse()
	args := flag.Args()
	if len(args) < 2 {
		flag.Usage()
		os.Exit(2)
	}
	day, err := time.Parse("2006-01-02", *beforeFlag)
	if err != nil {
		fmt.Fprintln(os.Stderr, "-before:", err)
		os.Exit(2)
	}
	exact := map[string]string{}
	for _, a := range args[2:] {
		k, v, ok := strings.Cut(a, "=")
		if !ok || k == "" || v == "" {
			fmt.Fprintf(os.Stderr, "%q is not name=version\n", a)
			os.Exit(2)
		}
		exact[k] = v
	}
	// "On or before" the date includes the whole of that UTC day.
	cl, err := Resolve(httpRegistry{}, args[0], args[1], exact, day.Add(24*time.Hour-time.Nanosecond))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Printf("// go run ./scripts/indexers/npm-manifest -before %s %s\n", *beforeFlag, strings.Join(args, " "))
	fmt.Printf("Top: NPMPackage{%s},\n", fields(cl.Top))
	fmt.Println("Deps: []NPMPackage{")
	for _, d := range cl.Deps {
		fmt.Printf("\t{%s},\n", fields(d))
	}
	fmt.Println("},")
	if len(cl.Peers) > 0 {
		quoted := make([]string, len(cl.Peers))
		for i, p := range cl.Peers {
			quoted[i] = fmt.Sprintf("%q", p)
		}
		fmt.Printf("Peers: []string{%s},\n", strings.Join(quoted, ", "))
	}
}

func fields(p Pkg) string {
	s := fmt.Sprintf("Name: %q, Version: %q, Integrity: %q, License: %q", p.Name, p.Version, p.Integrity, p.License)
	if p.InstallDir != "" {
		s += fmt.Sprintf(", InstallDir: %q", p.InstallDir)
	}
	return s
}
