$ErrorActionPreference = 'Stop'

# Test launch commands without installing dependencies or starting real services.
$sourceScripts = $PSScriptRoot
$fixture = Join-Path ([IO.Path]::GetTempPath()) ('docflow scripts ' + [guid]::NewGuid())
$savedEnvironment = @{}
foreach ($key in @('PORT', 'GIN_MODE', 'NEXT_PUBLIC_API_URL', 'BACKEND_INTERNAL_URL', 'DOCFLOW_TEST_LOG')) {
    $savedEnvironment[$key] = [Environment]::GetEnvironmentVariable($key, 'Process')
}

function Assert($condition, $message) {
    if (-not $condition) { throw $message }
}

function Assert-Throws($action, $pattern) {
    $caught = $false
    try { & $action } catch {
        $caught = $true
        Assert ($_.Exception.Message -match $pattern) "Unexpected error: $_"
    }
    Assert $caught "Expected error matching: $pattern"
}

function npm.cmd {
    $global:docflowTestState.Calls.Add("npm $args|$PWD|$env:NEXT_PUBLIC_API_URL|$env:BACKEND_INTERNAL_URL")
    $global:LASTEXITCODE = $global:docflowTestState.ExitCode
}

function go.exe {
    $global:docflowTestState.Calls.Add("go $args|$PWD")
    $global:LASTEXITCODE = $global:docflowTestState.ExitCode
}

