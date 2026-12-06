param(
    # The folder holding the examples and ci, and none of the published
    # modules' own source.
    [string]$Root = (Join-Path $PSScriptRoot '..'),
    # The folder the free data files were fetched into.
    [string]$Assets = 'assets',
    # A module cache for this run alone, so nothing an earlier build downloaded,
    # or a workspace put there, can be used.
    [string]$ModuleCache = (Join-Path ([IO.Path]::GetTempPath()) "examples-published-gomodcache-$PID"),
    # The version to pin every published module to, such as 4.6.2, the name the
    # workflow passes from its input (empty for the version a publish tagged, or
    # else the latest the Go proxy serves). Shares the name Python uses.
    [string]$Version = $env:_51DEGREES_PACKAGE_VERSION,
    # The commit a publish released. A module tagged on it is pinned to that
    # tag's version, waiting for the Go proxy to serve it.
    [string]$PublishedCommit = '',
    [string[]]$Products = @('device-detection', 'ip-intelligence', 'mixed', 'pipeline'),
    # How long each product's tests may run, in minutes, before go test stops
    # them and the run fails.
    [int]$TimeoutMinutes = 30
)

# Tests every example module against the modules the Go proxy serves, the way a
# project of your own would use them: without the workspace, with each of this
# repository's own modules required at a published version and downloaded from
# the proxy into an empty module cache. It fails when the modules' source is
# present, when a free data file or the resource key is missing, when a module
# comes from anywhere but the proxy or at the wrong version, when a test fails,
# when a test skips outside the short list that may, and when no test runs.

$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $false

$Prefix = 'github.com/51Degrees/51degrees-go'
$Proxy = 'https://proxy.golang.org'

# The longest to wait for the proxy to serve a version a publish tagged, and how
# long to wait between asking, in seconds.
$ProxyWaitSeconds = 900
$ProxyRetrySeconds = 15

# Each free data file, by the name the fetch gives it, and where below the root
# the tests look for it when the environment set below does not name one.
$DataFiles = [ordered]@{
    '51Degrees-LiteV4.1.hash' = 'cxx/data/device-detection/51Degrees-LiteV4.1.hash'
    '20000 Evidence Records.yml' = 'cxx/data/device-detection/20000 Evidence Records.yml'
    '51Degrees-LiteIpiV41.ipi' = 'cxx/data/ip-intelligence/51Degrees-LiteV41.ipi'
    '51Degrees-IPIV4AsnIpiV41.ipi' = 'cxx/data/ip-intelligence/51Degrees-IPIV4AsnIpiV41.ipi'
    'ip-intelligence-evidence.yml' = 'cxx/data/ip-intelligence/evidence.yml'
}

# The data file and evidence each product's tests read, named in the
# environment so a test takes the free file here and never follows a link to
# download one. A product that names none runs with the files found below the
# root.
$ProductEnvironment = @{
    'device-detection' = @{
        _51DEGREES_DD_PATH = 'cxx/data/device-detection/51Degrees-LiteV4.1.hash'
        _51DEGREES_EVIDENCE_YAML = 'cxx/data/device-detection/20000 Evidence Records.yml'
    }
    'ip-intelligence' = @{
        _51DEGREES_IPI_PATH = 'cxx/data/ip-intelligence/51Degrees-LiteV41.ipi'
        _51DEGREES_EVIDENCE_YAML = 'cxx/data/ip-intelligence/evidence.yml'
    }
    'mixed' = @{
        _51DEGREES_DD_PATH = 'cxx/data/device-detection/51Degrees-LiteV4.1.hash'
        _51DEGREES_IPI_PATH = 'cxx/data/ip-intelligence/51Degrees-LiteV41.ipi'
        _51DEGREES_EVIDENCE_YAML = 'cxx/data/ip-intelligence/evidence.yml'
    }
    'pipeline' = @{}
}

