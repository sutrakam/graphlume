package cli

import (
	"strings"
	"testing"
)

// Each macOS and Linux package installs gl, the short name, as a link to
// graphlume, with completions under both names where the package ships them.
// Windows packages (Scoop, Chocolatey, WinGet) do not: PowerShell's own gl
// alias would win over it.
func TestPackagesLinkGL(t *testing.T) {
	parallelTest(t)
	for file, wants := range map[string][]string{
		"packaging/homebrew/graphlume.rb": {
			`conflicts_with "gitless", because: "both install a gl command"`,
			`bin.install_symlink "graphlume" => "gl"`,
			`generate_completions_from_executable(bin/"gl", "completion", base_name: "gl", shell_parameter_format: :cobra)`,
		},
		"scripts/release/render-homebrew-formula.sh": {
			`conflicts_with "gitless", because: "both install a gl command"`,
			`bin.install_symlink "graphlume" => "gl"`,
			`generate_completions_from_executable(bin/"gl", "completion", base_name: "gl", shell_parameter_format: :cobra)`,
		},
		"packaging/aur/PKGBUILD.in": {
			`ln -s graphlume "${pkgdir}/usr/bin/gl"`,
			`"${pkgdir}/usr/bin/gl" completion bash`,
		},
		"packaging/nfpm/nfpm.yaml":             {"dst: /usr/bin/gl\n    type: symlink"},
		"flake.nix":                            {"ln -s graphlume $out/bin/gl"},
		"packaging/npm/graphlume/package.json": {`"gl": "bin/graphlume.js"`},
	} {
		b := repoFile(t, file)
		for _, want := range wants {
			if !strings.Contains(b, want) {
				t.Errorf("%s lacks %q", file, want)
			}
		}
	}
	for _, file := range []string{"packaging/scoop/graphlume.json", "packaging/choco/graphlume.nuspec.in"} {
		if strings.Contains(repoFile(t, file), `"gl"`) {
			t.Errorf("%s installs gl; Windows gets it only through install.ps1 -ShortName", file)
		}
	}
}

// install.ps1 adds gl.exe only when asked (-ShortName), keeps it current on
// every later install once added, never overwrites a gl.exe it did not write,
// says how PowerShell's own gl alias hides it, and -Uninstall removes it.
func TestInstallPs1ShortNameOptIn(t *testing.T) {
	parallelTest(t)
	ps := repoFile(t, "install.ps1")
	for _, want := range []string{
		"[switch]$ShortName",
		`$glMarker = Join-Path $Dir "gl.exe.graphlume"`,
		"if ($ShortName -or (Test-Path $glMarker))",
		"Copy-Item -Path $dest -Destination $gl -Force",
		"Remove-Item Alias:gl -Force",
		"skipping gl.exe:",
	} {
		if !strings.Contains(ps, want) {
			t.Errorf("install.ps1 lacks %q", want)
		}
	}
	un := ps[strings.Index(ps, "if ($Uninstall) {"):]
	un = un[:strings.Index(un, "\n}\n")]
	if !strings.Contains(un, "Test-Path $glMarker") || !strings.Contains(un, `Remove-Item -Force $gl, $glMarker`) {
		t.Errorf("-Uninstall does not remove the gl.exe it wrote:\n%s", un)
	}
}

// Packages install the archive's man pages under man1, where gl.1's
// `.so man1/graphlume.1` resolves, so `man gl` opens the graphlume page.
func TestPackagesInstallManPages(t *testing.T) {
	parallelTest(t)
	for file, want := range map[string]string{
		"packaging/homebrew/graphlume.rb":            `man1.install Dir["man/*.1"]`,
		"scripts/release/render-homebrew-formula.sh": `man1.install Dir["man/*.1"]`,
		"packaging/aur/PKGBUILD.in":                  `install -Dm644 -t "${pkgdir}/usr/share/man/man1" man/*.1`,
		"packaging/nfpm/nfpm.yaml":                   "src: ${GRAPHLUME_DIR}/man/*.1\n    dst: /usr/share/man/man1/",
		"flake.nix":                                  "install -Dm644 -t $out/share/man/man1 man/*.1",
	} {
		if !strings.Contains(repoFile(t, file), want) {
			t.Errorf("%s lacks %q", file, want)
		}
	}
}
