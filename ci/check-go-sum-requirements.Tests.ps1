# Tests for ci/check-go-sum-requirements.ps1 and Get-MissingGoSumRequirements.
#
# Each case builds a small git repository under TestDrive, with a module whose
# go.mod requires one of this repository's own modules, a go.sum that does or
# does not hold its checksum, and the release tags the case needs, then runs the
# guard in a new pwsh process and checks how it ends. The guard dot-sources the
# real ci/products.ps1, so the library names come from ci/packages.json.

BeforeAll {
    $script:Script = Join-Path $PSScriptRoot 'check-go-sum-requirements.ps1'
    $script:Pwsh = (Get-Process -Id $PID).Path
    $script:Common = 'github.com/51Degrees/51degrees-go/common/v4'

    # A repository with one module, 'device-detection', requiring common at
    # $Require. Its go.sum holds common's two checksum lines only when $WithSum.
    # A tag is made for each name in $Tags. The module source is committed, as
    # the guard reads the modules from git.
    function New-Fixture {
        param([string]$Name, [string]$Require, [bool]$WithSum, [string[]]$Tags)
        $repo = Join-Path $TestDrive $Name
        $module = Join-Path $repo 'device-detection'
        New-Item -ItemType Directory $module -Force | Out-Null
        Set-Content -LiteralPath (Join-Path $module 'go.mod') @"
module github.com/51Degrees/51degrees-go/device-detection/v4

go 1.22

require $script:Common $Require
"@
        $sum = if ($WithSum) {
            @("$script:Common $Require h1:AAAA=", "$script:Common $Require/go.mod h1:BBBB=")
        } else { @() }
        Set-Content -LiteralPath (Join-Path $module 'go.sum') ($sum -join "`n")

        git -C $repo init --quiet
        git -C $repo -c user.email=t@t -c user.name=t add -A
        git -C $repo -c user.email=t@t -c user.name=t commit --quiet -m fixture
        foreach ($tag in $Tags) { git -C $repo tag $tag }
        $repo
    }

    function Invoke-Guard([string]$Repo) {
        # A non-zero exit from the guard is the result under test, not an error
        # to throw on, whichever way the caller's shell sets this preference.
        $PSNativeCommandUseErrorActionPreference = $false
        $out = & $script:Pwsh -NoProfile -File $script:Script -RepoName $Repo 2>&1 |
            ForEach-Object { "$_" }
        [pscustomobject]@{ Code = $LASTEXITCODE; Output = $out -join "`n" }
    }
}

Describe 'check-go-sum-requirements.ps1' {

    It 'finds a go.sum missing a tagged requirement' {
        $repo = New-Fixture -Name 'gap' -Require 'v4.6.2' -WithSum $false -Tags @('common/v4.6.2')
        $result = Invoke-Guard $repo
        $result.Code | Should -Be 1
        $result.Output | Should -Match "device-detection/go.sum does not hold the checksum of $([regex]::Escape($script:Common))@v4.6.2"
    }

    It 'passes a tree whose go.sum holds every tagged requirement' {
        $repo = New-Fixture -Name 'pass' -Require 'v4.6.2' -WithSum $true -Tags @('common/v4.6.2')
        $result = Invoke-Guard $repo
        $result.Code | Should -Be 0
        $result.Output | Should -Match 'Every module.s go.sum holds the checksums'
    }

    It 'skips a requirement whose version has no tag yet' {
        # The required version is unreleased (no tag), so it is replaced by a
        # folder in the build and needs no checksum. Another tag is present, so
        # the no-tags guard does not fire.
        $repo = New-Fixture -Name 'untagged' -Require 'v4.9.9' -WithSum $false -Tags @('common/v4.6.2')
        $result = Invoke-Guard $repo
        $result.Code | Should -Be 0
        $result.Output | Should -Match 'Every module.s go.sum holds the checksums'
    }

    It 'refuses a checkout with no release tags' {
        $repo = New-Fixture -Name 'no-tags' -Require 'v4.6.2' -WithSum $false -Tags @()
        $result = Invoke-Guard $repo
        $result.Code | Should -Be 1
        $result.Output | Should -Match 'No module release tags are checked out'
    }
}