# The tests that may skip and still pass the run, because the run does not give
# them what they need and a dedicated workflow tests them with it. The human
# confidence live tests need the staging cloud, which only Cloud Human
# Confidence has, so they may always skip here. The run has the bespoke resource
# key, so the cloud example test runs rather than skips, and every other skip
# fails the run.
$AllowedSkips = @('^TestLive')

# The Go-proxy form of a module path, which escapes each capital as '!' and the
# lower-case letter, so '51Degrees' becomes '51!degrees'.
function Get-ProxyPath([string]$ModulePath) {
    [regex]::Replace($ModulePath, '[A-Z]', { param($match) '!' + $match.Value.ToLowerInvariant() })
}

# Whether the proxy serves a version of a module.
function Test-OnProxy([string]$ModulePath, [string]$ModuleVersion) {
    try {
        Invoke-RestMethod "$Proxy/$(Get-ProxyPath $ModulePath)/@v/$ModuleVersion.info" | Out-Null
        return $true
    } catch {
        return $false
    }
}

# The latest version the proxy serves for a module, such as 'v4.6.2'.
function Get-LatestOnProxy([string]$ModulePath) {
    (Invoke-RestMethod "$Proxy/$(Get-ProxyPath $ModulePath)/@latest").Version
}

# Every requirement of a module's go.mod on one of this repository's own
# modules, as a map of module path to the required version.
function Get-OwnRequirements([string]$Folder) {
    $requirements = [ordered]@{}
    $mod = go mod edit -json (Join-Path $Folder 'go.mod') | ConvertFrom-Json
    foreach ($require in $mod.Require) {
        if ($require.Path -like "$Prefix/*") {
            $requirements[$require.Path] = $require.Version
        }
    }
    $requirements
}

$Root = (Resolve-Path $Root).Path
$failed = @()

# The modules' source must not be here, so a build can take them only from the
# proxy. Each own module keeps its go.mod in a folder named after it.
foreach ($source in 'common', 'pipeline', 'device-detection', 'ip-intelligence') {
    if (Test-Path -LiteralPath (Join-Path $Root "$source/go.mod")) {
        Write-Output "::error::The source of $source is in the checkout. Check out only the examples."
        exit 1
    }
}

# A missing data file would make an on-premise example download one, or stop,
# so it is an error. Put each where the tests look.
foreach ($asset in $DataFiles.Keys) {
    $from = Join-Path $Assets $asset
    if (-not (Test-Path -LiteralPath $from -PathType Leaf)) {
        Write-Output "::error::The free data file '$asset' was not fetched."
        exit 1
    }
    $to = Join-Path $Root $DataFiles[$asset]
    New-Item -ItemType Directory -Force (Split-Path $to) | Out-Null
    Copy-Item -LiteralPath $from -Destination $to -Force
    # A test that runs as a fresh clone does, without the environment that
    # names the file, finds it by walking up for a '<name>.link' marker and
    # reading the file beside it, which a clone's data scripts leave. The
    # checkout here has none, so leave one, or the example cannot find the file
    # and fails to start.
    Set-Content -LiteralPath "$to.link" -Value '' -NoNewline
}

# A missing key would make the cloud test skip, so it is an error. A fork, which
# has no secrets, is left out by the workflow, so the key is always here.
if (-not $env:_51DEGREES_RESOURCE_KEY_BESPOKE) {
    Write-Output '::error::_51DEGREES_RESOURCE_KEY_BESPOKE is not available to this run.'
    exit 1
}

# A workflow sets the endpoint empty when the variable is not set, and the tests
# then ask the public cloud service.
if (-not $env:_51DEGREES_CLOUD_ENDPOINT) {
    Remove-Item 'Env:_51DEGREES_CLOUD_ENDPOINT' -ErrorAction SilentlyContinue
}

$Version = "$Version".Trim()
if ($Version -and $Version -notmatch '^\d+\.\d+\.\d+$') {
    Write-Output "::error::'$Version' is not a version such as 4.6.2."
    exit 1
}

