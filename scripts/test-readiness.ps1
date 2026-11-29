$ErrorActionPreference = 'Stop'
$fixture = Join-Path ([IO.Path]::GetTempPath()) ('docflow readiness ' + [guid]::NewGuid())
$originalDirectory = "$PWD"
$global:docflowReadinessTest = @{ ExitCode = 0; DatabaseExitCode = 0; Calls = [Collections.Generic.List[string]]::new() }
$previousDsn = $env:DB_DSN
$env:DB_DSN = $null

function node.exe { $global:LASTEXITCODE = 0; 'v22.0.0' }
function npm.cmd { $global:LASTEXITCODE = 0; '10.0.0' }
function go.exe {
    $global:docflowReadinessTest.Calls.Add("$args|$PWD")
    $global:LASTEXITCODE = $global:docflowReadinessTest.ExitCode
    if ($args[0] -eq 'version') { 'go version go1.27.0 windows/amd64' }
    else {
        $global:LASTEXITCODE = $global:docflowReadinessTest.DatabaseExitCode
        if ($global:LASTEXITCODE -eq 0) { 'DATABASE_OK' }
    }
}
function Assert($condition, $message) { if (-not $condition) { throw $message } }
function Assert-Throws($action, $pattern) {
    $caught = $false
    try { & $action | Out-Null } catch {
        $caught = $true
        Assert ($_.Exception.Message -match $pattern) "Unexpected error: $_"
    }
    Assert $caught "Expected failure: $pattern"
}

try {
    New-Item -ItemType Directory -Path "$fixture/scripts", "$fixture/backend" -Force | Out-Null
    Copy-Item -LiteralPath "$PSScriptRoot/check-readiness.ps1" -Destination "$fixture/scripts"
    Set-Content -LiteralPath "$fixture/backend/go.mod" -Value "module fixture`ngo 1.27"
    Set-Content -LiteralPath "$fixture/package-lock.json" -Value '{"packages":{"node_modules/next":{"engines":{"node":">=20.9.0"}}}}'
    Set-Content -LiteralPath "$fixture/.env.local" -Value 'DB_DSN=user:secret@tcp(localhost:3306)/docflow'

    # Use ephemeral ports so tests never depend on frontend/backend defaults being free.
    $portProbe = [Net.Sockets.TcpListener]::new([Net.IPAddress]::Any, 0)
    $portProbe.Start()
    $firstPort = $portProbe.LocalEndpoint.Port
    $portProbe.Stop()
    $portProbe.Start()
    $secondPort = $portProbe.LocalEndpoint.Port
    $portProbe.Stop()
    Assert ($firstPort -ne $secondPort) 'Expected two different test ports.'

    $result = & "$fixture/scripts/check-readiness.ps1" -FrontendPort $firstPort -BackendPort $secondPort
    Assert ($result -contains 'READINESS_OK') 'Readiness did not pass.'
    Assert ($global:docflowReadinessTest.Calls -contains "run . --check-db|$fixture\backend") 'Database check must run from backend.'
    Assert ("$PWD" -eq $originalDirectory) 'Readiness changed caller directory.'

    $global:docflowReadinessTest.DatabaseExitCode = 1
    Assert-Throws { & "$fixture/scripts/check-readiness.ps1" -FrontendPort $firstPort -BackendPort $secondPort } 'Database check failed'
    Assert ("$PWD" -eq $originalDirectory) 'Failed database check changed caller directory.'
    $global:docflowReadinessTest.DatabaseExitCode = 0
    Remove-Item -LiteralPath "$fixture/.env.local"
    Assert-Throws { & "$fixture/scripts/check-readiness.ps1" -FrontendPort $firstPort -BackendPort $secondPort } 'DB_DSN'
    Set-Content -LiteralPath "$fixture/backend/.env.local" -Value 'DB_DSN=user:secret@tcp(localhost:3306)/docflow'
    $result = & "$fixture/scripts/check-readiness.ps1" -FrontendPort $firstPort -BackendPort $secondPort
    Assert ($result -contains 'READINESS_OK') 'Backend environment fallback should be accepted.'

    Assert-Throws { & "$fixture/scripts/check-readiness.ps1" -FrontendPort $firstPort -BackendPort $firstPort } 'different'
    $portProbe.Start()
    try {
        Assert-Throws { & "$fixture/scripts/check-readiness.ps1" -FrontendPort $portProbe.LocalEndpoint.Port -BackendPort $firstPort } 'in use'
    } finally { $portProbe.Stop() }

    $global:docflowReadinessTest.ExitCode = 1
    Assert-Throws { & "$fixture/scripts/check-readiness.ps1" -FrontendPort $firstPort -BackendPort $secondPort } 'Go'
    $global:docflowReadinessTest.ExitCode = 0
    Set-Content -LiteralPath "$fixture/backend/go.mod" -Value "module fixture`ngo 1.28"
    Assert-Throws { & "$fixture/scripts/check-readiness.ps1" -FrontendPort $firstPort -BackendPort $secondPort } 'Go'
    Write-Output 'READINESS_TESTS_OK'
} finally {
    $env:DB_DSN = $previousDsn
    Remove-Variable -Name docflowReadinessTest -Scope Global -ErrorAction SilentlyContinue
    $resolvedFixture = [IO.Path]::GetFullPath($fixture)
    $temporaryRoot = [IO.Path]::GetFullPath([IO.Path]::GetTempPath())
    if (-not $resolvedFixture.StartsWith($temporaryRoot, [StringComparison]::OrdinalIgnoreCase)) {
        throw 'Fixture escaped the temporary directory.'
    }
    Remove-Item -LiteralPath $resolvedFixture -Recurse -Force
}
