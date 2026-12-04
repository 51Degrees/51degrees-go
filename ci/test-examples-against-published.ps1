param (
    # The folder holding the example modules, a folder each, as the examples
    # folder of this repository does.
    [string]$Examples,
    # The folder holding the free data files the fetch-assets step wrote.
    [string]$Assets,
    # A checkout of the data repository. The examples run with no settings
    # look for the free data files in cxx/data above them.
    [string]$DataRepository,
    # An empty folder outside any checkout, which the examples are copied to
    # and tested in.
    [string]$WorkFolder,
    # Writes the tag of the latest release and stops, so that the workflow
    # can check out the examples that release was made from.
    [switch]$ReleaseTag
)
$ErrorActionPreference = 'Stop'

# Tests the examples against the modules on the Go module proxy, each at its
# latest release, as a customer who copies an example out of this repository
# builds it. Nothing of this repository's modules is used. The examples are
# copied to a folder outside any checkout and go.work is off, and the run fails
# when a 51Degrees module resolves to a replace, a folder, a pseudo-version or
# a version other than its latest release. A missing data file fails the run,
# and so does a run in which no test ran.

$Prefix = 'github.com/51Degrees/51degrees-go'
$Libraries = @('common', 'device-detection', 'ip-intelligence', 'pipeline')
$env:GOWORK = 'off'

# The latest release of each module, as the proxy answers @latest. Only a
# plain release counts, never a pre-release or a pseudo-version.
$Latest = [ordered]@{}
foreach ($library in $Libraries) {
    $answer = go list -m -json "$Prefix/$library/v4@latest"
    if ($LASTEXITCODE -ne 0) { throw "The proxy has no latest release of $library" }
    $version = ($answer | ConvertFrom-Json).Version
    if ($version -cnotmatch '^v\d+\.\d+\.\d+$') {
        throw "The latest $library is $version, which is not a release"
    }
    $Latest[$library] = $version
}

# The tag of the newest module release. The examples are taken from there, so
# that they use only what has been released.
if ($ReleaseTag) {
    $newest = $Libraries | Sort-Object { [version]$Latest[$_].Substring(1) } |
        Select-Object -Last 1
    Write-Output "$newest/$($Latest[$newest])"
    exit 0
}

foreach ($name in 'Examples', 'Assets', 'DataRepository', 'WorkFolder') {
    if (!(Get-Variable $name -ValueOnly)) { throw "-$name is needed" }
}
Write-Host "The latest releases on the proxy:"
$Latest.GetEnumerator() | ForEach-Object { Write-Host "  $Prefix/$($_.Key)/v4 $($_.Value)" }

# The free data files, under the names the data repository gives them, and
# the settings each example module's tests read, as ci/run-integration-tests.ps1
# sets them.
$DataFiles = [ordered]@{
    'device-detection/51Degrees-LiteV4.1.hash' = '51Degrees-LiteV4.1.hash'
    'device-detection/20000 Evidence Records.yml' = '20000 Evidence Records.yml'
    'ip-intelligence/51Degrees-LiteV41.ipi' = '51Degrees-LiteIpiV41.ipi'
    'ip-intelligence/51Degrees-IPIV4AsnIpiV41.ipi' = '51Degrees-IPIV4AsnIpiV41.ipi'
}
$Settings = [ordered]@{
    'device-detection' = @{
        _51DEGREES_DD_PATH = '51Degrees-LiteV4.1.hash'
        _51DEGREES_EVIDENCE_YAML = '20000 Evidence Records.yml'
    }
    'ip-intelligence' = @{
        _51DEGREES_IPI_PATH = '51Degrees-EnterpriseIpiV41.ipi'
        _51DEGREES_EVIDENCE_YAML = 'ip-intelligence-evidence.yml'
    }
    'mixed' = @{
        _51DEGREES_DD_PATH = 'TAC-HashV41.hash'
        _51DEGREES_IPI_PATH = '51Degrees-EnterpriseIpiV41.ipi'
        _51DEGREES_EVIDENCE_YAML = 'ip-intelligence-evidence.yml'
    }
    'pipeline' = @{}
}
# The Device Detection examples' tests also look for these in their own
# folder.
$ExampleFiles = @{
    'device-detection' = @('51Degrees-LiteV4.1.hash', '20000 Evidence Records.yml')
}

$Assets = (Resolve-Path $Assets).Path
$needed = @($DataFiles.Values) + @($Settings.Values | ForEach-Object { $_.Values })
foreach ($file in $needed | Sort-Object -Unique) {
    if (!(Test-Path -LiteralPath (Join-Path $Assets $file))) {
        throw "$file is missing from $Assets, so the tests that read it would not run"
    }
}

