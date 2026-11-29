param(
    [Parameter(Mandatory = $true)]
    [string]$AccountEmail,
    [string]$CredentialsPath = 'secrets/google-drive-oauth.json'
)

$ErrorActionPreference = 'Stop'
if ([string]::IsNullOrWhiteSpace($env:APPDATA)) {
    throw 'Run this setup script on Windows so it can preserve your existing ADC file.'
}
if ($AccountEmail -notmatch '^[^\s@]+@[^\s@]+\.[^\s@]+$') {
    throw 'AccountEmail must be a valid email address.'
}

$workspacePath = [IO.Path]::GetFullPath((Join-Path $PSScriptRoot '..'))
$credentialTarget = if ([IO.Path]::IsPathRooted($CredentialsPath)) {
    [IO.Path]::GetFullPath($CredentialsPath)
} else {
    [IO.Path]::GetFullPath((Join-Path $workspacePath $CredentialsPath))
}
if (-not $credentialTarget.StartsWith($workspacePath + [IO.Path]::DirectorySeparatorChar, [StringComparison]::OrdinalIgnoreCase)) {
    throw 'CredentialsPath must stay inside this project.'
}
if (-not (Test-Path -LiteralPath $credentialTarget)) {
    if (-not (Get-Command gcloud -ErrorAction SilentlyContinue)) {
        throw 'Install Google Cloud CLI first: https://cloud.google.com/sdk/docs/install.'
    }

    $adcDirectory = Join-Path $env:APPDATA 'gcloud'
    $adcPath = Join-Path $adcDirectory 'application_default_credentials.json'
    $hadExistingAdc = Test-Path -LiteralPath $adcPath -PathType Leaf
    $adcBackupPath = $null
    if ($hadExistingAdc) {
        $adcBackupPath = Join-Path ([IO.Path]::GetTempPath()) "docflow-adc-backup-$PID-$([guid]::NewGuid().ToString('N')).json"
        Copy-Item -LiteralPath $adcPath -Destination $adcBackupPath
    }

    $credentialCreated = $false
    try {
        Write-Host "A browser window will open. Sign in as $AccountEmail and grant Google Cloud CLI access to Drive."
        & gcloud auth login $AccountEmail --enable-gdrive-access --update-adc --no-activate --force
        if ($LASTEXITCODE -ne 0) { throw 'Google account authorization did not complete.' }

        $adc = Get-Content -LiteralPath $adcPath -Raw | ConvertFrom-Json
        if ($adc.type -ne 'authorized_user' -or -not $adc.client_id -or -not $adc.client_secret -or -not $adc.refresh_token) {
            throw 'Google Cloud CLI did not create a complete authorized_user credential.'
        }

        $credentialDirectory = Split-Path -Parent $credentialTarget
        New-Item -ItemType Directory -Path $credentialDirectory -Force | Out-Null
        Copy-Item -LiteralPath $adcPath -Destination $credentialTarget

        $currentIdentity = [Security.Principal.WindowsIdentity]::GetCurrent().Name
        & icacls $credentialTarget /inheritance:r /grant:r "${currentIdentity}:(R,W)" '*S-1-5-18:(F)' | Out-Null
        if ($LASTEXITCODE -ne 0) { throw 'OAuth credentials were created, but file permissions could not be restricted. Review the credential file permissions.' }
        $credentialCreated = $true
    } finally {
        if ($hadExistingAdc) {
            Copy-Item -LiteralPath $adcBackupPath -Destination $adcPath -Force
            Remove-Item -LiteralPath $adcBackupPath -Force
        } elseif (Test-Path -LiteralPath $adcPath) {
            Remove-Item -LiteralPath $adcPath -Force
        }
        if (-not $credentialCreated -and (Test-Path -LiteralPath $credentialTarget)) {
            Remove-Item -LiteralPath $credentialTarget -Force
        }
    }
} else {
    Write-Host 'Reusing existing Google Drive credentials; no browser login needed.'
}

