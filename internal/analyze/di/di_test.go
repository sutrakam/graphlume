package di

import "testing"

func hasEdge(r Result, kind, from, to string) bool {
	for _, e := range r.Edges {
		if e.Kind == kind && e.From == from && e.To == to && e.Confidence == Medium {
			return true
		}
	}
	return false
}

func hasMember(r Result, owner, name string) bool {
	for _, m := range r.Members {
		if m.Owner == owner && m.Name == name && m.Confidence == Medium {
			return true
		}
	}
	return false
}

func TestSpringInjects(t *testing.T) {
	src := `package a;
@Service
public class OrderService {
    @Autowired
    private PaymentGateway gateway;
    @Inject private Clock clock;
    private final Mailer mailer;
    public OrderService(Mailer mailer) {
        this.mailer = mailer;
    }
}
@Configuration
class Config {
    @Bean
    public Cache cache(Store store, Clock clock) {
        return new Cache(store);
    }
}
class Plain {
    private Helper helper;
    Plain(Helper h) { }
}
`
	r := Detect("A.java", []byte(src))
	for _, w := range [][2]string{{"OrderService", "PaymentGateway"}, {"OrderService", "Clock"}, {"OrderService", "Mailer"}, {"Cache", "Store"}, {"Cache", "Clock"}} {
		if !hasEdge(r, Injects, w[0], w[1]) {
			t.Errorf("missing INJECTS %s -> %s: %+v", w[0], w[1], r.Edges)
		}
	}
	if hasEdge(r, Injects, "Plain", "Helper") {
		t.Errorf("a non-bean class must not inject: %+v", r.Edges)
	}
}

func TestLombokGetterSynthesised(t *testing.T) {
	src := `@Data
@Builder
public class User {
    private String name;
    private final int id;
    private boolean active;
    private static int count;
}
@Value
class Point {
    int x;
}
class Mixed {
    @Getter @Setter private String tag;
    private String plain;
}
`
	r := Detect("User.java", []byte(src))
	for _, w := range [][2]string{{"User", "getName"}, {"User", "setName"}, {"User", "getId"}, {"User", "isActive"}, {"User", "builder"}, {"User.Builder", "build"}, {"Point", "getX"}, {"Mixed", "getTag"}, {"Mixed", "setTag"}} {
		if !hasMember(r, w[0], w[1]) {
			t.Errorf("missing member %s.%s: %+v", w[0], w[1], r.Members)
		}
	}
	for _, w := range [][2]string{{"User", "setId"}, {"User", "getCount"}, {"Point", "setX"}, {"Mixed", "getPlain"}} {
		if hasMember(r, w[0], w[1]) {
			t.Errorf("unexpected member %s.%s", w[0], w[1])
		}
	}
}

func TestSpringAOPAdvisedBy(t *testing.T) {
	src := `@Aspect
@Component
public class Audit {
    @Around("execution(* com.shop.OrderService.*(..))")
    public Object time(ProceedingJoinPoint p) { return null; }
    @Before("within(com.shop.Cart)")
    public void log() { }
    @Before("execution(* com.shop..*.*(..))")
    public void broad() { }
}
`
	r := Detect("Audit.java", []byte(src))
	if !hasEdge(r, AdvisedBy, "OrderService", "Audit.time") {
		t.Errorf("missing OrderService advised by Audit.time: %+v", r.Edges)
	}
	if !hasEdge(r, AdvisedBy, "Cart", "Audit.log") {
		t.Errorf("missing Cart advised by Audit.log: %+v", r.Edges)
	}
	for _, e := range r.Edges {
		if e.Kind == AdvisedBy && e.To == "Audit.broad" {
			t.Errorf("wildcard pointcut must be omitted: %+v", e)
		}
	}
}
