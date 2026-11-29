[CmdletBinding()]
param(
    [ValidateRange(1, 65535)]
    [int]$FrontendPort = 3030,

    [ValidateRange(1, 65535)]
    [int]$BackendPort = 8080
)

$ErrorActionPreference = 'Stop'
if ($FrontendPort -eq $BackendPort) {
    throw 'FrontendPort and BackendPort must be different.'
}
$projectRoot = Split-Path -Parent $PSScriptRoot
Push-Location -LiteralPath $projectRoot
try {
    foreach ($command in @('node.exe', 'npm.cmd', 'go.exe')) {
        if (-not (Get-Command $command -ErrorAction SilentlyContinue)) {
            throw "Missing $command. Install it and add it to PATH."
        }
    }

    $lock = Get-Content -LiteralPath 'package-lock.json' -Raw | ConvertFrom-Json
    $nodeRequirement = $lock.packages.'node_modules/next'.engines.node
    if ($nodeRequirement -notmatch '^>=(\d+\.\d+\.\d+)$') {
        throw 'Cannot determine the required Node.js version from package-lock.json.'
    }
    $minimumNode = [version]$Matches[1]
    $nodeVersion = & node.exe --version
    if ($LASTEXITCODE -ne 0 -or $nodeVersion -notmatch '^v(\d+\.\d+\.\d+)$') {
        throw 'Could not read a stable Node.js version.'
    }
    if ([version]$Matches[1] -lt $minimumNode) { throw "Node.js $minimumNode or newer is required." }
    Write-Output "NODE_OK $nodeVersion"

    $npmVersion = & npm.cmd --version
    if ($LASTEXITCODE -ne 0) { throw 'npm version check failed.' }
    Write-Output "NPM_OK $npmVersion"

    $goModule = Get-Content -LiteralPath 'backend/go.mod' -Raw
    if ($goModule -notmatch '(?m)^go (\d+\.\d+(?:\.\d+)?)\s*$') { throw 'Cannot read Go version from backend/go.mod.' }
    $minimumGo = [version]$Matches[1]
    $goVersion = & go.exe version
    if ($LASTEXITCODE -ne 0 -or $goVersion -notmatch '\bgo(\d+\.\d+\.\d+)\b') {
        throw 'Could not read Go version.'
    }
    if ([version]$Matches[1] -lt $minimumGo) { throw "Go $minimumGo or newer is required." }
    Write-Output "GO_OK $goVersion"

    if (-not (Test-Path -LiteralPath '.env.local') -and
        -not (Test-Path -LiteralPath 'backend/.env.local') -and
        [string]::IsNullOrWhiteSpace($env:DB_DSN)) {
        throw 'Set DB_DSN in the process environment or create .env.local from .env.example.'
    }
    Write-Output 'CONFIG_FOUND (database check will validate it using the backend loader)'

    foreach ($port in @($FrontendPort, $BackendPort)) {
        $listener = [Net.Sockets.TcpListener]::new([Net.IPAddress]::Any, $port)
        try { $listener.Start() } catch {
            throw "Port $port is in use or cannot be bound. Stop the existing service or choose another port."
        } finally { $listener.Stop() }
        Write-Output "PORT_OK $port"
    }

    # Use the backend's own environment loader and MySQL driver; never parse or print credentials here.
    Push-Location -LiteralPath 'backend'
    try {
        & go.exe run . --check-db
        if ($LASTEXITCODE -ne 0) { throw 'Database check failed. See DATABASE_ERROR above; Go compilation errors must also be resolved.' }
    } finally { Pop-Location }
    Write-Output 'READINESS_OK'
} finally { Pop-Location }
