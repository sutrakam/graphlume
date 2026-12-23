package pipeline

import (
	"context"
	"fmt"

	"github.com/sutrakam/graphlume/internal/analyze/events"
	"github.com/sutrakam/graphlume/internal/registry"
)

// BindDispatch writes the call edges a framework makes on the program's
// behalf: a mediator's Send to the request's handler, a queued job to its
// perform, a published application event to its listeners. Both ends were
// read one file at a time (events.Extract); the pairing needs the whole run.
func BindDispatch(ctx context.Context, reg *registry.Registry, runID int64) (registry.DispatchStats, error) {
	list := events.DispatchBrokers()
	brokers := make([]registry.DispatchBroker, 0, len(list))
	for _, b := range list {
		brokers = append(brokers, registry.DispatchBroker{
			Name: string(b.Broker), Label: b.Label, FanOut: b.FanOut, Fallback: string(b.Fallback),
		})
	}
	st, err := reg.BindDispatch(ctx, runID, brokers)
	if err != nil {
		return st, fmt.Errorf("dispatch edges: %w", err)
	}
	return st, nil
}
