# Shared by ci/update-packages.ps1, which dot-sources it.

# Moves the submodule at Path in the repository at Repo to the head of its
# remote's default branch, but only forward, where that head holds the commit
# the submodule is at. A submodule at a commit its remote's default branch
# doesn't hold yet, such as one from that repository's rc, stays where it is,
# so the copy of its files this repository commits doesn't go back to an
# older version.
function Update-SubmoduleForward([string]$Repo, [string]$Path) {
    git -C $Repo submodule update --init $Path
    $submodule = Join-Path $Repo $Path
    git -C $submodule fetch --quiet origin HEAD
    $current = git -C $submodule rev-parse HEAD
    $head = git -C $submodule rev-parse FETCH_HEAD
    $PSNativeCommandUseErrorActionPreference = $false
    git -C $submodule merge-base --is-ancestor $current $head
    $holds = $LASTEXITCODE -eq 0
    $PSNativeCommandUseErrorActionPreference = $true
    $global:LASTEXITCODE = 0
    if ($holds) {
        git -C $submodule checkout --quiet $head
    } else {
        Write-Output "$Path is at $current, which the head of its remote, $head, doesn't hold, so $Path stays where it is"
    }
}