# The work folder is laid out as a clone is, the data repository at cxx/data
# with the data files in it, so that no example downloads one.
$WorkFolder = (New-Item -ItemType Directory -Force $WorkFolder).FullName
if (Get-ChildItem $WorkFolder) { throw "$WorkFolder is not empty" }
$data = Join-Path $WorkFolder 'cxx/data'
Copy-Item -Recurse $DataRepository $data
foreach ($entry in $DataFiles.GetEnumerator()) {
    New-Item -ItemType SymbolicLink -Force -Path (Join-Path $data $entry.Key) `
        -Target (Join-Path $Assets $entry.Value) | Out-Null
}

$cache = go env GOMODCACHE
$totals = @{ Passed = 0; Failed = 0; Skipped = 0 }
$skippedTests = [System.Collections.Generic.List[string]]::new()
$failedTests = [System.Collections.Generic.List[string]]::new()
$failed = 0

foreach ($example in $Settings.Keys) {
    $folder = Join-Path $WorkFolder "examples/$example"
    New-Item -ItemType Directory -Force (Split-Path $folder) | Out-Null
    Copy-Item -Recurse (Join-Path $Examples $example) $folder
    foreach ($file in $ExampleFiles[$example]) {
        New-Item -ItemType SymbolicLink -Force -Path (Join-Path $folder $file) `
            -Target (Join-Path $Assets $file) | Out-Null
    }
    Push-Location $folder
    try {
        Write-Host "`n$example"
        if ((go env GOMOD) -ne (Join-Path $folder 'go.mod')) {
            throw "$example is not built from its own go.mod"
        }

        # Each requirement on a module of this repository moves to that
        # module's latest release. go mod edit rather than go get, because the
        # examples in a branch can name a version not yet released.
        $mod = go mod edit -json | ConvertFrom-Json
        if ($mod.Replace) { throw "$example/go.mod has a replace directive" }
        foreach ($require in $mod.Require) {
            foreach ($library in $Libraries) {
                if ($require.Path -eq "$Prefix/$library/v4") {
                    go mod edit -require "$($require.Path)@$($Latest[$library])"
                }
            }
        }
        go mod tidy
        if ($LASTEXITCODE -ne 0) { throw "go mod tidy failed in $example" }
        # No module of this repository in the module graph is replaced or at
        # a pseudo-version.
        $graph = go list -mod=mod -m -f '{{.Path}}|{{.Version}}|{{if .Replace}}{{.Replace.Path}}{{end}}' all
        if ($LASTEXITCODE -ne 0) { throw "go list failed in $example" }
        foreach ($line in $graph) {
            $path, $version, $replace = $line -split '\|'
            if (!$path.StartsWith("$Prefix/") -or $path -eq $mod.Module.Path) { continue }
            if ($replace) { throw "$path is replaced by $replace" }
            if ($version -cnotmatch '^v\d+\.\d+\.\d+$') { throw "$path resolves to $version" }
        }

        # Every module of this repository the examples and their tests build
        # is the latest release, with its source in the module cache. One the
        # build does not use can stay at the release another module names.
        $built = go list -mod=mod -deps -test -f '{{with .Module}}{{.Path}}|{{.Version}}|{{.Dir}}{{end}}' ./... |
            Sort-Object -Unique
        if ($LASTEXITCODE -ne 0) { throw "go list failed in $example" }
        foreach ($line in $built) {
            $path, $version, $dir = $line -split '\|'
            if (!$path.StartsWith("$Prefix/") -or $path -eq $mod.Module.Path) { continue }
            $library = $Libraries | Where-Object { $path -eq "$Prefix/$_/v4" }
            if (!$library -or $version -cne $Latest[$library]) {
                throw "$path resolves to $version, not the latest release"
            }
            if (!$dir.StartsWith($cache)) {
                throw "$path is built from $dir, which is not the module cache"
            }
            Write-Host "  builds $path $version"
        }

        # Every example builds, including those that have no test.
        go build -mod=mod ./...
        if ($LASTEXITCODE -ne 0) {
            Write-Host "go build failed in $example"
            $failed = 1
        }

        foreach ($setting in $Settings[$example].GetEnumerator()) {
            Set-Item "env:$($setting.Key)" (Join-Path $Assets $setting.Value)
        }

        # go test -json gives each test's result. A test's output goes to the
        # log as it comes.
        $results = @{}
        go test -mod=mod -count=1 -timeout 30m -json ./... 2>&1 | ForEach-Object {
            $line = $_.ToString()
            $event = $null
            if ($line.StartsWith('{')) {
                try { $event = $line | ConvertFrom-Json } catch { }
            }
            if (!$event) { Write-Host $line; return }
            if ($event.Action -eq 'output') {
                Write-Host -NoNewline $event.Output
            } elseif ($event.Test -and $event.Action -in 'pass', 'fail', 'skip') {
                $results["$($event.Package) $($event.Test)"] = $event.Action
            }
        }
        if ($LASTEXITCODE -ne 0) {
            Write-Host "go test failed in $example"
            $failed = 1
        }
        foreach ($result in $results.GetEnumerator()) {
            switch ($result.Value) {
                'pass' { $totals.Passed++ }
                'fail' { $totals.Failed++; $failedTests.Add($result.Key) }
                'skip' { $totals.Skipped++; $skippedTests.Add($result.Key) }
            }
        }
        Write-Host "$example`: $(@($results.Values | Where-Object { $_ -eq 'pass' }).Count) passed, $(@($results.Values | Where-Object { $_ -eq 'fail' }).Count) failed, $(@($results.Values | Where-Object { $_ -eq 'skip' }).Count) skipped"
    } finally {
        foreach ($setting in $Settings[$example].Keys) {
            Remove-Item "env:$setting" -ErrorAction SilentlyContinue
        }
        Pop-Location
    }
}

Write-Host "`nAll examples: $($totals.Passed) passed, $($totals.Failed) failed, $($totals.Skipped) skipped"
foreach ($test in $skippedTests | Sort-Object) { Write-Host "  skipped $test" }
foreach ($test in $failedTests | Sort-Object) { Write-Host "  failed $test" }
if ($totals.Passed + $totals.Failed -eq 0) {
    Write-Host "No test ran, so nothing was checked"
    $failed = 1
}
if ($totals.Failed) { $failed = 1 }
exit $failed
