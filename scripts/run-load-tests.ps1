<#
.SYNOPSIS
Runs combat, campaign access, concurrent campaigns, Actor and solo dice profiles.
Use -All to include the map, browser memory, canvas, image transfer and
server diagnostics profiles. Use -SoloDice for just the manual roll profile.
.DESCRIPTION
Runs on this machine with Go, Chromium (ATLAS_CHROME) and libvips. Logs stay
under .tmp/atlas-load. On success, the JSON reports and a run manifest
are copied to testdata/load-results/<UTC time>-<commit> for Git.
Commit the report directory to retain a run. Compare the same scenario
version and workload on the same machine and toolchain. worktreeDirty
indicates that the commit alone does not identify the measured checkout.
#>
[CmdletBinding()]
param([switch]$SoloDice, [switch]$All)

$ErrorActionPreference = 'Stop'
$repo = Split-Path -Parent $PSScriptRoot
$solo = @{ Test = 'TestProfileSoloDice'; Variable = 'ATLAS_SOLO_DICE_PROFILE'; Name = 'solo-dice' }
$profiles = @(
    @{ Test = 'TestProfileCombat'; Variable = 'ATLAS_COMBAT_PROFILE'; Name = 'combat' }
    @{ Test = 'TestProfileCampaignAccess'; Variable = 'ATLAS_ACCESS_PROFILE'; Name = 'campaign-access' }
    @{ Test = 'TestProfileConcurrentCampaigns'; Variable = 'ATLAS_CAMPAIGNS_PROFILE'; Name = 'concurrent-campaigns' }
    @{ Test = 'TestProfileCampaignActors'; Variable = 'ATLAS_ACTOR_PROFILE'; Name = 'campaign-actors' }
    $solo
)
if ($SoloDice) {
    if ($All) { throw 'Choose either -SoloDice or -All.' }
    $profiles = @($solo)
} elseif ($All) {
    $profiles += @(
        @{ Test = 'TestAtlasPerformanceDiagnostics'; Name = 'server-diagnostics'; Files = @('go-test.log') }
        @{ Test = 'TestProfileAtlas|TestProfileTransfer|TestProfileStreaming'; Variable = 'ATLAS_PROFILE'; Name = 'maps'; Files = @('results.json', 'upload-transfer.json', 'streaming-maps.json') }
        @{ Test = 'TestProfileLayerBake'; Variable = 'ATLAS_LAYER_BAKE_PROFILE'; Name = 'layer-bake'; Files = @('results.json') }
        @{ Test = 'TestProfileLayerBakeBreakEven'; Variable = 'ATLAS_LAYER_BAKE_BREAK_EVEN_PROFILE'; Name = 'layer-bake-break-even'; Files = @('results.json') }
        @{ Test = 'TestProfileBrowserMemory'; Variable = 'ATLAS_BROWSER_MEMORY_PROFILE'; Name = 'browser-memory'; Files = @('results.json') }
        @{ Test = 'TestProfileBrowserMemoryLongSession'; Variable = 'ATLAS_BROWSER_MEMORY_LONG_PROFILE'; Name = 'browser-memory-long'; Files = @('results.json') }
        @{ Test = 'TestProfileWarmCacheNavigation'; Variable = 'ATLAS_WARM_CACHE_PROFILE'; Name = 'warm-cache'; Files = @('results.json') }
        @{ Test = 'TestProfileCanvasLifecycle'; Variable = 'ATLAS_CANVAS_LIFECYCLE_PROFILE'; Name = 'canvas-lifecycle'; Files = @('results.json') }
    )
}
$previous = @{ ATLAS_CHROME = $env:ATLAS_CHROME }
foreach ($profile in $profiles) {
    if ($profile.Variable) {
        $previous[$profile.Variable] = [Environment]::GetEnvironmentVariable($profile.Variable)
    }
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

    $reportCopies = @()
    foreach ($profile in $profiles) {
        $output = Join-Path $scratch $profile.Name
        New-Item -ItemType Directory -Path $output | Out-Null
        if ($profile.Variable) {
            [Environment]::SetEnvironmentVariable($profile.Variable, $output)
        }
        $filter = '^(' + $profile.Test + ')$'
        $log = Join-Path $output 'go-test.log'
        try {
            $ErrorActionPreference = 'Continue'
            go test -run $filter -count=1 -timeout=45m -v ./internal/server 2>&1 | Tee-Object -FilePath $log
            $testExit = $LASTEXITCODE
        } finally { $ErrorActionPreference = 'Stop' }
        if ($testExit -ne 0) { throw "$($profile.Name) exited with code $testExit. See $log" }

        $files = if ($profile.Files) { $profile.Files } else { 'results.json' }
        foreach ($file in $files) {
            $path = Join-Path $output $file
            if (-not (Test-Path -LiteralPath $path -PathType Leaf)) { throw "Missing load report at $path" }
            if ($file.EndsWith('.json')) {
                $result = Get-Content -LiteralPath $path -Raw | ConvertFrom-Json
                if (-not $profile.Files -and $result.scenarioVersion -ne 1) {
                    throw "Unexpected load report format at $path"
                }
            }
            $name = if ($file -eq 'results.json') { $profile.Name + '.json' } elseif ($file -eq 'go-test.log') { $profile.Name + '.log' } else { $file }
            $reportCopies += @{ Path = $path; Name = $name }
            $keyName = if ($file -in @('results.json', 'go-test.log')) { $profile.Name } else { [IO.Path]::GetFileNameWithoutExtension($file) }
            $reports[$keyName] = $name
        }
    }
    New-Item -ItemType Directory -Path $archive | Out-Null
    foreach ($copy in $reportCopies) {
        Copy-Item -LiteralPath $copy.Path -Destination (Join-Path $archive $copy.Name)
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
