package pipeline

import (
	"context"
	"fmt"
	"path"
	"sort"
	"strings"

	"github.com/sutrakam/graphlume/internal/analyze"
	"github.com/sutrakam/graphlume/internal/analyze/events"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/internal/relazy"
	"github.com/sutrakam/graphlume/pkg/model"
)

// A Kafka producer often names its topic through another package:
// `sarama.ProducerMessage{Topic: kafka.Topic}`, with `var Topic = getTopic()`
// in package kafka returning "orders" unless the environment says otherwise.
// The extractor reads one file at a time and cannot say which topic that is,
// so the topic had consumers and no producer: "0 producers", a false absence.
//
// This pass sees the run. It follows the qualifier through the file's Go
// imports to the package's directory, reads the name's value there as the
// extractor reads a same-file constant (events.FileConstants), and writes the
// PUBLISHES or CONSUMES edge to that topic's node, at medium: the value is the
// default, which the environment may override. A topic no other site names
// has no node, and nothing is written for it.

// constantTopicDetail starts the detail of every edge this pass writes, so a
// later run can take back the ones that no longer hold.
const constantTopicDetail = "kafka topic through "

var (
	reGoImportLine = relazy.New(`^\s*(?:import\s+)?(?:([A-Za-z_]\w*|\.)\s+)?"([^"]+)"\s*$`)
)

// goImportsOf maps each local package name of a Go file to its import path:
// the alias, or the path's last segment.
func goImportsOf(src string) map[string]string {
	out := map[string]string{}
	in := false
	for _, l := range strings.Split(src, "\n") {
		t := strings.TrimSpace(l)
		switch {
		case strings.HasPrefix(t, "import ("):
			in = true
			continue
		case in && t == ")":
			in = false
			continue
		case !in && !strings.HasPrefix(t, "import "):
			if strings.HasPrefix(t, "func ") || strings.HasPrefix(t, "type ") {
				return out
			}
			continue
		}
		m := reGoImportLine.FindStringSubmatch(t)
		if m == nil || m[1] == "_" || m[1] == "." {
			continue
		}
		name := m[1]
		if name == "" {
			name = path.Base(m[2])
		}
		out[name] = m[2]
	}
	return out
}

// BindConstantTopics writes the Kafka edges whose topic is a name another Go
// package gives.
func BindConstantTopics(ctx context.Context, reg *registry.Registry, runID int64) (int, error) {
	files, err := reg.FilesMatchingSuffix(ctx, runID, `content : "Topic"`, []string{".go"})
	if err != nil {
		return 0, fmt.Errorf("constant topics: %w", err)
	}
	type site struct {
		file string
		s    events.QualifiedTopicSite
		imp  string
	}
	var sites []site
	names := map[string]bool{}
	for _, f := range files {
		ss := events.GoQualifiedTopicSites(f.Content)
		if len(ss) == 0 {
			continue
		}
		imps := goImportsOf(f.Content)
		for _, s := range ss {
			if imp, ok := imps[s.Qualifier]; ok {
				sites = append(sites, site{f.Path, s, imp})
				names[s.Name] = true
			}
		}
	}
	var edges []model.Edge
	if len(sites) > 0 {
		// The files that may give each name its value, with their text.
		var q []string
		for n := range names {
			q = append(q, `content : "`+n+`"`)
		}
		sort.Strings(q)
		defs, err := reg.FilesMatchingSuffix(ctx, runID, strings.Join(q, " OR "), []string{".go"})
		if err != nil {
			return 0, fmt.Errorf("constant topics: %w", err)
		}
		consts := map[string]map[string]string{} // path -> name -> value
		for _, d := range defs {
			consts[d.Path] = events.FileConstants(d.Content)
		}
		for _, st := range sites {
			topic, from := constantInPackage(consts, st.imp, st.s.Name)
			if topic == "" {
				continue
			}
			dst, err := reg.EventSymbolID(ctx, runID, analyze.EventFQN(events.BrokerKafka, topic))
			if err != nil {
				return 0, err
			}
			src, err := reg.InnermostDefinitionAt(ctx, runID, st.file, st.s.Line)
			if err != nil {
				return 0, err
			}
			if dst == 0 || src == 0 {
				continue
			}
			kind := model.EdgePublishes
			if st.s.Direction == events.DirectionConsume {
				kind = model.EdgeConsumes
			}
			edges = append(edges, model.Edge{
				SrcID: src, DstID: dst, Kind: kind, Confidence: model.ConfidenceMedium,
				Evidence: model.Evidence{
					FilePath: st.file,
					Range:    model.Range{Start: model.Position{Line: st.s.Line}},
					Source:   model.SourceSourceCode,
					Detail: constantTopicDetail + st.s.Qualifier + "." + st.s.Name +
						", which " + from + " gives the default \"" + topic + "\"",
				},
			})
		}
	}
	added, _, err := reg.ReplacePassEdges(ctx, runID, "event:"+string(events.BrokerKafka)+":", constantTopicDetail, edges)
	if err != nil {
		return 0, fmt.Errorf("constant topics: %w", err)
	}
	return added, nil
}

// constantInPackage is the value the Go package at import path imp gives
// name, and the file that gives it: the package is the directory whose path
// is the longest tail of imp. Two files of it giving different values give
// none.
func constantInPackage(consts map[string]map[string]string, imp, name string) (value, from string) {
	best := -1
	for p, c := range consts {
		v, ok := c[name]
		if !ok {
			continue
		}
		dir := path.Dir(p)
		if dir != imp && !strings.HasSuffix(imp, "/"+dir) {
			continue
		}
		switch {
		case len(dir) > best:
			best, value, from = len(dir), v, p
		case len(dir) == best && v != value:
			value = ""
		case len(dir) == best && p < from:
			from = p
		}
	}
	return value, from
}
