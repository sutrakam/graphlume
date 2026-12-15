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