try {
    $credential = Get-Content -LiteralPath $credentialTarget -Raw | ConvertFrom-Json
} catch {
    throw 'Could not read Google Drive credentials. Check the JSON file and its permissions.'
}
if ($credential.type -ne 'authorized_user' -or -not $credential.client_id -or -not $credential.client_secret -or -not $credential.refresh_token) {
    throw 'Credentials must contain authorized_user, client_id, client_secret and refresh_token.'
}

# Verify renewal using the saved file, rather than a separate gcloud login session.
try {
    $token = Invoke-RestMethod -Method Post -Uri 'https://oauth2.googleapis.com/token' -TimeoutSec 30 -Body @{
        grant_type = 'refresh_token'
        client_id = $credential.client_id
        client_secret = $credential.client_secret
        refresh_token = $credential.refresh_token
    }
    if (-not $token.access_token) { throw 'Missing access token.' }
    $account = Invoke-RestMethod -Method Get -Uri 'https://www.googleapis.com/drive/v3/about?fields=user(emailAddress)' -TimeoutSec 30 -Headers @{
        Authorization = "Bearer $($token.access_token)"
    }
} catch {
    throw 'Google Drive verification failed. Check internet access and account authorization. If access was revoked, move the existing credential file aside and run setup again.'
} finally {
    $token = $null
    $credential = $null
}
if ($account.user.emailAddress -ine $AccountEmail) {
    throw 'The saved Google Drive credentials belong to another account. Use the matching AccountEmail or move the credential file aside before authorizing another account.'
}

$environmentPath = Join-Path $workspacePath '.env.local'
if (-not (Test-Path -LiteralPath $environmentPath) -and (Test-Path -LiteralPath (Join-Path $workspacePath 'backend/.env.local'))) {
    $environmentPath = Join-Path $workspacePath 'backend/.env.local'
}
$environmentText = if (Test-Path -LiteralPath $environmentPath) { [IO.File]::ReadAllText($environmentPath) } else { '' }
$driveSettings = [ordered]@{
    GOOGLE_DRIVE_ACCOUNT_EMAIL = $AccountEmail
    GOOGLE_DRIVE_CREDENTIALS_FILE = $credentialTarget.Replace('\', '/')
}
foreach ($key in $driveSettings.Keys) {
    $assignment = "$key=" + (ConvertTo-Json -InputObject $driveSettings[$key] -Compress)
    $pattern = '(?m)^(?:export[ \t]+)?' + $key + '[ \t]*=[^\r\n]*'
    if ([regex]::IsMatch($environmentText, $pattern)) {
        $environmentText = [regex]::Replace($environmentText, $pattern, [Text.RegularExpressions.MatchEvaluator]{ param($match) $assignment })
    } else {
        if ($environmentText -and -not $environmentText.EndsWith("`n")) { $environmentText += "`r`n" }
        $environmentText += "$assignment`r`n"
    }
}

# Replace the config atomically so an interrupted write cannot truncate existing settings.
$temporaryEnvironment = Join-Path (Split-Path -Parent $environmentPath) ('.env.drive-' + [guid]::NewGuid().ToString('N'))
try {
    [IO.File]::WriteAllText($temporaryEnvironment, $environmentText, [Text.UTF8Encoding]::new($false))
    if (Test-Path -LiteralPath $environmentPath) {
        [IO.File]::Replace($temporaryEnvironment, $environmentPath, [NullString]::Value)
    } else {
        [IO.File]::Move($temporaryEnvironment, $environmentPath)
    }
} finally {
    if (Test-Path -LiteralPath $temporaryEnvironment) { Remove-Item -LiteralPath $temporaryEnvironment -Force }
}

Write-Host 'GOOGLE_DRIVE_OK (refresh token and Drive account verified)'
Write-Host "Windows backend config saved to: $environmentPath"
Write-Host "Share the target Google Drive folder with $AccountEmail as Editor so the importer can rename files."
Write-Host 'Restart the backend with start-backend.ps1, then open Settings > Google Drive.'
Write-Host 'For Docker/Podman, mount the credential as a secret and use its container path instead.'
Write-Host 'Test access, select Google Drive, save the folder link and daily time, then start the first import.'