# The version each own module is tagged at on the published commit, by its
# module path, read from the tags on that commit.
$tagged = @{}
if (-not $Version -and $PublishedCommit) {
    foreach ($line in (git ls-remote --tags origin)) {
        $sha, $ref = $line -split "`t", 2
        $tag = $ref -replace '^refs/tags/' -replace '\^\{\}$'
        if ($sha -eq $PublishedCommit.Trim() -and
            $tag -match '^(?<folder>[\w-]+)/v(?<version>\d+\.\d+\.\d+)$') {
            # The module path carries the major, so a v5 release is under /v5.
            $major = $Matches.version.Split('.')[0]
            $tagged["$Prefix/$($Matches.folder)/v$major"] = "v$($Matches.version)"
        }
    }
}

# The version to pin each own module to: the one typed, or the one a publish
# tagged it at once the proxy serves it, or else its latest on the proxy. Found
# once and shared, so every example takes the same version of a module.
$pins = @{}
function Resolve-Pin([string]$ModulePath) {
    if ($pins.ContainsKey($ModulePath)) { return $pins[$ModulePath] }
    $pinned = if ($Version) { "v$Version" } else { $null }
    if (-not $pinned -and $tagged.ContainsKey($ModulePath)) {
        $pinned = $tagged[$ModulePath]
        $deadline = (Get-Date).AddSeconds($ProxyWaitSeconds)
        while (-not (Test-OnProxy $ModulePath $pinned)) {
            if ((Get-Date) -ge $deadline) {
                Write-Output ("::error title=Not on the proxy::The publish tagged " +
                    "$ModulePath $pinned, which the proxy did not serve within $ProxyWaitSeconds seconds.")
                exit 1
            }
            Start-Sleep -Seconds $ProxyRetrySeconds
        }
    }
    if (-not $pinned) {
        $pinned = Get-LatestOnProxy $ModulePath
    }
    $pins[$ModulePath] = $pinned
    $pinned
}

$env:GOWORK = 'off'
$env:GOFLAGS = '-mod=mod'
$env:GOMODCACHE = (New-Item -ItemType Directory -Force $ModuleCache).FullName
$cacheRoot = (Resolve-Path $env:GOMODCACHE).Path
$summary = @('| Examples | Tests | Passed | Failed | Skipped |', '| --- | --- | --- | --- | --- |')

