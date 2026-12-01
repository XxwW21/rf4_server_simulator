param(
    [Parameter(Mandatory = $true)][string]$PondAssets,
    [string]$Output = 'dist/rf4login-gift-pond',
    [string]$FridaInject = '.deploy/frida-inject/frida-inject.exe',
    [string]$UIAgent = 'cmd/rf4login/giftpond_ui_agent.js'
)

$ErrorActionPreference = 'Stop'
$assets = (Resolve-Path -LiteralPath $PondAssets).Path
Push-Location (Join-Path $PSScriptRoot '..')
try {
    if (-not (Test-Path -LiteralPath $FridaInject)) {
        & (Join-Path $PSScriptRoot 'fetch-frida-inject.ps1') -Output '.deploy/frida-inject'
    }
    $files = Get-ChildItem cmd/rf4login/giftpond.go | Get-Content
    $entries = [regex]::Matches(($files -join "`n"), '\{"([^"]+)", "[a-f0-9]*", "([a-f0-9]{64})"\}')
    if ($entries.Count -ne 3) { throw 'Invalid Gift Pond file list' }
    foreach ($entry in $entries) {
        $source = Join-Path $assets $entry.Groups[1].Value
        if (-not (Test-Path -LiteralPath $source)) {
            $source = Join-Path $assets ([IO.Path]::GetFileName($entry.Groups[1].Value))
        }
        if ((Get-FileHash -LiteralPath $source -Algorithm SHA256).Hash -ne $entry.Groups[2].Value) {
            throw "Gift Pond file hash mismatch: $source"
        }
    }
    New-Item -ItemType Directory -Force -Path $Output | Out-Null
    $builtExe = Join-Path $Output 'rf4login.build.exe'
    go build -trimpath -ldflags '-s -w -H=windowsgui' -o $builtExe ./cmd/rf4login
    if ($LASTEXITCODE -ne 0) { throw 'rf4login build failed' }
    Move-Item -LiteralPath $builtExe -Destination (Join-Path $Output 'rf4login.exe') -Force
    Copy-Item -LiteralPath 'cmd/rf4login/rf4login.exe.manifest' -Destination $Output
    $giftPondDir = Join-Path $Output 'gift-pond'
    New-Item -ItemType Directory -Force -Path $giftPondDir | Out-Null
    Copy-Item -LiteralPath $FridaInject -Destination $giftPondDir -Force
    Copy-Item -LiteralPath $UIAgent -Destination (Join-Path $giftPondDir 'rf4_giftpond_ui_agent.js') -Force
    $fridaLicense = Join-Path (Split-Path -Parent $FridaInject) 'Frida-COPYING.txt'
    if (Test-Path -LiteralPath $fridaLicense) {
        Copy-Item -LiteralPath $fridaLicense -Destination $giftPondDir -Force
    }
    foreach ($entry in $entries) {
        $source = Join-Path $assets $entry.Groups[1].Value
        if (-not (Test-Path -LiteralPath $source)) {
            $source = Join-Path $assets ([IO.Path]::GetFileName($entry.Groups[1].Value))
        }
        $dest = Join-Path $Output ('gift-pond/' + $entry.Groups[1].Value)
        New-Item -ItemType Directory -Force -Path (Split-Path $dest) | Out-Null
        if ((Resolve-Path -LiteralPath $source).Path -ne (Join-Path (Resolve-Path -LiteralPath $Output).Path ('gift-pond/' + $entry.Groups[1].Value))) {
            Copy-Item -LiteralPath $source -Destination $dest -Force
        }
    }
} finally {
    Pop-Location
}
