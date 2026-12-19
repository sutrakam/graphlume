package pipeline

import (
	"context"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// dispatchEdges indexes testdata/dispatch/<fixture> and returns the call
// edges the dispatch pass wrote, as "caller -> handler's FQN".
func dispatchEdges(t *testing.T, fixture string) []string {
	t.Helper()
	ctx := context.Background()
	root, err := filepath.Abs(filepath.Join("testdata", "dispatch", fixture))
	if err != nil {
		t.Fatal(err)
	}
	reg, runID, _ := indexTree(t, root, filepath.Join(t.TempDir(), "index.db"))
	st, err := BindDispatch(ctx, reg, runID)
	if err != nil {
		t.Fatalf("BindDispatch: %v", err)
	}
	// Running it again adds nothing and removes nothing.
	again, err := BindDispatch(ctx, reg, runID)
	if err != nil {
		t.Fatalf("BindDispatch (second run): %v", err)
	}
	if again.Edges != 0 || again.Removed != 0 || again.Bound != st.Bound {
		t.Errorf("second run changed the graph: first %+v, second %+v", st, again)
	}
	syms, err := reg.Symbols(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	byID := map[int64]model.Symbol{}
	for _, s := range syms {
		byID[s.ID] = s
	}
	edges, err := reg.Edges(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range edges {
		if e.Kind != model.EdgeCalls || !strings.HasPrefix(e.Evidence.Detail, "dispatch: ") {
			continue
		}
		if e.Confidence != model.ConfidenceMedium {
			t.Errorf("dispatch edge %s -> %s is %s; a framework's naming rule is medium",
				byID[e.SrcID].Name, byID[e.DstID].FQN, e.Confidence)
		}
		if e.Evidence.Source != model.SourceSourceCode || e.Evidence.FilePath == "" || e.Evidence.Range.Start.Line == 0 {
			t.Errorf("dispatch edge carries no usable provenance: %+v", e.Evidence)
		}
		out = append(out, byID[e.SrcID].Name+" -> "+byID[e.DstID].FQN)
	}
	sort.Strings(out)
	return out
}

func checkDispatch(t *testing.T, fixture string, want []string) {
	t.Helper()
	got := dispatchEdges(t, fixture)
	sort.Strings(want)
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("%s dispatch edges:\n got:\n  %s\nwant:\n  %s", fixture,
			strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
}

// TestDispatchMediatR: `mediator.Send(new Add.Command(..))` reaches the Handle
// of the class implementing IRequestHandler<Add.Command, ..>. Two features
// each nest a Command in a class called Add: each controller reaches its own
// feature's handler. A notification reaches every handler of it. Send on
// something that is not a mediator reaches nothing.
func TestDispatchMediatR(t *testing.T) {
	checkDispatch(t, "mediatr", []string{
		"FavoriteAdd -> Features/Favorites/Add.cs:Add.Handler.Handle",
		"FavoriteFromBody -> Features/Favorites/Add.cs:Add.Handler.Handle",
		"Follow -> Features/Followers/Add.cs:Add.Handler.Handle",
		"Announce -> Features/Favorites/FavoriteAdded.cs:AuditFavorite.Handle",
		"Announce -> Features/Favorites/FavoriteAdded.cs:EmailFavorite.Handle",
	})
}

// TestDispatchLaravel: `dispatch(new Job)` and `Job::dispatch()` reach the
// job's handle; `event(new E)` and `E::dispatch()` reach the handle of every
// listener type-hinted with E. The job is named through the file's `use`, so
// a second SendWelcome in another namespace is not reached, and a class the
// repository does not declare reaches nothing.
func TestDispatchLaravel(t *testing.T) {
	checkDispatch(t, "laravel", []string{
		"register -> app/Jobs/SendWelcome.php:SendWelcome.handle",
		"registerStatic -> app/Jobs/SendWelcome.php:SendWelcome.handle",
		"ship -> app/Listeners/SendShipmentNotification.php:SendShipmentNotification.handle",
		"ship -> app/Listeners/UpdateStock.php:UpdateStock.handle",
		"shipStatic -> app/Listeners/SendShipmentNotification.php:SendShipmentNotification.handle",
		"shipStatic -> app/Listeners/UpdateStock.php:UpdateStock.handle",
	})
}

// TestDispatchRubyJobs: ActiveJob's perform_later and Sidekiq's perform_async
// reach the job class's perform. `ReportJob.perform_later` with a ReportJob in
// two modules, neither nearer the caller, reaches neither: a wrong caller is
// worse than a missing one. perform_later on a lower-case receiver is not a
// job class.
func TestDispatchRubyJobs(t *testing.T) {
	checkDispatch(t, "rails", []string{
		"create -> app/jobs/welcome_job.rb:WelcomeJob.perform",
		"crunch -> app/workers/hard_worker.rb:HardWorker.perform",
		"nightly -> app/jobs/billing/report_job.rb:Billing.ReportJob.perform",
	})
}

// TestDispatchSpringEvents: publishEvent(new OrderPlaced(..)) reaches every
// @EventListener method taking com.shop.orders.OrderPlaced, by parameter or
// by the annotation's class. The listener of com.shop.legacy.OrderPlaced, a
// different class of the same name, is not reached.
func TestDispatchSpringEvents(t *testing.T) {
	checkDispatch(t, "spring", []string{
		"place -> src/main/java/com/shop/audit/AuditListener.java:AuditListener.onOrder",
		"place -> src/main/java/com/shop/audit/MailListener.java:MailListener.sendMail",
		"placeLater -> src/main/java/com/shop/audit/AuditListener.java:AuditListener.onOrder",
		"placeLater -> src/main/java/com/shop/audit/MailListener.java:MailListener.sendMail",
	})
}

// TestDispatchEdgesAreTakenBack: an edge an earlier pass wrote is removed
// when the pairing no longer holds. Read as a single-handler broker, the two
// listeners of one event are a tie nothing breaks, so the four edges go.
func TestDispatchEdgesAreTakenBack(t *testing.T) {
	ctx := context.Background()
	root, err := filepath.Abs(filepath.Join("testdata", "dispatch", "spring"))
	if err != nil {
		t.Fatal(err)
	}
	reg, runID, _ := indexTree(t, root, filepath.Join(t.TempDir(), "index.db"))
	fan := []registry.DispatchBroker{{Name: "spring-event", Label: "Spring application event", FanOut: true}}
	st, err := reg.BindDispatch(ctx, runID, fan)
	if err != nil || st.Edges != 4 || st.Bound != 2 {
		t.Fatalf("fan-out: %+v, %v; want 4 edges from 2 sites", st, err)
	}
	fan[0].FanOut = false
	st, err = reg.BindDispatch(ctx, runID, fan)
	if err != nil || st.Removed != 4 || st.Edges != 0 || st.Ambiguous != 2 {
		t.Fatalf("single handler: %+v, %v; want the 4 edges removed and 2 ambiguous sites", st, err)
	}
}

// TestDispatchNestCQRS: commandBus.execute(new CreateUserCommand(..)) reaches
// the execute of the @CommandHandler(CreateUserCommand) class, and
// eventBus.publish(new UserCreatedEvent(..)) the handle of its
// @EventsHandler. execute on something that is not a bus reaches nothing.
func TestDispatchNestCQRS(t *testing.T) {
	checkDispatch(t, "nest", []string{
		"create -> src/users/create-user.handler.ts:CreateUserHandler.execute",
		"execute -> src/users/user-created.handler.ts:UserCreatedHandler.handle",
	})
}

// TestDispatchCelery: `task.delay()` and `task.apply_async()` in one module
// run the task function another module decorates. `timer.delay(5)` names no
// task and reaches nothing.
func TestDispatchCelery(t *testing.T) {
	checkDispatch(t, "celery", []string{
		"index -> app/tasks.py:send_email",
		"later -> app/tasks.py:send_email",
		"start -> app/tasks.py:long_task",
	})
}
