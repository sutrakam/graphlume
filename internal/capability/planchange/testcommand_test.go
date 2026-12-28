package planchange

import "testing"

func TestGoTestCommand(t *testing.T) {
	const jsNote = " (1 of them are not Go; graphlume tests gives the command for those)"
	for _, c := range []struct {
		name          string
		files         []string
		command, note string
	}{
		{"packages, once each", []string{"a/x_test.go", "a/y_test.go", "b/z_test.go"}, "go test -v ./a ./b", ""},
		{"root package", []string{"x_test.go"}, "go test -v .", ""},
		{"another language", []string{"web/cart.test.ts"}, "", jsNote},
		{"mixed", []string{"a/x_test.go", "web/cart.test.ts"}, "go test -v ./a", jsNote},
		{"name a shell reads", []string{"a b/x_test.go"}, "go test -v './a b'", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			command, note := goTestCommand(c.files)
			if command != c.command || note != c.note {
				t.Errorf("got %q, %q; want %q, %q", command, note, c.command, c.note)
			}
		})
	}
}
