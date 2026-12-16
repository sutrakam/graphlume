package registry

import "testing"

func TestKotlinExtensionReadsTheReceiverType(t *testing.T) {
	for _, tc := range []struct {
		sig, name, recv string
		self            bool
	}{
		{"fun <T : Any> ProcessedArgument<T, T>.pair(): ProcessedArgument<Pair<T, T>, T>", "pair", "ProcessedArgument", false},
		{"fun BaseCliktCommand<*>.argument( name: String = \"\",", "argument", "BaseCliktCommand", false},
		{"fun <T : TestCommand> T.parse(argv: String): T", "parse", "TestCommand", true},
		{"internal fun <T : CliktCommand> T.withEnv(vararg entries: Pair<String, String?>): T", "withEnv", "CliktCommand", true},
		{"fun <T : BaseCliktCommand<T>, CommandT : T> CommandT.subcommands( commands: Iterable<T>, ): CommandT = apply", "subcommands", "BaseCliktCommand", true},
		{"suspend fun SuspendingCliktCommand.test(", "test", "SuspendingCliktCommand", false},
		{"fun String?.orEmpty2(): String", "orEmpty2", "String", false},
		{"fun a.b.Foo.bar()", "bar", "Foo", false},
		{"inline fun <reified T : Any> BaseCliktCommand<*>.requireObject(): ReadOnlyProperty<Any?, T>", "requireObject", "BaseCliktCommand", false},
		{"fun <T> T.also(block: (T) -> Unit): T", "also", "", false},
		{"fun copy( validator: ArgValidator<AllT> = this.transformValidator,", "copy", "", false},
		{"fun parse(): CommandParseResult<T>", "parse", "", false},
		{"fun ((Int) -> Unit).run2()", "run2", "", false},
		{"fun <T : Any> NullableOption<T, T>.`default value`()", "default value", "NullableOption", false},
	} {
		recv, self := KotlinExtension(tc.sig, tc.name)
		if recv != tc.recv || self != tc.self {
			t.Errorf("KotlinExtension(%q) = %q, %v; want %q, %v", tc.sig, recv, self, tc.recv, tc.self)
		}
	}
}

func TestCSharpStatic(t *testing.T) {
	for _, tc := range []struct {
		sig, name         string
		static, extension bool
		this              string
	}{
		{"public static LambdaExpression Lambda(this MemberInfo member) => new[]", "Lambda", true, true, "MemberInfo"},
		{"public static Type GetElementType(Type type) => type.IsArray", "GetElementType", true, false, ""},
		{"internal static T Get<T>(this IServiceProvider p)", "Get", true, true, "IServiceProvider"},
		{"public static void ShouldThrowException<T>(this Action action, Action<T> a) where T : Exception", "ShouldThrowException", true, true, "Action"},
		{"public static void ShouldBeEmpty(this System.Collections.IEnumerable items)", "ShouldBeEmpty", true, true, "IEnumerable"},
		{"public static bool IsSet<TEnum>(this TEnum value, TEnum flag)", "IsSet", true, true, ""},
		{"public static int? Len(this string? s)", "Len", true, true, "string"},
		{"public Type GetElementType(Type type)", "GetElementType", false, false, ""},
		{"private static void Thisway(thisValue x)", "Thisway", true, false, ""},
		{"public static void Run()", "Run", true, false, ""},
		{"", "Run", false, false, ""},
	} {
		s, e, this := CSharpStatic(tc.sig, tc.name)
		if s != tc.static || e != tc.extension || this != tc.this {
			t.Errorf("CSharpStatic(%q) = %v, %v, %q; want %v, %v, %q", tc.sig, s, e, this, tc.static, tc.extension, tc.this)
		}
	}
}

func TestCSharpThisClosed(t *testing.T) {
	for _, tc := range []struct {
		sig, name string
		closed    bool
	}{
		{"public static void Add<TValue>(this List<ValueTransformerConfiguration> valueTransformers, Expression<Func<TValue, TValue>> transformer) =>", "Add", true},
		{"public static void Fill<T>(this Dictionary<string, T> d)", "Fill", true},
		{"public static IEnumerable<T> Each<T>(this IEnumerable<T> items)", "Each", false},
		{"public static void Put<TKey, TValue>(this IDictionary<TKey, TValue> d)", "Put", false},
		{"public static void Nest<T>(this IEnumerable<IList<T>> items)", "Nest", false},
		{"public static MemberInfo GetMember<T, TProperty>(this Expression<Func<T, TProperty>> expression) {", "GetMember", false},
		{"public static void Names(this IEnumerable<KeyValuePair<string, int>> items)", "Names", true},
		{"public static void ShouldThrowException<T>(this Action action, Action<T> a)", "ShouldThrowException", false},
		{"public static int? Len(this string? s)", "Len", false},
		{"public static Type GetElementType(Type type)", "GetElementType", false},
		{"", "Run", false},
	} {
		if got := CSharpThisClosed(tc.sig, tc.name); got != tc.closed {
			t.Errorf("CSharpThisClosed(%q) = %v, want %v", tc.sig, got, tc.closed)
		}
	}
}

func TestKotlinPlatformDecl(t *testing.T) {
	for _, tc := range []struct {
		sig            string
		expect, actual bool
	}{
		{"expect class Buffer() : BufferedSource, BufferedSink", true, false},
		{"actual override fun readUtf8() = readString(size, Charsets.UTF_8)", false, true},
		{"internal actual inline fun <T> Lock.withLock(action: () -> T): T", false, true},
		{"@JvmName(\"x\") actual fun f()", false, true},
		{"override fun readUtf8(): String", false, false},
		{"fun f(actual: Int)", false, false},
		{"fun expect(x: Int)", false, false},
	} {
		e, a := KotlinPlatformDecl(tc.sig)
		if e != tc.expect || a != tc.actual {
			t.Errorf("%q: got expect=%v actual=%v", tc.sig, e, a)
		}
	}
}
