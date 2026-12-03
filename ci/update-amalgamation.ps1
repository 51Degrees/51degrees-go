<#
.SYNOPSIS
Generates the C sources each Go engine compiles from the cxx submodule.

.DESCRIPTION
cgo compiles the C files in a package's own folder, and a Go module holds only
its own folder, so each engine carries the 51degrees-cxx sources it needs as one
amalgamated .c file and one .h file, made by ci/amalgamate.awk. Each file starts
with the cxx commit it was made from, and its release when the commit is one.

With -Check, nothing is written, and the script fails if a committed file
differs from what it would generate. Line endings are not compared.

The generated files keep the line endings of the cxx files they are made
from, so on Windows check cxx out with core.autocrlf set to false. Without
-Check the script stops before writing anything if Git added carriage returns
to cxx files as it checked them out, and says how to write those files again.

Needs awk. On Windows the awk Git for Windows provides is used when it is
installed, and otherwise the first awk on the path.

.EXAMPLE
./ci/update-amalgamation.ps1
#>
param (
    [switch]$Check
)
$ErrorActionPreference = "Stop"
$PSNativeCommandUseErrorActionPreference = $true

$root = (Resolve-Path (Join-Path $PSScriptRoot "..")).Path
$src = "cxx/src"

# BINMODE below is set for the awk Git for Windows provides.
$awk = $IsWindows ? "$env:ProgramFiles/Git/usr/bin/awk.exe" : $null
if (!$awk -or !(Test-Path $awk)) {
    $awk = (Get-Command awk -ErrorAction SilentlyContinue).Source
}
if (!$awk -or !(Test-Path $awk)) { throw "awk was not found" }

# The same order on every platform.
function Get-Sources([string]$Pattern) {
    $files = [string[]]@(Get-ChildItem -Path (Join-Path $root $Pattern) -File |
        ForEach-Object { [System.IO.Path]::GetRelativePath($root, $_.FullName) -replace '\\', '/' })
    [Array]::Sort($files, [StringComparer]::Ordinal)
    return $files
}

$outputs = [ordered]@{
    'device-detection/dd/device-detection-cxx.c' =
        (Get-Sources "$src/common/*.c") + (Get-Sources "$src/dd/*.c") + (Get-Sources "$src/dd/hash/*.c")
    'device-detection/dd/device-detection-cxx.h' =
        @("$src/dd/hash/fiftyone.h", "$src/dd/hash/hash.h", "$src/common/fiftyone.h")
    'ip-intelligence/ipi_interop/ip-intelligence-cxx.c' =
        (Get-Sources "$src/common/*.c") + (Get-Sources "$src/ipi/graph/*.c") + (Get-Sources "$src/ipi/*.c")
    'ip-intelligence/ipi_interop/ip-intelligence-cxx.h' =
        @("$src/ipi/fiftyone.h", "$src/ipi/graph/graph.h")
}

# A shallow clone has the tag on its own commit but not the history before it,
# so only a tag on the commit itself is named, to give the same header in every
# clone.
$commit = git -C (Join-Path $root cxx) rev-parse HEAD
$release = git -C (Join-Path $root cxx) tag --points-at HEAD |
    Where-Object { $_ -match '^\d+\.\d+\.\d+$' } | Select-Object -First 1
$version = if ($release) { "$release ($commit)" } else { $commit }
$header = "/* Generated from 51degrees-cxx $version by ci/update-amalgamation.ps1. Do not edit by hand. */"

# The generated files keep the line endings of the cxx files, so files Git
# added carriage returns to would give a carriage return on every line. -Check
# ignores line endings, so only writing is stopped.
if (!$Check) {
    $converted = @(git -C (Join-Path $root cxx) ls-files --eol -- src |
        Where-Object { $_ -match '^i/lf\s+w/(crlf|mixed)' })
    if ($converted) {
        throw ("Git added carriage returns to $($converted.Count) cxx files as it " +
            "checked them out. Set core.autocrlf to false in cxx, then run " +
            "'git -C cxx rm --cached -r -q .' and 'git -C cxx reset --hard' to " +
            "write them again, which discards any uncommitted change in cxx.")
    }
}

$stale = @()
Push-Location $root
try {
    foreach ($output in $outputs.Keys) {
        $generated = [System.IO.Path]::GetTempFileName()
        try {
            # BINMODE=3 stops Git for Windows' awk removing carriage returns
            # as it reads. awk on Linux and macOS has no text mode, so the
            # setting changes nothing there.
            & $awk -v BINMODE=3 -f ci/amalgamate.awk @($outputs[$output]) > $generated
            $text = $header + "`n" + [System.IO.File]::ReadAllText($generated)
        } finally {
            Remove-Item $generated
        }
        if ($Check) {
            $committed = [System.IO.File]::ReadAllText((Join-Path $root $output))
            if (($committed -replace "`r", '') -cne ($text -replace "`r", '')) {
                $stale += $output
            }
        } else {
            [System.IO.File]::WriteAllText((Join-Path $root $output), $text)
            Write-Host "Generated $output"
        }
    }
} finally {
    Pop-Location
}

if ($stale) {
    throw "Not generated from cxx $version, run ci/update-amalgamation.ps1: $($stale -join ', ')"
}
if ($Check) {
    Write-Host "The amalgamated sources match cxx $version"
}
