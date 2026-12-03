package indexer

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
)

func TestToolchainDirHonoursOverride(t *testing.T) {
	dir := t.TempDir()
	t.Setenv(ToolchainDirEnv, dir)
	if got := ToolchainDir(SCIPTypeScript, "0.3.14"); got != filepath.Join(dir, "scip-typescript@0.3.14") {
		t.Fatalf("ToolchainDir = %q", got)
	}
}

func TestToolchainDirDefaultsUnderUserCache(t *testing.T) {
	t.Setenv(ToolchainDirEnv, "")
	cache, err := os.UserCacheDir()
	if err != nil {
		t.Skip("no user cache dir")
	}
	if got := ToolchainsDir(); got != filepath.Join(cache, "graphlume", "toolchains") {
		t.Fatalf("ToolchainsDir = %q", got)
	}
}

func TestMigrateLegacyMovesOnlyAPinnedBinary(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("exec bit")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv(ToolchainDirEnv, filepath.Join(t.TempDir(), "tc"))
	legacy := filepath.Join(home, ".graphlume", "bin")
	if err := os.MkdirAll(legacy, 0o750); err != nil {
		t.Fatal(err)
	}
	good := "#!/bin/sh\necho ok\n"
	_ = os.WriteFile(filepath.Join(legacy, "scip-clang"), []byte(good), 0o755)
	_ = os.WriteFile(filepath.Join(legacy, "other-tool"), []byte("x"), 0o755)
	pin := Pin{Indexer: SCIPClang, Version: "0.5.0", Binary: "scip-clang", Channel: ChannelStandaloneRelease, ReleaseSHA256: sha256Of(good)}

	moved, err := migrateLegacyBinary(pin)
	if err != nil || !moved {
		t.Fatalf("moved=%v err=%v", moved, err)
	}
	want := filepath.Join(ToolchainDir(SCIPClang, "0.5.0"), "bin", "scip-clang")
	if _, err := os.Stat(want); err != nil {
		t.Fatalf("not at %s: %v", want, err)
	}
	if _, err := os.Stat(filepath.Join(legacy, "other-tool")); err != nil {
		t.Fatal("an unpinned file was touched")
	}

	_ = os.WriteFile(filepath.Join(legacy, "scip-clang"), []byte("tampered"), 0o755)
	_ = os.RemoveAll(ToolchainDir(SCIPClang, "0.5.0"))
	moved, _ = migrateLegacyBinary(pin)
	if moved {
		t.Fatal("a binary whose digest is not the pin's was moved")
	}
}

func TestLookPathFindsPinnedToolchainBin(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("exec bit")
	}
	t.Setenv("PATH", t.TempDir())
	t.Setenv(ToolchainDirEnv, t.TempDir())
	ts, _ := PinFor(LangTypeScript)
	bin := filepath.Join(ToolchainDir(SCIPTypeScript, ts.Version), "bin")
	_ = os.MkdirAll(bin, 0o750)
	_ = os.WriteFile(filepath.Join(bin, "scip-typescript"), []byte("#!/bin/sh\n"), 0o755)
	got, err := ExecRunner{}.LookPath("scip-typescript")
	if err != nil || got != filepath.Join(bin, "scip-typescript") {
		t.Fatalf("LookPath = %q, %v", got, err)
	}
}

func TestStandaloneInstallUsesLegacyCopyWithoutDownload(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("exec bit")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", t.TempDir())
	t.Setenv(ToolchainDirEnv, filepath.Join(t.TempDir(), "tc"))
	good := "#!/bin/sh\necho scip-clang 0.5.0\n"
	legacy := filepath.Join(home, ".graphlume", "bin")
	_ = os.MkdirAll(legacy, 0o750)
	_ = os.WriteFile(filepath.Join(legacy, "scip-clang"), []byte(good), 0o755)
	pin := Pin{Indexer: SCIPClang, Language: LangCPP, Version: "0.5.0", Binary: "scip-clang",
		Channel: ChannelStandaloneRelease, ReleaseURL: "https://invalid.example/never", ReleaseSHA256: sha256Of(good)}
	p := &Provisioner{Runner: ExecRunner{}, Policy: config.ProvisionAuto, Audit: &MemoryAudit{}}
	inst, err := p.standaloneInstall(context.Background(), pin)
	if err != nil {
		t.Fatalf("standaloneInstall: %v", err)
	}
	if inst.Path != filepath.Join(ToolchainDir(SCIPClang, "0.5.0"), "bin", "scip-clang") {
		t.Fatalf("path = %q", inst.Path)
	}
}