try {
    New-Item -ItemType Directory -Path "$fixture/scripts", "$fixture/backend", "$fixture/node_modules", "$fixture/.next", "$fixture/build" -Force | Out-Null
    Copy-Item -LiteralPath "$sourceScripts/start-frontend.ps1", "$sourceScripts/start-backend.ps1" -Destination "$fixture/scripts"
    Set-Content -LiteralPath "$fixture/.next/BUILD_ID" -Value 'test-build'
    $calls = [Collections.Generic.List[string]]::new()
    $global:docflowTestState = @{ Calls = $calls; ExitCode = 0 }
    $env:NEXT_PUBLIC_API_URL = 'https://stale.example'
    $env:BACKEND_INTERNAL_URL = 'http://stale.example'
    $originalDirectory = "$PWD"

    & "$fixture/scripts/start-frontend.ps1"
    Assert ($calls.Count -eq 2) 'Frontend should build, then start.'
    Assert ($calls[0] -eq "npm run build|$fixture|/backend|http://localhost:8080") 'Wrong build environment or directory.'
    Assert ($calls[1] -like 'npm run start -- --hostname 0.0.0.0 --port 3030|*') "Wrong default frontend port: $($calls[1])"
    Assert ($env:NEXT_PUBLIC_API_URL -eq 'https://stale.example') 'Frontend leaked API environment.'
    Assert ($env:BACKEND_INTERNAL_URL -eq 'http://stale.example') 'Frontend leaked backend environment.'
    Assert ("$PWD" -eq $originalDirectory) 'Frontend changed caller directory.'

    Remove-Item -LiteralPath "$fixture/node_modules"
    $calls.Clear()
    & "$fixture/scripts/start-frontend.ps1"
    Assert ($calls.Count -eq 3 -and $calls[0] -like 'npm ci|*') 'First run should install before build and start.'
    $global:docflowTestState.ExitCode = 7
    $calls.Clear()
    Assert-Throws { & "$fixture/scripts/start-frontend.ps1" } 'npm ci failed'
    Assert ($calls.Count -eq 1) 'Frontend continued after failed dependency installation.'
    $global:docflowTestState.ExitCode = 0
    New-Item -ItemType Directory -Path "$fixture/node_modules" | Out-Null

    $calls.Clear()
    & "$fixture/scripts/start-frontend.ps1" -Port 4040 -BackendUrl 'http://127.0.0.1:9090/' -SkipBuild
    Assert ($calls.Count -eq 1) 'SkipBuild should not build.'
    Assert ($calls[0] -eq "npm run start -- --hostname 0.0.0.0 --port 4040|$fixture|/backend|http://127.0.0.1:9090") 'Custom frontend options were not applied.'

    $global:docflowTestState.ExitCode = 7
    $calls.Clear()
    Assert-Throws { & "$fixture/scripts/start-frontend.ps1" } 'build failed'
    Assert ($calls.Count -eq 1) 'Frontend started after failed build.'
    Assert ($env:NEXT_PUBLIC_API_URL -eq 'https://stale.example') 'Failed build leaked environment.'
    $global:docflowTestState.ExitCode = 0
    Remove-Item -LiteralPath "$fixture/.next/BUILD_ID"
    Assert-Throws { & "$fixture/scripts/start-frontend.ps1" -SkipBuild } 'build'
    Assert-Throws { & "$fixture/scripts/start-frontend.ps1" -Port 0 } 'Port'
    Assert-Throws { & "$fixture/scripts/start-frontend.ps1" -BackendUrl 'file:///C:/secret' } 'BackendUrl'

    # A tiny native fixture verifies environment and working directory at process launch.
    $env:DOCFLOW_TEST_LOG = "$fixture/backend-launch.txt"
    Add-Type -OutputAssembly "$fixture/build/docflow-api.exe" -OutputType ConsoleApplication -TypeDefinition @'
using System;
using System.IO;
class BackendFixture {
    static void Main() {
        File.WriteAllText(Environment.GetEnvironmentVariable("DOCFLOW_TEST_LOG"),
            "api|" + Directory.GetCurrentDirectory() + "|" +
            Environment.GetEnvironmentVariable("PORT") + "|" +
            Environment.GetEnvironmentVariable("GIN_MODE"));
    }
}
'@
    $env:PORT = '7777'
    $env:GIN_MODE = 'debug'
    $calls.Clear()
    & "$fixture/scripts/start-backend.ps1"
    Assert ($calls.Count -eq 1) 'Backend should build once.'
    Assert ($calls[0] -eq "go build -o $fixture\build\docflow-api.exe ./cmd/server|$fixture\backend") 'Wrong Go build command or directory.'
    Assert ((Get-Content -LiteralPath $env:DOCFLOW_TEST_LOG -Raw) -eq "api|$fixture\backend|8080|release") 'Wrong backend defaults.'
    Assert ($env:PORT -eq '7777' -and $env:GIN_MODE -eq 'debug') 'Backend leaked environment.'
    Assert ("$PWD" -eq $originalDirectory) 'Backend changed caller directory.'

    $calls.Clear()
    & "$fixture/scripts/start-backend.ps1" -Port 9090 -SkipBuild
    Assert ($calls.Count -eq 0) 'Backend SkipBuild should not build.'
    Assert ((Get-Content -LiteralPath $env:DOCFLOW_TEST_LOG -Raw) -eq "api|$fixture\backend|9090|release") 'Wrong custom backend port.'
    $global:docflowTestState.ExitCode = 7
    $calls.Clear()
    Remove-Item -LiteralPath $env:DOCFLOW_TEST_LOG
    Assert-Throws { & "$fixture/scripts/start-backend.ps1" } 'build failed'
    Assert ($calls.Count -eq 1) 'Backend started after failed build.'
    Assert (-not (Test-Path -LiteralPath $env:DOCFLOW_TEST_LOG)) 'Backend launched after failed build.'
    Assert ($env:PORT -eq '7777') 'Failed backend build leaked port.'
    $global:docflowTestState.ExitCode = 0
    Remove-Item -LiteralPath "$fixture/build/docflow-api.exe"
    Assert-Throws { & "$fixture/scripts/start-backend.ps1" -SkipBuild } 'build'
    Assert-Throws { & "$fixture/scripts/start-backend.ps1" -Port 65536 } 'Port'
    Write-Output 'START_SERVICES_OK'
} finally {
    Remove-Variable -Name docflowTestState -Scope Global -ErrorAction SilentlyContinue
    foreach ($key in $savedEnvironment.Keys) {
        [Environment]::SetEnvironmentVariable($key, $savedEnvironment[$key], 'Process')
    }
    # Delete only the unique temporary fixture created by this test.
    $resolvedFixture = [IO.Path]::GetFullPath($fixture)
    $temporaryRoot = [IO.Path]::GetFullPath([IO.Path]::GetTempPath())
    if (-not $resolvedFixture.StartsWith($temporaryRoot, [StringComparison]::OrdinalIgnoreCase)) {
        throw 'Fixture escaped the temporary directory.'
    }
    Remove-Item -LiteralPath $resolvedFixture -Recurse -Force
}
