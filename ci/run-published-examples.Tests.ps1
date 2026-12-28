# Tests for ci/run-published-examples.ps1.
#
# Each case runs the script in a new pwsh process against a folder made to look
# like the checkout the workflow makes. The first cases end before the script
# asks the Go proxy or runs go. The cases on release tags make a repository with
# tags for the checkout to fetch from, name the version so the proxy is not
# asked, and turn the proxy off, so no case needs the network or a build.

BeforeAll {
    $script:Script = Join-Path $PSScriptRoot 'run-published-examples.ps1'
    $script:Pwsh = (Get-Process -Id $PID).Path
    $script:Assets = @(
        '51Degrees-LiteV4.1.hash'
        '20000 Evidence Records.yml'
        '51Degrees-LiteIpiV41.ipi'
        '51Degrees-IPIV4AsnIpiV41.ipi'
        'ip-intelligence-evidence.yml'
    )

    function New-Checkout([string]$Name, [string[]]$Assets) {
        $root = Join-Path $TestDrive $Name
        New-Item -ItemType Directory (Join-Path $root 'examples/device-detection') -Force | Out-Null
        $assetFolder = Join-Path $root 'assets'
        New-Item -ItemType Directory $assetFolder -Force | Out-Null
        foreach ($asset in $Assets) {
            Set-Content -LiteralPath (Join-Path $assetFolder $asset) -Value 'data'
        }
        $root
    }

    # Runs git in a folder and fails the case when git fails.
    function Invoke-TestGit([string]$Folder, [string[]]$Arguments) {
        $output = git -C $Folder -c user.name=test -c user.email=test@example.com `
            -c commit.gpgsign=false -c tag.gpgsign=false @Arguments 2>&1
        if ($LASTEXITCODE -ne 0) { throw "git $Arguments failed: $output" }
    }

    # A checkout whose origin holds the release tags given, each on a commit of
    # its own, in the order given. The device-detection examples use two
    # modules, device-detection and common. Each tag's copy of the examples
    # holds the text given for it, and the checkout's copy holds 'checkout'.
    # The tags are an ordered dictionary, as a hashtable would not keep the
    # order they are made in.
    function New-TaggedCheckout([string]$Name, [System.Collections.Specialized.OrderedDictionary]$Tags) {
        $origin = Join-Path $TestDrive "$Name-origin"
        $examples = Join-Path $origin 'examples/device-detection'
        New-Item -ItemType Directory $examples -Force | Out-Null
        Set-Content (Join-Path $examples 'go.mod') @(
            'module github.com/51Degrees/51degrees-go/examples/device-detection'
            'go 1.22'
            'require github.com/51Degrees/51degrees-go/device-detection/v4 v4.0.0'
            'require github.com/51Degrees/51degrees-go/common/v4 v4.0.0'
        )
        Invoke-TestGit $origin 'init', '--quiet'
        foreach ($tag in $Tags.Keys) {
            Set-Content (Join-Path $examples 'copy.txt') $Tags[$tag]
            Invoke-TestGit $origin 'add', '.'
            Invoke-TestGit $origin 'commit', '--quiet', '--allow-empty', '-m', $tag
            Invoke-TestGit $origin 'tag', $tag
        }
        Set-Content (Join-Path $examples 'copy.txt') 'checkout'
        Invoke-TestGit $origin 'add', '.'
        Invoke-TestGit $origin 'commit', '--quiet', '-m', 'checkout'

        # The checkout has no tags, as the one the workflow makes has none.
        $root = Join-Path $TestDrive $Name
        git clone --quiet --no-tags $origin $root 2>&1 | Out-Null
        $assetFolder = Join-Path $root 'assets'
        New-Item -ItemType Directory $assetFolder -Force | Out-Null
        foreach ($asset in $script:Assets) {
            Set-Content -LiteralPath (Join-Path $assetFolder $asset) -Value 'data'
        }
        $root
    }

    function Invoke-Script([string]$Root, [string[]]$Arguments = @(), [string]$Key = '', [string]$Version = '') {
        $savedKey = $env:_51DEGREES_RESOURCE_KEY_BESPOKE
        $savedVersion = $env:_51DEGREES_PACKAGE_VERSION
        $savedProxy = $env:GOPROXY
        $env:_51DEGREES_RESOURCE_KEY_BESPOKE = $Key
        $env:_51DEGREES_PACKAGE_VERSION = $Version
        # No case may download a module.
        $env:GOPROXY = 'off'
        try {
            $output = & $script:Pwsh -NoProfile -File $script:Script -Root $Root `
                -Assets (Join-Path $Root 'assets') -Stage (Join-Path $Root 'stage') `
                @Arguments 2>&1 | ForEach-Object { "$_" }
            [pscustomobject]@{ Code = $LASTEXITCODE; Output = $output -join "`n" }
        } finally {
            $env:_51DEGREES_RESOURCE_KEY_BESPOKE = $savedKey
            $env:_51DEGREES_PACKAGE_VERSION = $savedVersion
            $env:GOPROXY = $savedProxy
        }
    }
}

