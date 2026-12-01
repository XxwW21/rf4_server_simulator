param(
    [Parameter(Mandatory = $true)][string]$PondAssets,
    [string]$Output = 'dist/rf4login-gift-pond'
)

$ErrorActionPreference = 'Stop'
$assets = (Resolve-Path -LiteralPath $PondAssets).Path
Push-Location (Join-Path $PSScriptRoot '..')
try {
    $files = Get-ChildItem cmd/rf4login/giftpond.go | Get-Content
    $entries = [regex]::Matches(($files -join "`n"), '\{"([^"]+)", "[a-f0-9]*", "([a-f0-9]{64})"\}')
    if ($entries.Count -ne 3) { throw 'Invalid Gift Pond file list' }
    foreach ($entry in $entries) {
        $source = Join-Path $assets ([IO.Path]::GetFileName($entry.Groups[1].Value))
        if ((Get-FileHash -LiteralPath $source -Algorithm SHA256).Hash -ne $entry.Groups[2].Value) {
            throw "Gift Pond file hash mismatch: $source"
        }
    }
    New-Item -ItemType Directory -Force -Path $Output | Out-Null
    go build -trimpath -ldflags '-s -w -H=windowsgui' -o (Join-Path $Output 'rf4login.exe') ./cmd/rf4login
    if ($LASTEXITCODE -ne 0) { throw 'rf4login build failed' }
    Copy-Item -LiteralPath 'cmd/rf4login/rf4login.exe.manifest' -Destination $Output
    foreach ($entry in $entries) {
        $source = Join-Path $assets ([IO.Path]::GetFileName($entry.Groups[1].Value))
        $dest = Join-Path $Output ('gift-pond/' + $entry.Groups[1].Value)
        New-Item -ItemType Directory -Force -Path (Split-Path $dest) | Out-Null
        Copy-Item -LiteralPath $source -Destination $dest -Force
    }
} finally {
    Pop-Location
}
