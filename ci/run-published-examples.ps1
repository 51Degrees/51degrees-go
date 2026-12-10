param(
    # The checkout, holding ci and the examples, and none of the published
    # modules' own source.
    [string]$Root = (Join-Path $PSScriptRoot '..'),
    # The folder the examples and the free data files are put in to be tested.
    # A stage an earlier run made is emptied first. Any other folder that holds
    # something is refused, so a wrong path removes nothing.
    [string]$Stage = (Join-Path ([IO.Path]::GetTempPath()) "examples-published-$PID"),
    # Take the examples from the checkout rather than the release tags, which
    # shows what an example not yet released needs.
    [switch]$FromCheckout,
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
# the proxy into an empty module cache.
#
# Each product's examples come from the release tags of the modules they are
# pinned to, such as device-detection/v4.6.2, so the examples match the code
# they run against. A publish releases only the modules that changed, so the
# tags can sit on different commits and hold different copies of the examples.
# The copy at the newest tag is then the one tested, as it is the one released
# last. The tags are fetched into a repository of their own, so the checkout is
# not changed. With -FromCheckout the examples come from the checkout instead,
# which is the only way to test a product not yet released.
#
# It fails when the modules' source is present, when a free data file or the
# resource key is missing, when a product's release tags are missing or none
# holds its examples, when a module comes from anywhere but the proxy or at the
# wrong version, when a test fails, when a test skips outside the short list
# that may, and when no test runs.

$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $false

$Prefix = 'github.com/51Degrees/51degrees-go'
$Proxy = 'https://proxy.golang.org'

# The longest to wait for the proxy to serve a version a publish tagged, and how
# long to wait between asking, in seconds.
$ProxyWaitSeconds = 900
$ProxyRetrySeconds = 15

# Each free data file, by the name the fetch gives it, and where below the
# stage the tests look for it when the environment set below does not name one.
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
# stage.
$ProductEnvironment = @{
    'device-detection' = @{
        _51DEGREES_DD_PATH = 'cxx/data/device-detection/51Degrees-LiteV4.1.hash'
        _51DEGREES_EVIDENCE_YAML = 'cxx/data/device-detection/20000 Evidence Records.yml'
    }
    # The data file name is removed, because the examples do not all use the
    # same free file. Each takes the one it names, found below the stage, as
    # in a fresh clone. A name would replace the free ASN file that the
    # reload, update, and performance examples ask for.
    'ip-intelligence' = @{
        _51DEGREES_IPI_PATH = $null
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

# The repository the release tags are fetched into, made when first needed.
$TagRepository = Join-Path ([IO.Path]::GetTempPath()) "examples-published-tags-$PID"

# Fetches a release tag from the checkout's origin into the tag repository, and
# says whether it is there. Only the commits and folders come at first, and the
# files of the examples when they are unpacked.
$fetched = @{}
function Test-ReleaseTag([string]$Tag) {
    if ($fetched.ContainsKey($Tag)) { return $fetched[$Tag] }
    if (-not (Test-Path -LiteralPath $TagRepository)) {
        git init --quiet --bare $TagRepository | Out-Null
        git -C $TagRepository remote add origin (git -C $Root remote get-url origin) | Out-Null
    }
    $output = git -C $TagRepository fetch --quiet --no-tags --filter=blob:none origin "refs/tags/${Tag}:refs/tags/$Tag" 2>&1
    $fetched[$Tag] = $LASTEXITCODE -eq 0
    if (-not $fetched[$Tag]) {
        $output | ForEach-Object { Write-Host "$_" }
    }
    $fetched[$Tag]
}

# The release tag to take a product's examples from, given the release tag of
# each module the product uses. Empty, after an error, when there is none.
function Select-ExamplesTag([string]$Product, [string[]]$Tags) {
    # The copy of the examples each tag holds. A tag from before the product
    # was added holds none.
    $copies = [ordered]@{}
    foreach ($tag in $Tags) {
        if (-not (Test-ReleaseTag $tag)) {
            Write-Host "::error title=$Product::The release tag $tag could not be fetched."
            return ''
        }
        $copy = git -C $TagRepository rev-parse --verify --quiet "${tag}:examples/$Product"
        if ($LASTEXITCODE -eq 0) { $copies[$tag] = "$copy".Trim() }
    }
    if ($copies.Count -eq 0) {
        Write-Host ("::error title=$Product::None of the release tags $($Tags -join ', ') holds " +
            "examples/$Product. A product not yet released can be tested only with -FromCheckout.")
        return ''
    }
    if (@($copies.Values | Sort-Object -Unique).Count -eq 1) {
        return @($copies.Keys)[0]
    }
    # The copies differ, so take the newest, which is the tag every other tag
    # is an ancestor of.
    foreach ($newest in $copies.Keys) {
        $behind = @($copies.Keys | Where-Object {
            git -C $TagRepository merge-base --is-ancestor $_ $newest
            $LASTEXITCODE -ne 0
        })
        if ($behind.Count -eq 0) {
            Write-Host ("::notice title=$Product::The release tags $($copies.Keys -join ', ') hold " +
                "different copies of examples/$Product. Testing the newest, from $newest.")
            return $newest
        }
    }
    Write-Host ("::error title=$Product::The release tags $($copies.Keys -join ', ') hold different " +
        "copies of examples/$Product, and none is the newest.")
    ''
}

# The release tag of a module at a version, such as 'device-detection/v4.6.2'
# for '.../device-detection/v4' at 'v4.6.2'.
function Get-ReleaseTag([string]$ModulePath, [string]$ModuleVersion) {
    $folder = ($ModulePath.Substring($Prefix.Length + 1) -split '/')[0]
    "$folder/$ModuleVersion"
}

$Root = (Resolve-Path $Root).Path
$failed = @()

# An empty stage, so nothing an earlier run left there is tested. A stage is
# known by the marker left in it. A folder that holds anything else is not
# emptied, as it may be the checkout or something else worth keeping.
$marker = '.examples-published-stage'
if ((Test-Path -LiteralPath $Stage) -and (Get-ChildItem -LiteralPath $Stage -Force | Select-Object -First 1)) {
    if (-not (Test-Path -LiteralPath (Join-Path $Stage $marker) -PathType Leaf)) {
        Write-Output "::error::The stage '$Stage' holds files this script did not put there. Name an empty or new folder."
        exit 1
    }
    Remove-Item -LiteralPath $Stage -Recurse -Force
}
$Stage = (New-Item -ItemType Directory -Force $Stage).FullName
Set-Content -LiteralPath (Join-Path $Stage $marker) -Value '' -NoNewline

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
    $to = Join-Path $Stage $DataFiles[$asset]
    New-Item -ItemType Directory -Force (Split-Path $to) | Out-Null
    Copy-Item -LiteralPath $from -Destination $to -Force
    # A test that runs as a fresh clone does, without the environment that
    # names the file, finds it by walking up for a '<name>.link' marker and
    # reading the file beside it, which a clone's data scripts leave. The
    # stage has none, so leave one, or the example cannot find the file and
    # fails to start.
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
    $folder = Join-Path $Stage "examples/$product"
    $report = Join-Path ([IO.Path]::GetTempPath()) "examples-published-$product-$PID.json"
    $ran = $false
    $code = 0
    Write-Output "::group::$product examples against the published modules"

    # The checkout's copy of the examples says which own modules the product
    # uses, and so which versions and release tags to take.
    $checkout = Join-Path $Root "examples/$product"
    $versions = [ordered]@{}
    if (Test-Path -LiteralPath (Join-Path $checkout 'go.mod') -PathType Leaf) {
        foreach ($module in (Get-OwnRequirements $checkout).Keys) {
            $versions[$module] = Resolve-Pin $module
        }
    }

    $staged = $false
    New-Item -ItemType Directory -Force (Split-Path $folder) | Out-Null
    if ($versions.Count -eq 0) {
        Write-Output "::error title=$product::examples/$product requires none of this repository's modules."
    } elseif ($FromCheckout) {
        Copy-Item -LiteralPath $checkout -Destination $folder -Recurse
        Write-Output "Examples from the checkout"
        $staged = $true
    } else {
        # The examples as released with the modules they run against.
        $tags = @($versions.Keys | ForEach-Object { Get-ReleaseTag $_ $versions[$_] })
        $tag = Select-ExamplesTag $product $tags
        if ($tag) {
            $archive = Join-Path ([IO.Path]::GetTempPath()) "examples-published-$product-$PID.zip"
            git -C $TagRepository archive --format=zip -o $archive $tag "examples/$product"
            if ($LASTEXITCODE -eq 0) {
                Expand-Archive -LiteralPath $archive -DestinationPath $Stage
                Remove-Item -LiteralPath $archive
                Write-Output "Examples from the release tag $tag"
                $staged = $true
            } else {
                Write-Output "::error title=$product::The examples at the release tag $tag could not be read."
            }
        }
    }
    # A product whose examples could not be staged fails, and the others
    # still run.
    if (-not $staged) {
        Write-Output '::endgroup::'
        $failed += "$product examples"
        $summary += "| $product | none | | | |"
        continue
    }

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
            # A name with no file is removed, so a value the runner set is not
            # read in its place.
            $saved = @{}
            foreach ($name in $ProductEnvironment[$product].Keys) {
                $saved[$name] = [Environment]::GetEnvironmentVariable($name)
                $file = $ProductEnvironment[$product][$name]
                # Through the Env: drive, because setting $null through
                # [Environment] leaves an empty value on Linux.
                if ($file) {
                    Set-Item "Env:$name" (Join-Path $Stage $file)
                } else {
                    Remove-Item "Env:$name" -ErrorAction Ignore
                }
            }
            try {
                go test -json -timeout "${TimeoutMinutes}m" ./... > $report
                $code = $LASTEXITCODE
                $ran = $true
            } finally {
                foreach ($name in $saved.Keys) {
                    if ($null -eq $saved[$name]) {
                        Remove-Item "Env:$name" -ErrorAction Ignore
                    } else {
                        Set-Item "Env:$name" $saved[$name]
                    }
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

if (Test-Path -LiteralPath $TagRepository) {
    Remove-Item -LiteralPath $TagRepository -Recurse -Force
}

$summary | ForEach-Object { Write-Output $_ }
if ($env:GITHUB_STEP_SUMMARY) { $summary | Add-Content $env:GITHUB_STEP_SUMMARY }
if ($failed) {
    Write-Output "Failed: $(@($failed | Sort-Object -Unique) -join ', ')"
    exit 1
}
Write-Output 'Every example passed against the published modules.'