Describe 'run-published-examples.ps1' {

    It 'fails when the source of a module is in the checkout' {
        $root = New-Checkout 'source' $script:Assets
        New-Item -ItemType Directory (Join-Path $root 'pipeline') | Out-Null
        Set-Content (Join-Path $root 'pipeline/go.mod') 'module x'
        $result = Invoke-Script $root -Key 'a-key'
        $result.Code | Should -Be 1
        $result.Output | Should -Match 'The source of pipeline is in the checkout'
    }

    It 'fails when a free data file was not fetched' {
        $root = New-Checkout 'no-data' ($script:Assets | Select-Object -Skip 1)
        $result = Invoke-Script $root -Key 'a-key'
        $result.Code | Should -Be 1
        $result.Output | Should -Match "The free data file '51Degrees-LiteV4.1.hash' was not fetched"
    }

    It 'fails without the resource key' {
        $root = New-Checkout 'no-key' $script:Assets
        $result = Invoke-Script $root
        $result.Code | Should -Be 1
        $result.Output | Should -Match '_51DEGREES_RESOURCE_KEY_BESPOKE is not available'
    }

    It 'rejects a version that is not three numbers' {
        $root = New-Checkout 'bad-version' $script:Assets
        $result = Invoke-Script $root -Key 'a-key' -Version 'latest'
        $result.Code | Should -Be 1
        $result.Output | Should -Match "'latest' is not a version such as 4.6.2"
    }

    It 'puts each free data file in the stage, where the tests look for it' {
        $root = New-Checkout 'placed' $script:Assets
        Invoke-Script $root | Out-Null
        foreach ($path in 'cxx/data/device-detection/51Degrees-LiteV4.1.hash',
            'cxx/data/device-detection/20000 Evidence Records.yml',
            'cxx/data/ip-intelligence/51Degrees-LiteV41.ipi',
            'cxx/data/ip-intelligence/51Degrees-IPIV4AsnIpiV41.ipi',
            'cxx/data/ip-intelligence/evidence.yml') {
            Join-Path $root 'stage' $path | Should -Exist
            Join-Path $root $path | Should -Not -Exist
        }
    }

    It 'takes the examples from the release tags, not the checkout' {
        $root = New-TaggedCheckout 'tags' ([ordered]@{
            'device-detection/v4.6.2' = 'released'
            'common/v4.6.2' = 'released'
        })
        $result = Invoke-Script $root -Key 'a-key' -Version '4.6.2' -Arguments '-Products', 'device-detection'
        $result.Output | Should -Match 'Examples from the release tag device-detection/v4.6.2'
        Get-Content (Join-Path $root 'stage/examples/device-detection/copy.txt') | Should -Be 'released'
        Get-Content (Join-Path $root 'examples/device-detection/copy.txt') | Should -Be 'checkout'
        # The module has no Go files, so the run goes on to fail with no test
        # run, which is not what this case is about.
    }

    It 'leaves the checkout as it was' {
        $root = New-TaggedCheckout 'untouched' ([ordered]@{
            'device-detection/v4.6.2' = 'released'
            'common/v4.6.2' = 'released'
        })
        $before = git -C $root rev-list --count HEAD
        Invoke-Script $root -Key 'a-key' -Version '4.6.2' -Arguments '-Products', 'device-detection' | Out-Null
        git -C $root tag | Should -BeNullOrEmpty
        git -C $root rev-list --count HEAD | Should -Be $before
        git -C $root rev-parse --is-shallow-repository | Should -Be 'false'
        git -C $root status --porcelain --untracked-files=no | Should -BeNullOrEmpty
    }

    It 'takes the examples from the checkout when asked' {
        $root = New-TaggedCheckout 'checkout' ([ordered]@{
            'device-detection/v4.6.2' = 'released'
            'common/v4.6.2' = 'released'
        })
        $result = Invoke-Script $root -Key 'a-key' -Version '4.6.2' `
            -Arguments '-Products', 'device-detection', '-FromCheckout'
        $result.Output | Should -Match 'Examples from the checkout'
        Get-Content (Join-Path $root 'stage/examples/device-detection/copy.txt') | Should -Be 'checkout'
    }

    It 'takes the newest copy when the release tags hold different ones' {
        # A publish that released common alone, after one that released both.
        $root = New-TaggedCheckout 'differ' ([ordered]@{
            'device-detection/v4.6.2' = 'older'
            'common/v4.6.2' = 'newer'
        })
        $result = Invoke-Script $root -Key 'a-key' -Version '4.6.2' -Arguments '-Products', 'device-detection'
        $result.Output | Should -Match 'hold different copies of examples/device-detection. Testing the newest, from common/v4.6.2'
        Get-Content (Join-Path $root 'stage/examples/device-detection/copy.txt') | Should -Be 'newer'
    }

    It 'fails when the release tags hold different copies and none is the newest' {
        $root = New-TaggedCheckout 'apart' ([ordered]@{
            'device-detection/v4.6.2' = 'one'
        })
        # A tag on a branch of its own, so neither tag comes after the other.
        $origin = Join-Path $TestDrive 'apart-origin'
        Invoke-TestGit $origin 'checkout', '--quiet', '--orphan', 'side'
        Set-Content (Join-Path $origin 'examples/device-detection/copy.txt') 'another'
        Invoke-TestGit $origin 'add', '.'
        Invoke-TestGit $origin 'commit', '--quiet', '-m', 'side'
        Invoke-TestGit $origin 'tag', 'common/v4.6.2'
        $result = Invoke-Script $root -Key 'a-key' -Version '4.6.2' -Arguments '-Products', 'device-detection'
        $result.Code | Should -Be 1
        $result.Output | Should -Match 'hold different copies of examples/device-detection, and none is the newest'
        Join-Path $root 'stage/examples/device-detection' | Should -Not -Exist
    }

    It 'fails when a release tag is missing' {
        $root = New-TaggedCheckout 'no-tag' ([ordered]@{
            'device-detection/v4.6.2' = 'released'
        })
        $result = Invoke-Script $root -Key 'a-key' -Version '4.6.2' -Arguments '-Products', 'device-detection'
        $result.Code | Should -Be 1
        $result.Output | Should -Match 'The release tag common/v4.6.2 could not be fetched'
        Join-Path $root 'stage/examples/device-detection' | Should -Not -Exist
    }

    It 'fails for a product no release tag holds, and names -FromCheckout' {
        $root = New-TaggedCheckout 'new-product' ([ordered]@{
            'device-detection/v4.6.2' = 'released'
            'common/v4.6.2' = 'released'
        })
        $new = Join-Path $root 'examples/new-product'
        Copy-Item (Join-Path $root 'examples/device-detection') $new -Recurse
        $result = Invoke-Script $root -Key 'a-key' -Version '4.6.2' -Arguments '-Products', 'new-product'
        $result.Code | Should -Be 1
        $result.Output | Should -Match 'holds examples/new-product. A product not yet released can be tested only with -FromCheckout'
    }

    It 'fails for a product that uses none of the modules' {
        $root = New-TaggedCheckout 'no-modules' ([ordered]@{
            'device-detection/v4.6.2' = 'released'
            'common/v4.6.2' = 'released'
        })
        $result = Invoke-Script $root -Key 'a-key' -Version '4.6.2' -Arguments '-Products', 'missing'
        $result.Code | Should -Be 1
        $result.Output | Should -Match "examples/missing requires none of this repository's modules"
    }

    It 'empties a stage an earlier run made' {
        $root = New-Checkout 'emptied' $script:Assets
        Invoke-Script $root | Out-Null
        New-Item -ItemType Directory (Join-Path $root 'stage/examples/earlier') -Force | Out-Null
        Invoke-Script $root | Out-Null
        Join-Path $root 'stage/examples/earlier' | Should -Not -Exist
    }

    It 'refuses a stage that holds files it did not put there' {
        $root = New-Checkout 'kept' $script:Assets
        New-Item -ItemType Directory (Join-Path $root 'stage') -Force | Out-Null
        Set-Content (Join-Path $root 'stage/keep.txt') 'keep'
        $result = Invoke-Script $root -Key 'a-key'
        $result.Code | Should -Be 1
        $result.Output | Should -Match 'holds files this script did not put there'
        Join-Path $root 'stage/keep.txt' | Should -Exist
    }
}
