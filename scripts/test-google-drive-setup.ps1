$ErrorActionPreference = 'Stop'
$fixture = Join-Path ([IO.Path]::GetTempPath()) ('docflow drive ' + [guid]::NewGuid())
$previousAppData = $env:APPDATA
$global:docflowDriveTest = @{ Email = 'system@example.com'; Fail = $false; Logins = 0 }
function Assert($condition, $message) { if (-not $condition) { throw $message } }
function Invoke-RestMethod {
    param($Method, $Uri, $Body, $Headers, $TimeoutSec)
    if ($global:docflowDriveTest.Fail) { throw 'simulated OAuth failure' }
    if ($Uri -eq 'https://oauth2.googleapis.com/token') {
        Assert ($Body.grant_type -eq 'refresh_token') 'Must verify refresh-token renewal.'
        return @{ access_token = 'fake-access-token' }
    }
    Assert ($Headers.Authorization -eq 'Bearer fake-access-token') 'Missing authorization.'
    return @{ user = @{ emailAddress = $global:docflowDriveTest.Email } }
}
function gcloud {
    $global:docflowDriveTest.Logins++
    New-Item -ItemType Directory -Path "$env:APPDATA/gcloud" -Force | Out-Null
    Set-Content -LiteralPath "$env:APPDATA/gcloud/application_default_credentials.json" -Value '{"type":"authorized_user","client_id":"fake-client","client_secret":"fake-secret","refresh_token":"fake-refresh"}'
    $global:LASTEXITCODE = 0
}
function icacls { $global:LASTEXITCODE = 0 }
try {
    New-Item -ItemType Directory -Path "$fixture/scripts", "$fixture/secrets", "$fixture/appdata/gcloud" -Force | Out-Null
    Copy-Item -LiteralPath "$PSScriptRoot/setup-google-drive.ps1" -Destination "$fixture/scripts"
    $env:APPDATA = "$fixture/appdata"
    $adcPath = "$env:APPDATA/gcloud/application_default_credentials.json"
    Set-Content -LiteralPath $adcPath -Value 'preserve-original-adc'
    $originalAdc = [IO.File]::ReadAllText($adcPath)
    Set-Content -LiteralPath "$fixture/.env.local" -Value "# Keep comment`r`nDB_DSN=keep-existing`r`nGOOGLE_DRIVE_CREDENTIALS_FILE=/run/secrets/old.json`r`nOTHER=keep-me"
    & "$fixture/scripts/setup-google-drive.ps1" -AccountEmail 'system@example.com'
    Assert ($global:docflowDriveTest.Logins -eq 1) 'First setup must authorize once.'
    Assert ([IO.File]::ReadAllText($adcPath) -eq $originalAdc) 'Setup changed existing ADC.'
    $config = [IO.File]::ReadAllText("$fixture/.env.local")
    Assert ($config.Contains('DB_DSN=keep-existing') -and $config.Contains('# Keep comment') -and $config.Contains('OTHER=keep-me')) 'Setup lost existing config.'
    Assert ($config.Contains('GOOGLE_DRIVE_ACCOUNT_EMAIL="system@example.com"')) 'Setup did not persist account.'
    $credentialPath = ($fixture + '/secrets/google-drive-oauth.json').Replace('\', '/')
    Assert ($config.Contains("GOOGLE_DRIVE_CREDENTIALS_FILE=`"$credentialPath`"")) 'Setup did not persist a Windows-readable credential path.'
    Assert (-not $config.Contains('fake-refresh')) 'Config contains a token.'
    & "$fixture/scripts/setup-google-drive.ps1" -AccountEmail 'system@example.com'
    Assert ($global:docflowDriveTest.Logins -eq 1) 'Existing credentials should be reused without login.'
    Assert ([IO.File]::ReadAllText("$fixture/.env.local") -eq $config) 'Repeated setup should be idempotent.'

    foreach ($mode in @('wrong-account', 'revoked')) {
        $global:docflowDriveTest.Email = 'different@example.com'
        $global:docflowDriveTest.Fail = $mode -eq 'revoked'
        $caught = $false
        try { & "$fixture/scripts/setup-google-drive.ps1" -AccountEmail 'system@example.com' } catch { $caught = $true }
        Assert $caught 'Invalid credentials should fail setup.'
        Assert ([IO.File]::ReadAllText("$fixture/.env.local") -eq $config) 'Failed verification changed config.'
        Assert (Test-Path -LiteralPath "$fixture/secrets/google-drive-oauth.json") 'Existing credential was deleted.'
    }
    $global:docflowDriveTest.Email = 'system@example.com'
    $global:docflowDriveTest.Fail = $false
    New-Item -ItemType Directory -Path "$fixture/backend" -Force | Out-Null
    Move-Item -LiteralPath "$fixture/.env.local" -Destination "$fixture/backend/.env.local"
    & "$fixture/scripts/setup-google-drive.ps1" -AccountEmail 'system@example.com'
    Assert (-not (Test-Path -LiteralPath "$fixture/.env.local")) 'Setup must not mask backend config with a new root config.'
    Assert ([IO.File]::ReadAllText("$fixture/backend/.env.local") -eq $config) 'Fallback config changed unexpectedly.'
    Remove-Item -LiteralPath "$fixture/backend/.env.local"
    & "$fixture/scripts/setup-google-drive.ps1" -AccountEmail 'system@example.com'
    Assert (Test-Path -LiteralPath "$fixture/.env.local") 'Setup should create root config when neither config exists.'
    Assert ($global:docflowDriveTest.Logins -eq 1) 'Setup requested an unnecessary login.'
    Write-Output 'GOOGLE_DRIVE_SETUP_TESTS_OK'
} finally {
    $env:APPDATA = $previousAppData
    Remove-Variable -Name docflowDriveTest -Scope Global -ErrorAction SilentlyContinue
    $resolvedFixture = [IO.Path]::GetFullPath($fixture)
    $temporaryRoot = [IO.Path]::GetFullPath([IO.Path]::GetTempPath())
    if (-not $resolvedFixture.StartsWith($temporaryRoot, [StringComparison]::OrdinalIgnoreCase)) { throw 'Fixture escaped the temporary directory.' }
    Remove-Item -LiteralPath $resolvedFixture -Recurse -Force
}
