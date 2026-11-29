[CmdletBinding()]
param(
    [ValidateRange(1, 65535)]
    [int]$Port = 3030,

    [ValidateScript({
        $uri = $_ -as [uri]
        if (-not $uri -or -not $uri.IsAbsoluteUri -or $uri.Scheme -notin @('http', 'https')) {
            throw 'BackendUrl must be an absolute HTTP or HTTPS URL.'
        }
        $true
    })]
    [string]$BackendUrl = 'http://localhost:8080',

    [switch]$SkipBuild
)

$ErrorActionPreference = 'Stop'
if (-not (Get-Command npm.cmd -ErrorAction SilentlyContinue)) {
    throw 'Install Node.js with npm and add it to PATH first.'
}

$projectRoot = Split-Path -Parent $PSScriptRoot
$previousApiUrl = $env:NEXT_PUBLIC_API_URL
$previousBackendUrl = $env:BACKEND_INTERNAL_URL
Push-Location -LiteralPath $projectRoot
try {
    # Both values must be set during build: client URLs and rewrites are baked in.
    $env:NEXT_PUBLIC_API_URL = '/backend'
    $env:BACKEND_INTERNAL_URL = $BackendUrl.TrimEnd('/')

    if (-not (Test-Path -LiteralPath 'node_modules')) {
        & npm.cmd ci
        if ($LASTEXITCODE -ne 0) { throw "npm ci failed (exit $LASTEXITCODE)." }
    }
    if (-not $SkipBuild) {
        & npm.cmd run build
        if ($LASTEXITCODE -ne 0) { throw "Frontend build failed (exit $LASTEXITCODE)." }
    }
    if (-not (Test-Path -LiteralPath '.next/BUILD_ID')) {
        throw 'No production build found. Run again without -SkipBuild.'
    }

    Write-Host "Frontend: http://localhost:$Port (listening on 0.0.0.0). Stop with Ctrl+C."
    & npm.cmd run start '--' --hostname 0.0.0.0 --port $Port
    if ($LASTEXITCODE -ne 0) { throw "Frontend stopped (exit $LASTEXITCODE)." }
} finally {
    $env:NEXT_PUBLIC_API_URL = $previousApiUrl
    $env:BACKEND_INTERNAL_URL = $previousBackendUrl
    Pop-Location
}
