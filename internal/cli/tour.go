package cli

import (
	"context"
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"

	"github.com/spf13/cobra"
)

// # Tours
//
// A tour is an order to read the code in: where requests enter, and what each
// entry point then calls. It is built from the graph alone, so it is
// deterministic, offline and needs no model, and every line of it is a
// relationship the index holds at the confidence asked for. An agent that wants
// prose can narrate the structure; the structure is what stays true.
//
// Entry points are HTTP routes with a bound handler and the `main` functions.
// The stops are ordered by how much each reaches, so the entry points that
// explain the most come first, then by path so the order is the same every run.

// tourSource is the part of the registry a tour reads.
type tourSource interface {
	EndpointReport(ctx context.Context, runID int64) ([]registry.Endpoint, error)
	OutgoingEdges(ctx context.Context, runID, symbolID int64, limit int, filter registry.EdgeFilter) ([]registry.EdgeHit, error)
	SymbolByID(ctx context.Context, runID, id int64) (registry.SymbolHit, bool, error)
	FindSymbolsByName(ctx context.Context, runID int64, name, kind string, limit int) ([]registry.SymbolHit, error)
}

// tourOptions bound a tour.
type tourOptions struct {
	Stops         int
	Depth         int
	Width         int
	MinConfidence model.Confidence
}

// tourStep is one thing an entry point reaches.
type tourStep struct {
	Name       string `json:"name"`
	Depth      int    `json:"depth"`
	Confidence string `json:"confidence"`
	CalledAt   string `json:"called_at"`
}

// tourStop is one entry point and what it reaches.
type tourStop struct {
	Entry  string     `json:"entry"`
	Where  string     `json:"where"`
	Routes []string   `json:"routes,omitempty"`
	Steps  []tourStep `json:"steps"`
}

// buildTour reads the entry points and what each reaches.
func buildTour(ctx context.Context, src tourSource, runID int64, opts tourOptions) ([]tourStop, error) {
	type entry struct {
		id     int64
		routes []string
	}
	entries := map[int64]*entry{}
	var order []int64
	add := func(id int64, route string) {
		e, ok := entries[id]
		if !ok {
			e = &entry{id: id}
			entries[id] = e
			order = append(order, id)
		}
		if route != "" {
			e.routes = append(e.routes, route)
		}
	}

	endpoints, err := src.EndpointReport(ctx, runID)
	if err != nil {
		return nil, fmt.Errorf("tour: read routes: %w", err)
	}
	for _, ep := range endpoints {
		if ep.HandlerID != 0 {
			add(ep.HandlerID, ep.Signature)
		}
	}
	mains, err := src.FindSymbolsByName(ctx, runID, "main", "function", 20)
	if err != nil {
		return nil, fmt.Errorf("tour: read main: %w", err)
	}
	for _, m := range mains {
		add(m.ID, "")
	}

	filter := registry.EdgeFilter{Kinds: []string{string(model.EdgeCalls)}, MinConfidence: opts.MinConfidence}
	var stops []tourStop
	for _, id := range order {
		sym, ok, err := src.SymbolByID(ctx, runID, id)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		steps, err := tourSteps(ctx, src, runID, id, filter, opts)
		if err != nil {
			return nil, err
		}
		if len(steps) == 0 && len(entries[id].routes) == 0 {
			continue // a main that calls nothing the index bound says nothing
		}
		sort.Strings(entries[id].routes)
		stops = append(stops, tourStop{
			Entry:  sym.Name,
			Where:  fmt.Sprintf("%s:%d", sym.FilePath, sym.StartLine),
			Routes: entries[id].routes,
			Steps:  steps,
		})
	}
	sort.SliceStable(stops, func(i, j int) bool {
		if len(stops[i].Steps) != len(stops[j].Steps) {
			return len(stops[i].Steps) > len(stops[j].Steps)
		}
		return stops[i].Where < stops[j].Where
	})
	if opts.Stops > 0 && len(stops) > opts.Stops {
		stops = stops[:opts.Stops]
	}
	return stops, nil
}

