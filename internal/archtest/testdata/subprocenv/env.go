// Package subprocenv plants PATH values a repository could choose.
package subprocenv

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const toolBin = "/opt/tool/bin"

func setEnv(env []string, key, val string) []string {
	return append(env, key+"="+val)
}

func prependEnv(env []string, key, val string, sep rune) []string {
	return append(env, key+"="+val+string(sep)+os.Getenv(key))
}

func lastEnv(env []string, key string) string {
	for i := len(env) - 1; i >= 0; i-- {
		if v, ok := strings.CutPrefix(env[i], key+"="); ok {
			return v
		}
	}
	return ""
}

func planted(repo string, cmd *exec.Cmd) {
	venv := filepath.Join(repo, ".venv", "bin")
	cmd.Env = append(os.Environ(), "PATH="+venv)                                           // want
	cmd.Env = append(cmd.Env, "PATH="+venv+string(os.PathListSeparator)+os.Getenv("PATH")) // want
	cmd.Env = append(cmd.Env, "PATH=node_modules/.bin")                                    // want
	cmd.Env = setEnv(cmd.Env, "PATH", venv)                                                // want
	cmd.Env = prependEnv(cmd.Env, "PATH", repo+"/bin", filepath.ListSeparator)             // want
	_ = os.Setenv("PATH", venv+":"+os.Getenv("PATH"))                                      // want
}

func clean(cmd *exec.Cmd) {
	cmd.Env = append(os.Environ(), "PATH="+os.Getenv("PATH"))
	cmd.Env = append(cmd.Env, "PATH=/usr/bin:/bin")
	cmd.Env = append(cmd.Env, "PATH="+toolBin+string(os.PathListSeparator)+os.Getenv("PATH"))
	cmd.Env = setEnv(cmd.Env, "PATH", toolBin)
	cmd.Env = prependEnv(cmd.Env, "PATH", "/usr/local/bin", filepath.ListSeparator)
	cmd.Env = setEnv(cmd.Env, "GOFLAGS", "-mod=readonly")
	_ = lastEnv(cmd.Env, "PATH")
	_ = os.Setenv("PATH", os.Getenv("PATH"))
	_ = strings.HasPrefix(cmd.Env[0], "PATH=")
}
