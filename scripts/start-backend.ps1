[CmdletBinding()]
param(
    [ValidateRange(1, 65535)]
    [int]$Port = 8080,

    [switch]$SkipBuild
)

$ErrorActionPreference = 'Stop'
$projectRoot = Split-Path -Parent $PSScriptRoot
$buildDirectory = Join-Path $projectRoot 'build'
$executable = Join-Path $buildDirectory 'docflow-api.exe'
$previousPort = $env:PORT
$previousGinMode = $env:GIN_MODE

Push-Location -LiteralPath (Join-Path $projectRoot 'backend')
try {
    $env:PORT = "$Port"
    $env:GIN_MODE = 'release'

    if (-not $SkipBuild) {
        if (-not (Get-Command go.exe -ErrorAction SilentlyContinue)) {
            throw 'Install Go matching backend/go.mod and add it to PATH first.'
        }
        New-Item -ItemType Directory -Path $buildDirectory -Force | Out-Null
        & go.exe build -o $executable ./cmd/server
        if ($LASTEXITCODE -ne 0) { throw "Backend build failed (exit $LASTEXITCODE)." }
    }
    if (-not (Test-Path -LiteralPath $executable)) {
        throw 'No backend build found. Run again without -SkipBuild.'
    }

    # Keep backend as the working directory for .env.local, storage and Python assets.
    Write-Host "Backend: http://localhost:$Port/health. Stop with Ctrl+C."
    & $executable
    if ($LASTEXITCODE -ne 0) { throw "Backend stopped (exit $LASTEXITCODE)." }
} finally {
    $env:PORT = $previousPort
    $env:GIN_MODE = $previousGinMode
    Pop-Location
}
