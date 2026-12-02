param(
    [Parameter(Mandatory)] [string]$ServerCertificate,
    [Parameter(Mandatory)] [string]$Output
)

$ErrorActionPreference = 'Stop'
$certPath = (Resolve-Path -LiteralPath $ServerCertificate).Path
$outPath = $ExecutionContext.SessionState.Path.GetUnresolvedProviderPathFromPSPath($Output)
$pem = [IO.File]::ReadAllText($certPath)
if ($pem -notmatch '\A\s*-----BEGIN CERTIFICATE-----[\s\S]*?-----END CERTIFICATE-----\s*\z' -or
    ([regex]::Matches($pem, '-----BEGIN ')).Count -ne 1) {
    throw 'Supply one PEM public certificate.'
}
$certificate = [Security.Cryptography.X509Certificates.X509Certificate2]::CreateFromPem($pem)
$certificate.Dispose()
$encoded = [Convert]::ToBase64String([IO.File]::ReadAllBytes($certPath))
$repo = Split-Path -Parent $PSScriptRoot
$resource = Join-Path $repo 'cmd/rf4login/launcher_windows_amd64.syso'
if (Test-Path -LiteralPath $resource) {
    throw "Build resource already exists: $resource"
}

Push-Location -LiteralPath $repo
$previousBuildEnv = @{ GOOS = $env:GOOS; GOARCH = $env:GOARCH; CGO_ENABLED = $env:CGO_ENABLED }
try {
    $hostPlatform = @(go env GOHOSTOS GOHOSTARCH)
    if ($LASTEXITCODE -or $hostPlatform.Count -ne 2) { throw 'Could not read Go host platform.' }
    $env:GOOS = $hostPlatform[0]
    $env:GOARCH = $hostPlatform[1]
    go run github.com/akavel/rsrc@v0.10.2 -arch amd64 -manifest cmd/rf4login/rf4login.exe.manifest -o $resource
    if ($LASTEXITCODE) { throw 'Windows resource generation failed.' }
    $env:GOOS = 'windows'
    $env:GOARCH = 'amd64'
    $env:CGO_ENABLED = '0'
    go build -trimpath -ldflags "-s -w -H windowsgui -X main.embeddedServerCA=$encoded" -o $outPath ./cmd/rf4login
    if ($LASTEXITCODE) { throw 'Launcher build failed.' }
    Get-Item -LiteralPath $outPath
} finally {
    if (Test-Path -LiteralPath $resource) {
        Remove-Item -LiteralPath $resource
    }
    foreach ($name in $previousBuildEnv.Keys) {
        [Environment]::SetEnvironmentVariable($name, $previousBuildEnv[$name], 'Process')
    }
    Pop-Location
}
