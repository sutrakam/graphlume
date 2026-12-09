# Pester 5 tests for install.ps1, run by TestInstallPS1 in internal/cli
# (go test ./internal/cli -run TestInstallPS1). The Go test serves a release
# (the releases/latest redirect, a zip holding a stand-in graphlume.exe, a
# toolchain pack, SHA256SUMS and no sigstore bundle) and passes:
#   GRAPHLUME_INSTALL_HOST  the local server, which install.ps1 uses in place of github.com
#   GL_INSTALL_PS1          the path of install.ps1
#   GL_RELEASE_TAG          the tag the release carries
# They install onto Windows: the exe-in-use rename and the user PATH are
# Windows behaviour, so the cases are skipped elsewhere. ASCII only, as
# install.ps1 is.

BeforeDiscovery {
    $script:onWindows = ($env:OS -eq 'Windows_NT')
}

Describe "install.ps1" -Skip:(-not $script:onWindows) {
    BeforeAll {
        $script:installer = $env:GL_INSTALL_PS1
        $script:tag = $env:GL_RELEASE_TAG
        $script:root = Join-Path ([IO.Path]::GetTempPath()) ("gl-pester-" + [guid]::NewGuid().ToString())
        New-Item -ItemType Directory -Path $script:root -Force | Out-Null
        $script:savedEnv = @{}
        foreach ($n in 'USERPROFILE', 'PROCESSOR_ARCHITECTURE', 'PROCESSOR_ARCHITEW6432', 'GRAPHLUME_STANDIN_LOG', 'GRAPHLUME_REQUIRE_PROVENANCE', 'Path') {
            $script:savedEnv[$n] = [Environment]::GetEnvironmentVariable($n, 'Process')
        }
        $script:savedUserPath = [Environment]::GetEnvironmentVariable('Path', 'User')
        $env:USERPROFILE = Join-Path $script:root 'home'
        New-Item -ItemType Directory -Path $env:USERPROFILE -Force | Out-Null
        # The fake release has the amd64 build only.
        $env:PROCESSOR_ARCHITECTURE = 'AMD64'
        $env:PROCESSOR_ARCHITEW6432 = $null
        $env:GRAPHLUME_REQUIRE_PROVENANCE = $null
        $script:log = Join-Path $script:root 'standin.log'
        $env:GRAPHLUME_STANDIN_LOG = $script:log

        # Install-Graphlume <dir> [args]: runs install.ps1 in this session and
        # returns everything it wrote, warnings included.
        function Install-Graphlume {
            param([string]$Dir, [string[]]$Extra = @())
            $all = & $script:installer -Dir $Dir @Extra *>&1 | Out-String
            return $all
        }
        function New-Dir([string]$name) {
            $d = Join-Path $script:root $name
            New-Item -ItemType Directory -Path $d -Force | Out-Null
            return $d
        }
    }

    BeforeEach {
        Remove-Item -Force $script:log -ErrorAction SilentlyContinue
    }

    AfterAll {
        foreach ($k in $script:savedEnv.Keys) {
            [Environment]::SetEnvironmentVariable($k, $script:savedEnv[$k], 'Process')
        }
        [Environment]::SetEnvironmentVariable('Path', $script:savedUserPath, 'User')
        Get-Process -Name graphlume -ErrorAction SilentlyContinue |
            Where-Object { $_.Path -like "$($script:root)*" } | Stop-Process -Force -ErrorAction SilentlyContinue
        Remove-Item -Recurse -Force $script:root -ErrorAction SilentlyContinue
    }

    It "latest via redirect" {
        # No -Version: the tag comes from the Location header of releases/latest.
        # The test server has no API route, so asking the API would fail.
        $d = New-Dir 'latest'
        $out = Install-Graphlume $d
        $out | Should -Match ([regex]::Escape("($($script:tag))"))
        Test-Path (Join-Path $d 'graphlume.exe') | Should -BeTrue
    }

    It "missing bundle warns" {
        # A stand-in cosign on PATH makes the installer ask for the sigstore
        # bundle, which the release does not have.
        $stub = New-Dir 'cosign-stub'
        Set-Content -Path (Join-Path $stub 'cosign.cmd') -Value '@exit /b 1' -Encoding ASCII
        $env:Path = "$stub;$env:Path"
        $d = New-Dir 'nobundle'
        $out = Install-Graphlume $d @('-Version', $script:tag)
        $out | Should -Match 'has no SHA256SUMS.sigstore.json'
        $out | Should -Match 'checksum only'
        Test-Path (Join-Path $d 'graphlume.exe') | Should -BeTrue
    }

    It "path set for session" {
        $d = New-Dir 'pathset'
        $null = Install-Graphlume $d @('-Version', $script:tag)
        ($env:Path -split ';') | Should -Contain $d
    }

    It "upgrade while serve runs" {
        $d = New-Dir 'upgrade'
        $null = Install-Graphlume $d @('-Version', $script:tag)
        $exe = Join-Path $d 'graphlume.exe'
        $running = Start-Process -FilePath $exe -ArgumentList 'hold' -PassThru -WindowStyle Hidden
        try {
            Start-Sleep -Milliseconds 500
            { Install-Graphlume $d @('-Version', $script:tag) } | Should -Not -Throw
            $running.HasExited | Should -BeFalse
            Test-Path $exe | Should -BeTrue
            # The old image is moved aside, not deleted, while it is in use.
            Test-Path "$exe.old" | Should -BeTrue
        } finally {
            Stop-Process -Id $running.Id -Force -ErrorAction SilentlyContinue
            $running.WaitForExit(5000) | Out-Null
        }
        # The next run sweeps the leftover, and only that: -Dir may be a shared
        # directory holding other programs' *.old files.
        $other = Join-Path $d 'notes.old'
        Set-Content -Path $other -Value 'not ours'
        $null = Install-Graphlume $d @('-Version', $script:tag)
        Test-Path "$exe.old" | Should -BeFalse
        Test-Path $other | Should -BeTrue
    }

    It "full installs pack" {
        $d = New-Dir 'full'
        $null = Install-Graphlume $d @('-Version', $script:tag, '-Full')
        $lines = Get-Content $script:log
        ($lines | Where-Object { $_ -match '^indexers install --from .*graphlume-toolchains_.*_windows_amd64\.tar\.gz --yes$' }) |
            Should -Not -BeNullOrEmpty
    }

    It "full refuses a platform with no pack" {
        $env:PROCESSOR_ARCHITECTURE = 'x86'
        try {
            $d = New-Dir 'fullx86'
            { Install-Graphlume $d @('-Version', $script:tag, '-Full') } | Should -Throw '*no toolchain pack*'
            Test-Path (Join-Path $d 'graphlume.exe') | Should -BeFalse
        } finally {
            $env:PROCESSOR_ARCHITECTURE = 'AMD64'
        }
    }

    It "uninstall removes binary and hooks" {
        $d = New-Dir 'uninstall'
        $null = Install-Graphlume $d @('-Version', $script:tag)
        $data = Join-Path $env:USERPROFILE '.graphlume'
        New-Item -ItemType Directory -Path $data -Force | Out-Null
        Remove-Item -Force $script:log -ErrorAction SilentlyContinue
        $null = Install-Graphlume $d @('-Uninstall')
        Test-Path (Join-Path $d 'graphlume.exe') | Should -BeFalse
        (Get-Content $script:log) | Should -Contain 'hooks remove --all'
        ([Environment]::GetEnvironmentVariable('Path', 'User') -split ';') | Should -Not -Contain $d
        # Indexes and settings stay unless -Purge is given.
        Test-Path $data | Should -BeTrue
        $null = Install-Graphlume $d @('-Uninstall', '-Purge')
        Test-Path $data | Should -BeFalse
    }
}
