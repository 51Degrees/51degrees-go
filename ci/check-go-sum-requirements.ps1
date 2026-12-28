param (
    [Parameter(Mandatory)][string]$RepoName
)
$ErrorActionPreference = "Stop"
$PSNativeCommandUseErrorActionPreference = $true
. (Join-Path $PSScriptRoot 'products.ps1')

# Every module's go.sum must hold the checksums of its requirements on this
# repository's own modules at a tagged version, or a build without the
# workspace fails with "missing go.sum entry" when it downloads that module
# from its tag. The release records them as it raises a requirement (go mod
# tidy does), so a gap here is a go.mod changed without its go.sum, by hand or
# by a step that did not tidy. This runs on every pull request and at the start
# of a publish, so such a gap never lands on rc or reaches a release.

$repoRoot = (Resolve-Path $RepoName).Path

# A checkout without the release tags would report every requirement as
# unreleased and pass without checking anything, so refuse that rather than pass
# in the dark.
$tags = @(git -C $RepoName tag --list)
if (!($tags | Where-Object { $_ -match '/v\d+\.\d+\.\d+$' })) {
    throw "No module release tags are checked out, so the go.sum check would " +
        "pass without testing anything. Check out with the tags (fetch-depth 0)."
}

$folders = @(git -C $RepoName ls-files '*go.mod') | ForEach-Object { $_ -replace '/?go\.mod$', '' }
$problems = [Collections.Generic.List[string]]::new()
foreach ($folder in $folders) {
    foreach ($missing in Get-MissingGoSumRequirements $repoRoot $folder) {
        $problems.Add("$folder/go.sum does not hold the checksum of $missing")
    }
}

if ($problems.Count -gt 0) {
    foreach ($problem in $problems) {
        Write-Host "::error::$problem"
    }
    throw "$($problems.Count) go.sum file(s) lack the checksum of a tagged " +
        "requirement on this repository's own modules. In each module's folder, " +
        "with GOWORK=off, run 'go mod tidy' (or 'go mod download <path>@<version>' " +
        "for the ones named above) and commit the go.sum."
}

Write-Output "Every module's go.sum holds the checksums of its tagged requirements on this repository's own modules."
