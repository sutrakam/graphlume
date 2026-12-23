# GraphLume installer for Windows.
#
# Checksum verification is mandatory and has no bypass flag, matching
# install.sh. Invoke-WebRequest marks downloads with the Mark-of-the-Web, so
# the archive is unblocked after verification, not before.
[CmdletBinding()]
param(
    [string]$Dir = "$env:LOCALAPPDATA\Programs\graphlume",
    [string]$Version = "latest",
    [switch]$RequireProvenance,
    # -Full also installs the offline toolchain pack for this machine, as
    # install.sh --full does. Windows packs exist for amd64 and arm64 only.
    [switch]$Full,
    [switch]$Uninstall,
    [switch]$Purge,
    # -ShortName also installs gl.exe, the short name for graphlume, as a copy
    # beside it. Not by default: PowerShell's built-in gl alias (Get-Location)
    # runs before any gl.exe, so gl works there only once that alias is removed.
    [switch]$ShortName
)

$ErrorActionPreference = "Stop"
# Windows PowerShell 5.1 redraws a progress bar for every block it reads,
# which makes Invoke-WebRequest many times slower; and on an older .NET it
# offers only TLS 1.0, which github.com refuses.
$ProgressPreference = "SilentlyContinue"
[Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12
$repo = "sutrakam/graphlume"
# Where releases are fetched from. GRAPHLUME_INSTALL_HOST exists so the
# installer's own tests can point it at a local release server; the checksum
# and provenance checks below are unchanged by it. It accepts a loopback
# address only: SHA256SUMS comes from the same host as the archive, so a
# remote override would be trusted on its own say-so.
$gitHost = "https://github.com"
if ($env:GRAPHLUME_INSTALL_HOST) {
    $override = $null
    if (-not [Uri]::TryCreate($env:GRAPHLUME_INSTALL_HOST.TrimEnd('/'), [UriKind]::Absolute, [ref]$override) -or -not $override.IsLoopback) {
        throw "GRAPHLUME_INSTALL_HOST must be a loopback address (it is for the installer's own tests); unset it to install from github.com"
    }
    $gitHost = $env:GRAPHLUME_INSTALL_HOST.TrimEnd('/')
}

# Get-Release <url> <file>: up to four attempts, so one dropped connection does
# not end the install. Invoke-WebRequest in Windows PowerShell 5.1 cannot
# resume, so each attempt starts the file again; an HTTP 404 (no such tag or
# asset) is not retried. With -AllowMissing a 404 returns $false instead of
# throwing, for optional assets such as the sigstore bundle. Whatever arrives
# is checked against SHA256SUMS.
function Get-Release([string]$Url, [string]$OutFile, [switch]$AllowMissing) {
    for ($attempt = 1; ; $attempt++) {
        try {
            Invoke-WebRequest -UseBasicParsing -Uri $Url -OutFile $OutFile
            return $true
        } catch {
            $status = $null
            if ($_.Exception.Response) { $status = [int]$_.Exception.Response.StatusCode }
            if ($status -eq 404 -and $AllowMissing) { return $false }
            if ($status -eq 404 -or $attempt -ge 4) {
                throw "could not download ${Url}: $($_.Exception.Message)"
            }
            Write-Host "download of $(Split-Path -Leaf $Url) failed (attempt $attempt of 4); retrying"
            Remove-Item -Force $OutFile -ErrorAction SilentlyContinue
            Start-Sleep -Seconds ($attempt + 1)
        }
    }
}

# Test-GhVersion <gh path>: gh 2.67 or later. CVE-2025-25204 affects
# attestation verification in 2.49.0 up to 2.67.0.
function Test-GhVersion([string]$Gh) {
    $ErrorActionPreference = "Continue"
    $line = (& $Gh --version 2>$null | Select-Object -First 1)
    if ($line -match '^gh version (\d+)\.(\d+)') {
        $maj = [int]$Matches[1]; $min = [int]$Matches[2]
        return ($maj -gt 2) -or ($maj -eq 2 -and $min -ge 67)
    }
    return $false
}

# -Uninstall undoes this installer and nothing else: the Git hooks GraphLume
# wrote (asked of the binary itself, before it is removed), the binary, and
# the install directory's entry in the user PATH. ~/.graphlume holds indexes
# and settings, so it stays unless -Purge is given.
# gl.exe is GraphLume's only when this marker, written with it, sits beside it.
$gl = Join-Path $Dir "gl.exe"
$glMarker = Join-Path $Dir "gl.exe.graphlume"

if ($Purge -and -not $Uninstall) { throw "-Purge only goes with -Uninstall" }
if ($Uninstall) {
    $exe = Join-Path $Dir "graphlume.exe"
    if (Test-Path $exe) {
        & $exe hooks remove --all
        if ($LASTEXITCODE -ne 0) {
            Write-Warning "could not remove the Git hooks with graphlume hooks remove --all; in each repository, run: graphlume hooks uninstall"
        }
        Remove-Item -Force $exe
        Write-Host "removed $exe"
    } else {
        Write-Host "no graphlume.exe in $Dir; nothing to remove there (use -Dir if it is elsewhere)"
    }
    Remove-Item -Force (Join-Path $Dir "graphlume.exe.old") -ErrorAction SilentlyContinue
    if (Test-Path $glMarker) {
        Remove-Item -Force $gl, $glMarker -ErrorAction SilentlyContinue
        Write-Host "removed $gl"
    }
    $userPath = [Environment]::GetEnvironmentVariable("Path", "User")
    if ($userPath) {
        $kept = @($userPath -split ';' | Where-Object { $_ -and $_ -ne $Dir })
        [Environment]::SetEnvironmentVariable("Path", ($kept -join ';'), "User")
        Write-Host "removed $Dir from your user PATH"
    }
    $userHome = if ($env:USERPROFILE) { $env:USERPROFILE } else { $HOME }
    $data = Join-Path $userHome ".graphlume"
    if ($Purge) {
        Remove-Item -Recurse -Force $data -ErrorAction SilentlyContinue
        Write-Host "removed $data"
    } elseif (Test-Path $data) {
        Write-Host "kept $data (indexes and settings); -Purge deletes it"
    }
    return
}

if ($Version -eq "latest") {
    # GitHub answers releases/latest with a redirect whose Location names the
    # tag (.../releases/tag/v1.2.3). Reading that header avoids the API, which
    # rate-limits unauthenticated callers. Automatic redirects are off so the
    # Location header is still there to read.
    $req = [System.Net.HttpWebRequest]::Create("$gitHost/$repo/releases/latest")
    $req.AllowAutoRedirect = $false
    $req.UserAgent = "graphlume-installer"
    try {
        $resp = $req.GetResponse()
    } catch [System.Net.WebException] {
        if (-not $_.Exception.Response) { throw }
        $resp = $_.Exception.Response
    }
    $loc = $resp.Headers["Location"]
    $resp.Close()
    $Version = $null
    if ($loc) { $Version = ($loc.TrimEnd('/') -split '/')[-1] }
}
if (-not $Version) { throw "could not resolve the latest release tag" }

# The machine's processor, not this PowerShell's: an x64 PowerShell running
# under emulation on Windows on Arm reports AMD64 in PROCESSOR_ARCHITECTURE
# and the real ARM64 in PROCESSOR_ARCHITEW6432.
$cpu = $env:PROCESSOR_ARCHITECTURE
if ($env:PROCESSOR_ARCHITEW6432) { $cpu = $env:PROCESSOR_ARCHITEW6432 }
switch ($cpu) {
    "AMD64" { $arch = "amd64" }
    "ARM64" { $arch = "arm64" }
    "x86" { $arch = "386" }
    default { throw "GraphLume publishes Windows builds for AMD64, ARM64 and x86; this machine is $cpu" }
}
# Refused before anything is downloaded: there is no toolchain pack for x86.
if ($Full -and $arch -eq "386") {
    throw "there is no toolchain pack for Windows x86; run this installer without -Full. graphlume init then sets up the indexers this machine can run."
}

$base = "$gitHost/$repo/releases/download/$Version"
$tmp = Join-Path $env:TEMP ("graphlume-" + [guid]::NewGuid().ToString())
New-Item -ItemType Directory -Path $tmp -Force | Out-Null

try {
    Get-Release "$base/SHA256SUMS" (Join-Path $tmp "SHA256SUMS")
    $archive = "graphlume_${Version}_windows_${arch}.zip"
    # Releases before v1.1.0 have no ARM64 build; Windows on Arm runs the
    # AMD64 one under emulation.
    if ($arch -eq "arm64" -and -not (Select-String -Quiet -SimpleMatch -Path (Join-Path $tmp "SHA256SUMS") -Pattern $archive)) {
        Write-Host "$Version has no Windows ARM64 build; installing the AMD64 one, which Windows on Arm runs under emulation"
        $arch = "amd64"
        $archive = "graphlume_${Version}_windows_${arch}.zip"
    }
    Write-Host "downloading $archive ($Version)"
    Get-Release "$base/$archive" (Join-Path $tmp $archive)

    # The toolchain pack, named as build-release.yml names it. It is fetched
    # and checked here, with the archive, and installed once the binary is in
    # place.
    $pack = $null
    $packFile = $null
    if ($Full) {
        $pack = "graphlume-toolchains_${Version}_windows_${arch}.tar.gz"
        if (-not (Select-String -Quiet -SimpleMatch -Path (Join-Path $tmp "SHA256SUMS") -Pattern $pack)) {
            throw "${Version} publishes no toolchain pack for windows/${arch} (${pack}); run this installer without -Full"
        }
        Write-Host "downloading $pack (the offline toolchain pack)"
        $packFile = Join-Path $tmp $pack
        Get-Release "$base/$pack" $packFile
    }

    Write-Host "verifying checksum"
    $actual = (Get-FileHash -Algorithm SHA256 -Path (Join-Path $tmp $archive)).Hash.ToLower()
    # The name must match the whole second field ("<hash>  <name>", or
    # "<hash> *<name>"): a substring match would take the hash of any other
    # asset whose name contains this one.
    $expected = $null
    foreach ($line in Get-Content (Join-Path $tmp "SHA256SUMS")) {
        $fields = $line.Trim() -split '\s+', 2
        if ($fields.Count -eq 2 -and $fields[1].TrimStart('*') -eq $archive) {
            $expected = $fields[0].ToLower()
            break
        }
    }
    if (-not $expected) { throw "$archive is absent from SHA256SUMS" }
    if ($actual -ne $expected) {
        throw "checksum mismatch for ${archive}: expected $expected, actual $actual"
    }
    if ($pack) {
        $packActual = (Get-FileHash -Algorithm SHA256 -Path $packFile).Hash.ToLower()
        $packExpected = $null
        foreach ($line in Get-Content (Join-Path $tmp "SHA256SUMS")) {
            $fields = $line.Trim() -split '\s+', 2
            if ($fields.Count -eq 2 -and $fields[1].TrimStart('*') -eq $pack) {
                $packExpected = $fields[0].ToLower()
                break
            }
        }
        if (-not $packExpected) { throw "$pack is absent from SHA256SUMS" }
        if ($packActual -ne $packExpected) {
            throw "checksum mismatch for ${pack}: expected $packExpected, actual $packActual"
        }
    }

    # Provenance: verify what this machine can, and say what it could not.
    # A verification that FAILS always stops the install.
    if ($env:GRAPHLUME_REQUIRE_PROVENANCE -eq "1") { $RequireProvenance = $true }
    $identity = "https://github.com/$repo/.github/workflows/release.yml@refs/tags/$Version"
    $issuer = "https://token.actions.githubusercontent.com"
    $provenance = $null
    $cosign = Get-Command cosign -ErrorAction SilentlyContinue
    $gh = Get-Command gh -ErrorAction SilentlyContinue
    if ($cosign) {
        $bundle = Join-Path $tmp "SHA256SUMS.sigstore.json"
        # A release with no bundle is checked by gh below, or by the checksum
        # alone, as install.sh does.
        if (-not (Get-Release "$base/SHA256SUMS.sigstore.json" $bundle -AllowMissing)) {
            Write-Warning "$Version has no SHA256SUMS.sigstore.json; the signature on SHA256SUMS is not checked; checksum only"
        } else {
            Write-Host "verifying the signature on SHA256SUMS (cosign)"
            $ErrorActionPreference = "Continue"
            & $cosign.Source verify-blob --bundle $bundle --certificate-identity $identity --certificate-oidc-issuer $issuer (Join-Path $tmp "SHA256SUMS")
            $rc = $LASTEXITCODE
            $ErrorActionPreference = "Stop"
            if ($rc -ne 0) { throw "the signature on SHA256SUMS does not verify; do not use this download" }
            $provenance = "signature on SHA256SUMS verified with cosign ($identity)"
        }
    }
    if (-not $provenance -and $gh -and (Test-GhVersion $gh.Source)) {
        $ErrorActionPreference = "Continue"
        & $gh.Source auth status *> $null
        $signedIn = ($LASTEXITCODE -eq 0)
        if ($signedIn) {
            Write-Host "verifying the build provenance (gh attestation verify)"
            # Archives are attested by build-release.yml; releases before it was
            # split out were attested by release.yml.
            foreach ($signer in @("build-release.yml", "release.yml")) {
                & $gh.Source attestation verify (Join-Path $tmp $archive) -R $repo --signer-workflow "$repo/.github/workflows/$signer" --source-ref "refs/tags/$Version" --deny-self-hosted-runners
                $rc = $LASTEXITCODE
                if ($rc -eq 0) { break }
            }
        }
        $ErrorActionPreference = "Stop"
        if ($signedIn) {
            if ($rc -ne 0) { throw "the build provenance of $archive does not verify; do not use this download" }
            $provenance = "build provenance verified with gh attestation verify"
        }
    }
    if ($provenance) {
        Write-Host $provenance
    } elseif ($RequireProvenance) {
        throw "provenance not checked: install cosign, or gh 2.67 or later signed in (gh auth login), or drop -RequireProvenance"
    } else {
        Write-Warning "provenance not checked (install cosign, or gh 2.67 or later signed in, to check it); checksum OK"
    }

    Unblock-File -Path (Join-Path $tmp $archive)
    Expand-Archive -Path (Join-Path $tmp $archive) -DestinationPath $tmp -Force

    # The release workflow zips graphlume.exe, LICENSE, NOTICE and README.md
    # at the ROOT of the archive (.github/workflows/release.yml), so after
    # Expand-Archive the binary is directly under $tmp, not in a
    # graphlume_<tag>_windows_<arch>\ subdirectory, which no release has ever
    # contained; looking there fails at Copy-Item on every install.
    # TestInstallersMatchTheReleaseWorkflow keeps the two in step.
    New-Item -ItemType Directory -Path $Dir -Force | Out-Null
    $src = Join-Path $tmp "graphlume.exe"
    if (-not (Test-Path $src)) {
        throw "graphlume.exe is not at the root of $archive"
    }
    # An upgrade while `graphlume serve` or `watch` runs: Windows will not let
    # a running exe be overwritten, but it lets it be renamed. Move the old one
    # aside, copy the new one in, and remove that graphlume.exe.old on the
    # next run, once the process that held it has exited. Nothing else in
    # -Dir is touched: it may be a directory shared with other programs.
    $dest = Join-Path $Dir "graphlume.exe"
    $aside = "$dest.old"
    Remove-Item -Force $aside -ErrorAction SilentlyContinue
    if (Test-Path $dest) {
        Move-Item -Path $dest -Destination $aside -Force
    }
    try {
        Copy-Item -Path $src -Destination $dest -Force
    } catch {
        # Put the previous binary back so a failed copy leaves a working install.
        if ((Test-Path $aside) -and -not (Test-Path $dest)) {
            Move-Item -Path $aside -Destination $dest -Force
        }
        throw
    }
    Remove-Item -Path $aside -Force -ErrorAction SilentlyContinue

    Write-Host "installed $Dir\graphlume.exe"
    & (Join-Path $Dir "graphlume.exe") version

    # gl.exe, once asked for, is refreshed on every install so it never runs
    # an older version than graphlume.exe.
    if ($ShortName -or (Test-Path $glMarker)) {
        if ((Test-Path $gl) -and -not (Test-Path $glMarker)) {
            Write-Host "skipping gl.exe: $gl already exists and is not GraphLume's; use graphlume"
        } else {
            Copy-Item -Path $dest -Destination $gl -Force
            Set-Content -Path $glMarker -Value "written by the GraphLume installer"
            Write-Host "installed $gl (the short name for graphlume)"
            if (Get-Alias gl -ErrorAction SilentlyContinue) {
                Write-Host "note: in PowerShell, gl is the Get-Location alias and runs instead of gl.exe."
                Write-Host "      To use gl here, add this line to your profile (`$PROFILE):"
                Write-Host "        Remove-Item Alias:gl -Force"
            }
        }
    }

    # -Full: the binary installs the pack itself, checking every file against
    # the pins compiled into it, into its toolchain cache for this user. --yes
    # because asking for -Full was the consent. It runs in the download folder,
    # so no project's settings apply.
    if ($pack) {
        Write-Host "installing the offline toolchain pack ($pack)"
        Push-Location $tmp
        try {
            & (Join-Path $Dir "graphlume.exe") indexers install --from $packFile --yes
            $packRc = $LASTEXITCODE
        } finally {
            Pop-Location
        }
        if ($packRc -ne 0) {
            throw "graphlume is installed, but the toolchain pack was not. Run this installer with -Full again, or run graphlume init to install indexers one by one."
        }
    }

    $userPath = [Environment]::GetEnvironmentVariable("Path", "User")
    if (($userPath -split ';') -notcontains $Dir) {
        $newPath = if ($userPath) { "$userPath;$Dir" } else { $Dir }
        [Environment]::SetEnvironmentVariable("Path", $newPath, "User")
        # ASCII only, here and everywhere in this file. Windows PowerShell 5.1 reads
        # a script with no byte-order mark as the ANSI code page, where the bytes
        # of a UTF-8 dash include 0x94, a closing smart quote, which PowerShell
        # accepts as a string delimiter: the string ends early and the script
        # does not parse.
        Write-Host "added $Dir to your user PATH. Open a new terminal to pick it up."
    }
    # This session keeps its own copy of PATH, which the user PATH write does not
    # change, so add the directory here too: graphlume works in this window now.
    if (($env:Path -split ';') -notcontains $Dir) {
        $env:Path = "$env:Path;$Dir"
    }

    Write-Host ""
    Write-Host "Next: cd into a project and run"
    Write-Host "  graphlume init --all   # index it and connect your coding agents"
}
finally {
    Remove-Item -Recurse -Force $tmp -ErrorAction SilentlyContinue
}