foreach ($product in $Products) {
    $folder = Join-Path $Root "examples/$product"
    $report = Join-Path ([IO.Path]::GetTempPath()) "examples-published-$product-$PID.json"
    $ran = $false
    $code = 0
    Write-Output "::group::$product examples against the published modules"
    Push-Location $folder
    try {
        # Pin each own requirement to the published version, then tidy so go.sum
        # gains the checksums the proxy serves. The committed go.sum is written
        # in the workspace and has none for these modules.
        $requirements = Get-OwnRequirements $folder
        foreach ($module in $requirements.Keys) {
            $pin = Resolve-Pin $module
            Write-Output "Pinning $module to $pin"
            go mod edit "-require=$module@$pin"
        }
        go mod tidy
        if ($LASTEXITCODE -ne 0) {
            Write-Output "::error title=$product::go mod tidy failed against the published modules."
            $failed += "$product examples"
        } else {
            # The environment names the free data file each test reads, so none
            # is downloaded. Absolute, because a test runs from its own folder.
            $saved = @{}
            foreach ($name in $ProductEnvironment[$product].Keys) {
                $saved[$name] = [Environment]::GetEnvironmentVariable($name)
                [Environment]::SetEnvironmentVariable($name,
                    (Join-Path $Root $ProductEnvironment[$product][$name]))
            }
            try {
                go test -json -timeout "${TimeoutMinutes}m" ./... > $report
                $code = $LASTEXITCODE
                $ran = $true
            } finally {
                foreach ($name in $saved.Keys) {
                    [Environment]::SetEnvironmentVariable($name, $saved[$name])
                }
            }

            # Each own module the build used must be the published version from
            # the proxy, not a folder a replace pointed it at.
            foreach ($module in $requirements.Keys) {
                $info = go list -m -json $module 2>$null | ConvertFrom-Json
                # tidy may drop a requirement the pinned build does not use;
                # there is then no module to have come from the proxy.
                if (-not $info -or -not $info.Version) { continue }
                $dir = "$($info.Dir)"
                Write-Output "  $module $($info.Version) from $dir"
                if ($info.Version -ne $pins[$module]) {
                    Write-Output "::error title=$product::$module is $($info.Version), not $($pins[$module])."
                    $failed += $module
                } elseif ($info.Replace) {
                    Write-Output "::error title=$product::$module was replaced, so it did not come from the proxy."
                    $failed += $module
                } elseif (-not $dir.StartsWith($cacheRoot)) {
                    Write-Output "::error title=$product::$module came from $dir, not the module cache."
                    $failed += $module
                }
            }
        }
    } finally {
        Pop-Location
    }
    Write-Output '::endgroup::'

    if (-not $ran) {
        $summary += "| $product | none | | | |"
        continue
    }

    # Each test's last action in the JSON output is pass, fail or skip. A skip
    # is a failure unless the test is one of the few allowed to.
    $tests = @{}
    $output = @{}
    foreach ($line in (Get-Content -LiteralPath $report)) {
        $event = $null
        try { $event = $line | ConvertFrom-Json } catch { continue }
        if (-not $event.Test) { continue }
        $key = "$($event.Package) $($event.Test)"
        if ($event.Action -eq 'output') {
            $output[$key] += $event.Output
        } elseif ($event.Action -in 'pass', 'fail', 'skip') {
            $tests[$key] = [pscustomobject]@{
                Name = $event.Test; Action = $event.Action; Key = $key
            }
        }
    }
    $count = $tests.Count
    $passed = @($tests.Values | Where-Object Action -eq 'pass').Count
    $failures = @($tests.Values | Where-Object Action -eq 'fail')
    $skips = @($tests.Values | Where-Object Action -eq 'skip')
    $summary += "| $product | $count | $passed | $($failures.Count) | $($skips.Count) |"

    if ($code -ne 0) {
        Write-Output "::error title=$product::go test exited with code $code."
        $failed += "$product examples"
    }
    if ($count -eq 0) {
        Write-Output "::error title=$product::No test ran."
        $failed += "$product examples"
    }
    # Print each failing test's own output, so a run says why it failed. The
    # log otherwise shows only the name, which neither a reader nor a
    # maintainer can act on.
    foreach ($failure in $failures) {
        Write-Output "::error title=$product::$($failure.Name) failed."
        Write-Output "::group::$product $($failure.Name) output"
        Write-Output ("$($output[$failure.Key])".TrimEnd())
        Write-Output '::endgroup::'
    }
    foreach ($skip in $skips) {
        if (-not ($AllowedSkips | Where-Object { $skip.Name -match $_ })) {
            Write-Output ("::error title=$product::$($skip.Name) skipped, so it checked nothing, " +
                "and is not one of the tests allowed to skip.")
            Write-Output "::group::$product $($skip.Name) output"
            Write-Output ("$($output[$skip.Key])".TrimEnd())
            Write-Output '::endgroup::'
            $failed += "$product examples"
        }
    }
}

$summary | ForEach-Object { Write-Output $_ }
if ($env:GITHUB_STEP_SUMMARY) { $summary | Add-Content $env:GITHUB_STEP_SUMMARY }
if ($failed) {
    Write-Output "Failed: $(@($failed | Sort-Object -Unique) -join ', ')"
    exit 1
}
Write-Output 'Every example passed against the published modules.'
