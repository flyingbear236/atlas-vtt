<#
.SYNOPSIS
Runs the combat, campaign access and concurrent campaign load profiles.
Use -SoloDice to run the single-browser manual roll profile by itself.
.DESCRIPTION
Runs on this machine with Go, Chromium (ATLAS_CHROME) and libvips. Logs stay
under .tmp/atlas-load. On success, the JSON reports and a run manifest
are copied to testdata/load-results/<UTC time>-<commit> for Git.
Commit the report directory to retain a run. Compare the same scenario
version and workload on the same machine and toolchain. worktreeDirty
indicates that the commit alone does not identify the measured checkout.
#>
[CmdletBinding()]
param([switch]$SoloDice)

$ErrorActionPreference = 'Stop'
$repo = Split-Path -Parent $PSScriptRoot
$profiles = @(
    @{ Test = 'TestProfileCombat'; Variable = 'ATLAS_COMBAT_PROFILE'; Name = 'combat' }
    @{ Test = 'TestProfileCampaignAccess'; Variable = 'ATLAS_ACCESS_PROFILE'; Name = 'campaign-access' }
    @{ Test = 'TestProfileConcurrentCampaigns'; Variable = 'ATLAS_CAMPAIGNS_PROFILE'; Name = 'concurrent-campaigns' }
)
if ($SoloDice) {
    $profiles = @(@{ Test = 'TestProfileSoloDice'; Variable = 'ATLAS_SOLO_DICE_PROFILE'; Name = 'solo-dice' })
}
$previous = @{ ATLAS_CHROME = $env:ATLAS_CHROME }
foreach ($profile in $profiles) {
    $previous[$profile.Variable] = [Environment]::GetEnvironmentVariable($profile.Variable)
}

Push-Location -LiteralPath $repo
try {
    $revision = git rev-parse HEAD
    if ($LASTEXITCODE -ne 0) { throw 'Cannot read the Git revision.' }
    $changes = @(git status --porcelain --untracked-files=normal)
    if ($LASTEXITCODE -ne 0) { throw 'Cannot read the Git working tree status.' }
    $go = go env -json GOVERSION GOOS GOARCH GOFLAGS GOEXPERIMENT
    if ($LASTEXITCODE -ne 0) { throw 'Cannot read the Go toolchain configuration.' }

    if (-not $env:ATLAS_CHROME) {
        $roots = @($env:ProgramFiles, ${env:ProgramFiles(x86)}, $env:LOCALAPPDATA) | Where-Object { $_ }
        foreach ($root in $roots) {
            foreach ($path in @('Google\Chrome\Application\chrome.exe', 'Microsoft\Edge\Application\msedge.exe')) {
                $candidate = Join-Path $root $path
                if (Test-Path -LiteralPath $candidate -PathType Leaf) {
                    $env:ATLAS_CHROME = $candidate
                    break
                }
            }
            if ($env:ATLAS_CHROME) { break }
        }
    }
    if (-not $env:ATLAS_CHROME) { throw 'Set ATLAS_CHROME to a Chrome or Edge executable.' }

    $started = [DateTimeOffset]::UtcNow
    $key = $started.ToString("yyyyMMdd'T'HHmmssfff'Z'") + '-' + $revision.Substring(0, 12)
    $scratch = Join-Path $repo ".tmp/atlas-load/$key"
    $archive = Join-Path $repo "testdata/load-results/$key"
    New-Item -ItemType Directory -Path $scratch | Out-Null
    $reports = [ordered]@{}
    foreach ($profile in $profiles) {
        [Environment]::SetEnvironmentVariable($profile.Variable, (Join-Path $scratch $profile.Name))
        $reports[$profile.Name] = $profile.Name + '.json'
    }

    $manifest = [ordered]@{
        schemaVersion = 1
        startedAtUtc = $started.ToString('o')
        gitRevision = $revision
        worktreeDirty = $changes.Count -gt 0
        go = ($go -join "`n") | ConvertFrom-Json
        gomaxprocs = $env:GOMAXPROCS
        gogc = $env:GOGC
        gomemlimit = $env:GOMEMLIMIT
        os = [Environment]::OSVersion.VersionString
        logicalCPUs = [Environment]::ProcessorCount
        reports = $reports
    }
    try {
        $manifest['cpu'] = (Get-CimInstance Win32_Processor | Select-Object -First 1).Name
        $manifest['ramBytes'] = (Get-CimInstance Win32_ComputerSystem).TotalPhysicalMemory
        $manifest['graphics'] = @(Get-CimInstance Win32_VideoController | Select-Object Name, DriverVersion)
    } catch { Write-Verbose "Hardware metadata unavailable: $($_.Exception.Message)" }
    $vips = $env:ATLAS_VIPS
    if (-not $vips) {
        $bundled = Join-Path $repo '.deps/libvips-8.18.6/vips-dev-8.18/bin/vips.exe'
        if (Test-Path -LiteralPath $bundled -PathType Leaf) { $vips = $bundled }
        else { $vips = (Get-Command vips -CommandType Application -ErrorAction SilentlyContinue | Select-Object -First 1).Source }
    }
    if ($vips) {
        try {
            $version = & $vips --version
            if ($LASTEXITCODE -eq 0) { $manifest['libvips'] = $version -join ' ' }
        } catch { Write-Verbose "libvips version unavailable: $($_.Exception.Message)" }
    }

    $filter = '^(' + (($profiles | ForEach-Object { $_.Test }) -join '|') + ')$'
    $log = Join-Path $scratch 'go-test.log'
    try {
        $ErrorActionPreference = 'Continue'
        go test -run $filter -count=1 -timeout=15m -v ./internal/server 2>&1 | Tee-Object -FilePath $log
        $testExit = $LASTEXITCODE
    } finally { $ErrorActionPreference = 'Stop' }
    if ($testExit -ne 0) { throw "Load tests exited with code $testExit. See $log" }

    foreach ($profile in $profiles) {
        $path = Join-Path $scratch ($profile.Name + '/results.json')
        $result = Get-Content -LiteralPath $path -Raw | ConvertFrom-Json
        if ($result.scenarioVersion -ne 1) { throw "Unexpected load report format at $path" }
    }
    New-Item -ItemType Directory -Path $archive | Out-Null
    foreach ($profile in $profiles) {
        $path = Join-Path $scratch ($profile.Name + '/results.json')
        Copy-Item -LiteralPath $path -Destination (Join-Path $archive $reports[$profile.Name])
    }
    $manifest['finishedAtUtc'] = [DateTimeOffset]::UtcNow.ToString('o')
    $manifestJson = $manifest | ConvertTo-Json -Depth 6
    [IO.File]::WriteAllText((Join-Path $archive 'run.json'), $manifestJson + [Environment]::NewLine)
    Write-Host "Git-ready reports: testdata/load-results/$key/"
} finally {
    foreach ($variable in $previous.Keys) {
        [Environment]::SetEnvironmentVariable($variable, $previous[$variable])
    }
    Pop-Location
}