// tourSteps walks outwards from an entry point, breadth first, to opts.Depth,
// taking at most opts.Width callees of each and every symbol once.
func tourSteps(ctx context.Context, src tourSource, runID, from int64, filter registry.EdgeFilter, opts tourOptions) ([]tourStep, error) {
	seen := map[int64]struct{}{from: {}}
	frontier := []int64{from}
	var steps []tourStep
	for depth := 1; depth <= opts.Depth && len(frontier) > 0; depth++ {
		var next []int64
		for _, id := range frontier {
			edges, err := src.OutgoingEdges(ctx, runID, id, opts.Width*2, filter)
			if err != nil {
				return nil, err
			}
			taken := 0
			for _, e := range edges {
				if taken >= opts.Width {
					break
				}
				if _, dup := seen[e.DstID]; dup {
					continue
				}
				seen[e.DstID] = struct{}{}
				taken++
				steps = append(steps, tourStep{
					Name: e.DstName, Depth: depth, Confidence: e.Confidence,
					CalledAt: fmt.Sprintf("%s:%d", e.EvidenceFile, e.EvidenceLine),
				})
				next = append(next, e.DstID)
			}
		}
		frontier = next
	}
	return steps, nil
}

// writeTour prints a tour as numbered stops.
func writeTour(w io.Writer, stops []tourStop) {
	if len(stops) == 0 {
		fmt.Fprintln(w, "No entry points found: the index holds no route with a bound handler and no main function that calls anything it bound.")
		return
	}
	for i, s := range stops {
		fmt.Fprintf(w, "%d. %s  (%s)\n", i+1, s.Entry, s.Where)
		for _, r := range s.Routes {
			fmt.Fprintf(w, "   serves %s\n", r)
		}
		for _, st := range s.Steps {
			fmt.Fprintf(w, "   %s-> %s  [%s, called at %s]\n", strings.Repeat("  ", st.Depth-1), st.Name, st.Confidence, st.CalledAt)
		}
		fmt.Fprintln(w)
	}
}

func newTourCmd(g *Global) *cobra.Command {
	var opts tourOptions
	var minConfidence string
	cmd := &cobra.Command{
		Use:   "tour",
		Short: "An order to read the code in: entry points, then what each calls",
		Long: `Builds a walkthrough from the graph: the HTTP routes with a bound handler and
the main functions, each followed by the calls it makes, breadth first.

Entry points that reach the most come first, then by path, so the order is the
same every run. Every line is a relationship the index holds at or above
--min-confidence (high by default); nothing is guessed and no model is used.

  graphlume tour
  graphlume tour --depth 3 --limit 5 --json`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			opts.MinConfidence = model.Confidence(minConfidence)
			if !opts.MinConfidence.Valid() {
				return fmt.Errorf("--min-confidence %q: want exact, high, medium or low", minConfidence)
			}
			if opts.Depth < 1 || opts.Width < 1 {
				return fmt.Errorf("--depth and --width must be at least 1")
			}
			s, err := openQuery(ctx, g)
			if err != nil {
				return err
			}
			defer s.close()
			stops, err := buildTour(ctx, s.reg, s.runID, opts)
			if err != nil {
				return err
			}
			if g.JSON {
				if stops == nil {
					stops = []tourStop{}
				}
				return emitJSON(cmd.OutOrStdout(), map[string]any{"index_revision": s.runID, "stops": stops})
			}
			writeTour(cmd.OutOrStdout(), stops)
			return nil
		},
	}
	cmd.Flags().IntVar(&opts.Stops, "limit", 8, "maximum entry points to show")
	cmd.Flags().IntVar(&opts.Depth, "depth", 2, "how many calls deep to follow from each entry point")
	cmd.Flags().IntVar(&opts.Width, "width", 5, "most callees to follow from each symbol")
	cmd.Flags().StringVar(&minConfidence, "min-confidence", "high", "lowest confidence to follow: exact, high, medium, low")
	return cmd
}
