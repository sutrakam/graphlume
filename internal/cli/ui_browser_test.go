package cli

import (
	"errors"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/procreg"
)

// The URL reaches the launcher as one argument, never through a shell: on
// Windows `cmd /c start` would cut it at the first &.
func TestOpenInBrowserHandsTheURLToTheLauncherAsOneArgument(t *testing.T) {
	var started [][]string
	was := startBrowser
	startBrowser = func(c *exec.Cmd) error {
		started = append(started, append([]string(nil), c.Args...))
		return nil
	}
	t.Cleanup(func() { startBrowser = was })

	const u = "http://127.0.0.1:7777/p/a%20b/#/s/x?path=a&line=2"
	openInBrowser(u)
	want := map[string][]string{
		"darwin":  {"open", u},
		"windows": {"rundll32", "url.dll,FileProtocolHandler", u},
	}[runtime.GOOS]
	if want == nil {
		want = []string{"xdg-open", u}
	}
	if len(started) != 1 || !slices.Equal(started[0], want) {
		t.Fatalf("started %v; want %v", started, want)
	}
	openInBrowser("")
	if len(started) != 1 {
		t.Errorf("an empty URL started %v", started[1:])
	}
}

func TestPortInUseGuidanceNamesTheHolderAndAnotherPort(t *testing.T) {
	t.Setenv("GRAPHLUME_CONFIG_HOME", t.TempDir())
	done, err := procreg.Register(procreg.Entry{Command: "ui", Project: "/work/pay", Addr: "127.0.0.1:7777", Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	defer done()

	msg := portInUseGuidance("127.0.0.1:7777", 7777, errors.New("address already in use"))
	pid := strconv.Itoa(os.Getpid())
	for _, want := range []string{
		"port 7777 is already in use (127.0.0.1:7777: address already in use)",
		"Running:   graphlume ui (PID " + pid + " · /work/pay)",
		"Stop it:   kill " + pid,
		"New port:  graphlume ui --port 8888",
		"List all:  graphlume ps",
	} {
		if !strings.Contains(msg, want) {
			t.Errorf("guidance lacks %q:\n%s", want, msg)
		}
	}
	alt := portInUseGuidance("127.0.0.1:8888", 8888, errors.New("in use"))
	if !strings.Contains(alt, "graphlume ui --port 8889") || strings.Contains(alt, "Running:") {
		t.Errorf("on 8888, with nothing recorded there, offer 8889 and name no holder:\n%s", alt)
	}
}
