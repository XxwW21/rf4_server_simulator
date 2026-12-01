param(
    [string]$Output = '.deploy/frida-inject'
)

$ErrorActionPreference = 'Stop'
$version = '17.24.3'
$expectedSHA256 = 'E2FAC3A19B7AD0F9E00E81F3BF10D1090C1471A9B6FB22EFBFFA21E3F29EE60E'
$assetURL = "https://github.com/frida/frida/releases/download/$version/frida-inject-$version-windows-x86_64.exe.xz"
$licenseURL = "https://raw.githubusercontent.com/frida/frida/$version/COPYING"

New-Item -ItemType Directory -Force -Path $Output | Out-Null
$archive = Join-Path $Output 'frida-inject.exe.xz'
$binary = Join-Path $Output 'frida-inject.exe'
$license = Join-Path $Output 'Frida-COPYING.txt'

if (-not (Test-Path -LiteralPath $archive)) {
    Invoke-WebRequest -Uri $assetURL -OutFile $archive
}
if (-not (Test-Path -LiteralPath $binary)) {
    & py -c "import lzma,pathlib,sys; pathlib.Path(sys.argv[2]).write_bytes(lzma.decompress(pathlib.Path(sys.argv[1]).read_bytes()))" $archive $binary
    if ($LASTEXITCODE -ne 0) {
        throw 'frida-inject xz decompression failed'
    }
}
$actual = (Get-FileHash -LiteralPath $binary -Algorithm SHA256).Hash
if ($actual -ne $expectedSHA256) {
    throw "frida-inject SHA-256 mismatch: $actual"
}
if (-not (Test-Path -LiteralPath $license)) {
    Invoke-WebRequest -Uri $licenseURL -OutFile $license
}
Write-Host "frida-inject ready: $binary"
