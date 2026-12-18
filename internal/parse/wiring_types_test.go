package parse

import "testing"

// typeUses returns the reference.type names of a parse, with the line of each.
func typeUses(t *testing.T, language, file, src string) map[string]int {
	t.Helper()
	out := map[string]int{}
	for _, r := range parseScript(t, language, file, src).References {
		if r.Kind == "reference.type" {
			out[r.Name] = r.Range.Start.Line
		}
	}
	return out
}

// TestPHPInjectionPointsAreTypeUses pins what a PHP container reads to inject:
// a constructor's or a method's parameter type, a promoted property's, and the
// class a `::class` names in a binding. None is a call, and each is a use of
// the class.
func TestPHPInjectionPointsAreTypeUses(t *testing.T) {
	src := `<?php
namespace App\Http;
use App\T\ArticleTransformer;
class ArticleController {
  public function __construct(ArticleTransformer $t, private \App\Repo $repo, ?Clock $clock = null) {}
  public function register() {
    $this->app->bind(PaymentGateway::class, StripeGateway::class);
    $this->app->singleton(\App\Contracts\Mailer::class, fn () => new SmtpMailer());
    $name = 'App\Models\User';
    $n = self::class;
  }
  public function index(ArticleFilter $filter): Paginate { return $filter->apply(); }
}
`
	got := typeUses(t, "php", "app/Http/ArticleController.php", src)
	for name, line := range map[string]int{
		"ArticleTransformer": 5, "Repo": 5, "Clock": 5, "PaymentGateway": 7, "StripeGateway": 7,
		"Mailer": 8, "ArticleFilter": 12, "Paginate": 12,
	} {
		if got[name] != line {
			t.Errorf("%s is a type use on line %d, got line %d (all: %v)", name, line, got[name], got)
		}
	}
	// A class named by a string is not read, and `self::class` names no class.
	for _, name := range []string{"User", "self", "SmtpMailer"} {
		if _, ok := got[name]; ok {
			t.Errorf("%s is no type use", name)
		}
	}
}

// TestCSharpRegistrationsAreTypeUses pins the types a .NET container
// registration names: both arguments of AddScoped<TService, TImpl>, the one of
// a factory form, AddHostedService<T> and AddDbContext<T>, and a constructor's
// parameter types, which is where the container injects.
func TestCSharpRegistrationsAreTypeUses(t *testing.T) {
	src := `class Startup {
  void Register(IServiceCollection services) {
    services.AddScoped<IOrderStore, SqlOrderStore>();
    services.AddSingleton<IClock>(sp => new SystemClock());
    services.AddTransient<Billing.IInvoicer, Billing.Invoicer>();
    services.AddHostedService<Sweeper>();
    builder.Services.AddDbContext<TodoDb>();
    var name = "IGhost, Ghost";
  }
}
class OrderHandler(IOrderStore store, IClock? clock, ILogger<OrderHandler> log) { }
`
	got := typeUses(t, "c_sharp", "src/Startup.cs", src)
	for name, line := range map[string]int{
		"SqlOrderStore": 3, "IClock": 11, "IInvoicer": 5, "Invoicer": 5, "Sweeper": 6, "TodoDb": 7,
		"IOrderStore": 11, "ILogger": 11, "OrderHandler": 11,
	} {
		if got[name] != line {
			t.Errorf("%s is a type use on line %d, got line %d (all: %v)", name, line, got[name], got)
		}
	}
	for _, name := range []string{"IGhost", "Ghost", "SystemClock"} {
		if _, ok := got[name]; ok {
			t.Errorf("%s is no type use", name)
		}
	}
}
