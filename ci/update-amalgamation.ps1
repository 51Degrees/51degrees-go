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
-Check the script stops before writing anything if the line endings of a cxx
file differ from those Git stores, as they do when Git adds carriage returns
on checkout, and says how to write those files again.

Needs awk and PowerShell 7.4 or later. On Windows the awk installed with git
is used when there is one, and otherwise the first awk on the path.

.EXAMPLE
./ci/update-amalgamation.ps1
#>
# 7.4 is the first version whose > keeps the bytes of awk's output.
#Requires -Version 7.4
param (
    [switch]$Check
)
$ErrorActionPreference = "Stop"
$PSNativeCommandUseErrorActionPreference = $true

$root = (Resolve-Path (Join-Path $PSScriptRoot "..")).Path
$src = "cxx/src"

# BINMODE below is set for the awk installed with Git for Windows, which is
# three folders above git's exec path.
$awk = $null
if ($IsWindows) {
    $gitRoot = Split-Path (Split-Path (Split-Path (git --exec-path)))
    $awk = Join-Path $gitRoot "usr/bin/awk.exe"
}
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

# The generated files keep the line endings of the cxx files, so a cxx file
# whose line endings differ from those Git stores would change them, on nearly
# every line when Git adds carriage returns on checkout. -Check ignores line
# endings, so only writing is stopped.
if (!$Check) {
    $cxx = Join-Path $root cxx
    $changed = @(git -C $cxx ls-files --eol -- src |
        Where-Object { $_ -match '^i/(\S+)\s+w/(\S+)' -and $Matches[1] -ne $Matches[2] } |
        ForEach-Object { ($_ -split "`t", 2)[1] })
    if ($changed) {
        $files = $changed.Count -eq 1 ? "1 cxx file" : "$($changed.Count) cxx files"
        throw ("The line endings of $files differ from those Git stores, for example " +
            "$($changed[0]). To write the files again, which discards any " +
            "uncommitted change in cxx, run 'git -C `"$cxx`" config core.autocrlf false', " +
            "then 'git -C `"$cxx`" rm --cached -r -q .', then 'git -C `"$cxx`" reset --hard'.")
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
