# Tests for Update-SubmoduleForward in ci/submodules.ps1, with Pester 5.
#
#   Invoke-Pester ci/submodules.Tests.ps1
#
# ci/update-packages.ps1 moves the javascript-templates and derived-properties
# submodules to the head of their remotes, and copies their files into the
# packages. Each test lays out a throwaway remote with a main branch and an rc
# branch ahead of it, and a repository whose submodule is at one of them.

BeforeAll {
    . (Join-Path $PSScriptRoot 'submodules.ps1')

    # A submodule cloned from a local path needs the file protocol.
    $env:GIT_CONFIG_COUNT = '1'
    $env:GIT_CONFIG_KEY_0 = 'protocol.file.allow'
    $env:GIT_CONFIG_VALUE_0 = 'always'

    function Invoke-Git([string]$Directory) {
        git -C $Directory -c user.name=test -c user.email=test@example.com @args
        if ($LASTEXITCODE -ne 0) { throw "git $args failed in $Directory" }
    }

    function New-Commit([string]$Directory, [string]$Text) {
        Set-Content -Path (Join-Path $Directory 'script.yaml') -Value $Text
        Invoke-Git $Directory add script.yaml
        Invoke-Git $Directory commit --quiet -m $Text
        return (git -C $Directory rev-parse HEAD)
    }

    # A remote whose main holds one commit and whose rc holds another after
    # it, with main checked out, as the remote's default branch.
    function New-Remote {
        $remote = Join-Path $TestDrive ([Guid]::NewGuid().ToString('N'))
        $null = New-Item -ItemType Directory $remote
        Invoke-Git $remote init --quiet -b main
        $main = New-Commit $remote 'main'
        Invoke-Git $remote checkout --quiet -b rc
        $rc = New-Commit $remote 'rc'
        Invoke-Git $remote checkout --quiet main
        return @{ Path = $remote; Main = $main; Rc = $rc }
    }

    # A repository with the remote as its submodule 'scripts', at Commit.
    function New-Repository([hashtable]$Remote, [string]$Commit) {
        $repo = Join-Path $TestDrive ([Guid]::NewGuid().ToString('N'))
        $null = New-Item -ItemType Directory $repo
        Invoke-Git $repo init --quiet -b rc
        Invoke-Git $repo submodule add --quiet $Remote.Path scripts
        Invoke-Git (Join-Path $repo 'scripts') checkout --quiet $Commit
        Invoke-Git $repo add scripts
        Invoke-Git $repo commit --quiet -m 'Add the submodule'
        return $repo
    }

    function Get-SubmoduleCommit([string]$Repo) {
        return (git -C (Join-Path $Repo 'scripts') rev-parse HEAD)
    }
}

Describe 'Update-SubmoduleForward' {
    It 'leaves a submodule at a commit the remote head does not hold' {
        $remote = New-Remote
        $repo = New-Repository $remote $remote.Rc

        $said = Update-SubmoduleForward $repo 'scripts'

        Get-SubmoduleCommit $repo | Should -Be $remote.Rc
        $said | Should -BeLike '*stays where it is*'
    }

    It 'moves a submodule forward to the remote head that holds it' {
        $remote = New-Remote
        $repo = New-Repository $remote $remote.Main
        $ahead = New-Commit $remote.Path 'main again'

        Update-SubmoduleForward $repo 'scripts'

        Get-SubmoduleCommit $repo | Should -Be $ahead
    }

    It 'moves a submodule from rc once the remote head holds rc' {
        $remote = New-Remote
        $repo = New-Repository $remote $remote.Rc
        Invoke-Git $remote.Path merge --quiet --ff-only rc

        Update-SubmoduleForward $repo 'scripts'

        Get-SubmoduleCommit $repo | Should -Be $remote.Rc
    }
}
