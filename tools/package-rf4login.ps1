param(
    [Parameter(Mandatory)] [string]$ServerCertificate,
    [string]$Output,
    [string]$EquipmentAssetDirectory,
    [string]$StorePatchRuntimeDirectory,
    [string]$AmethystPatch,
    [string]$ComponentUpdatePublicKey,
    [switch]$Lightweight,
    [switch]$BundledOnly
)

$ErrorActionPreference = 'Stop'
$repo = Split-Path -Parent $PSScriptRoot
$version = (Get-Content -LiteralPath (Join-Path $repo 'cmd/rf4login/launcher_version.txt') -Raw).Trim()
if ($version -cnotmatch '\Av[0-9]+(?:\.[0-9]+)+\z') {
    throw 'Set launcher_version.txt to a version such as v1.0 or v1.0.1.'
}
$fileName = "rf4start-$version.exe"
if (-not $Output) {
    $Output = Join-Path $repo "dist/$fileName"
}
$outPath = $ExecutionContext.SessionState.Path.GetUnresolvedProviderPathFromPSPath($Output)
if ([IO.Path]::GetFileName($outPath) -cne $fileName) {
    throw "The launcher output file must be named $fileName."
}
$certPath = (Resolve-Path -LiteralPath $ServerCertificate).Path
$pem = [IO.File]::ReadAllText($certPath)
if ($pem -notmatch '\A\s*-----BEGIN CERTIFICATE-----[\s\S]*?-----END CERTIFICATE-----\s*\z' -or
    ([regex]::Matches($pem, '-----BEGIN ')).Count -ne 1) {
    throw 'Supply one PEM public certificate.'
}
$certificate = [Security.Cryptography.X509Certificates.X509Certificate2]::CreateFromPem($pem)
$certificate.Dispose()
$encoded = [Convert]::ToBase64String([IO.File]::ReadAllBytes($certPath))
if ($BundledOnly -and ($Lightweight -or $ComponentUpdatePublicKey)) {
    throw 'Bundled-only launchers require the full payload and cannot use an online component key.'
}
if (-not $BundledOnly -and -not $ComponentUpdatePublicKey) {
    $defaultKey = Join-Path $repo 'cmd/rf4login/component_update.pub'
    if (Test-Path -LiteralPath $defaultKey) { $ComponentUpdatePublicKey = $defaultKey }
}
$componentKeyFlag = ''
$buildTags = @()
if ($ComponentUpdatePublicKey) {
    $publicPath = (Resolve-Path -LiteralPath $ComponentUpdatePublicKey).Path
    $public = [IO.File]::ReadAllText($publicPath).Trim()
    if ([Convert]::FromBase64String($public).Length -ne 32) {
        throw 'Supply an Ed25519 component update public key.'
    }
    $componentKeyFlag = " -X main.embeddedComponentPublicKey=$public"
}
$resource = Join-Path $repo 'cmd/rf4login/launcher_windows_amd64.syso'
$patchArchive = Join-Path $repo 'cmd/rf4login/patchpayload/runtime.zip'
$amethystArchive = Join-Path $repo 'cmd/rf4login/patchpayload/amethyst.zip'
if ($Lightweight) {
    if (-not $componentKeyFlag) { throw 'A lightweight launcher requires the release signing public key.' }
    if ($EquipmentAssetDirectory -or $AmethystPatch -or $StorePatchRuntimeDirectory) {
        throw 'Publish equipment and the runtime as online components for the lightweight launcher.'
    }
    $buildTags = @('-tags', 'rf4loginlightweight')
} else {
    if (-not $EquipmentAssetDirectory) { throw 'Supply the equipment resource directory.' }
    $assetDirectory = (Resolve-Path -LiteralPath $EquipmentAssetDirectory).Path
    $assetManifest = Get-Content -LiteralPath (Join-Path $repo 'cmd/rf4login/equipment_pack.json') -Raw | ConvertFrom-Json
    $assetPaths = @{}
    foreach ($asset in $assetManifest) {
        $inputFile = Join-Path $assetDirectory $asset.path
        if ((Get-FileHash -LiteralPath $inputFile -Algorithm SHA256).Hash -ne $asset.sha256) {
            throw "Equipment asset hash does not match: $($asset.path)"
        }
        $assetPaths[$asset.path] = $inputFile
    }
    if ($assetPaths.Count -eq 0) {
        throw 'Equipment resource manifest is empty.'
    }
    if ((@($assetManifest | Where-Object { $_.amethyst_sha256 })).Count -and -not $AmethystPatch) {
        throw 'Supply the Amethyst patch required by the equipment manifest.'
    }
}
[void][IO.Directory]::CreateDirectory([IO.Path]::GetDirectoryName($outPath))
$temporaryLauncher = $outPath + '.' + [Guid]::NewGuid().ToString('N') + '.tmp.exe'
$temporaryEquipment = $temporaryLauncher + '.zip'

$createdPatchArchive = $false
$createdAmethystArchive = $false
if (Test-Path -LiteralPath $resource) {
    throw "Build resource already exists: $resource"
}

Push-Location -LiteralPath $repo
$previousBuildEnv = @{ GOOS = $env:GOOS; GOARCH = $env:GOARCH; CGO_ENABLED = $env:CGO_ENABLED }
try {
    if ($AmethystPatch) {
        if (Test-Path -LiteralPath $amethystArchive) {
            throw "Build resource already exists: $amethystArchive"
        }
        $sourceAmethystArchive = (Resolve-Path -LiteralPath $AmethystPatch).Path
        Add-Type -AssemblyName System.IO.Compression.FileSystem
        $amethystBundle = [IO.Compression.ZipFile]::OpenRead($sourceAmethystArchive)
        try {
            $reader = [IO.StreamReader]::new($amethystBundle.GetEntry('manifest.json').Open())
            try {
                $amethystManifest = $reader.ReadToEnd() | ConvertFrom-Json
            } finally {
                $reader.Dispose()
            }
            foreach ($asset in @($assetManifest | Where-Object { $_.amethyst_sha256 })) {
                $entry = @($amethystManifest | Where-Object { $_.path -ceq $asset.path })
                if ($entry.Count -ne 1 -or $entry[0].before -cne $asset.sha256 -or $entry[0].after -cne $asset.amethyst_sha256) {
                    throw "Amethyst patch does not match the equipment manifest: $($asset.path)"
                }
            }
        } finally {
            $amethystBundle.Dispose()
        }
        $createdAmethystArchive = $true
        Copy-Item -LiteralPath $sourceAmethystArchive -Destination $amethystArchive
    }
    if ($StorePatchRuntimeDirectory) {
        if (Test-Path -LiteralPath $patchArchive) {
            throw "Build resource already exists: $patchArchive"
        }
        $runtime = (Resolve-Path -LiteralPath $StorePatchRuntimeDirectory).Path
        $helper = Join-Path $runtime 'frida-inject.exe'
        $notice = Join-Path $runtime 'Frida-COPYING.txt'
        if ((Get-FileHash -LiteralPath $helper -Algorithm SHA256).Hash -ne 'E2FAC3A19B7AD0F9E00E81F3BF10D1090C1471A9B6FB22EFBFFA21E3F29EE60E') {
            throw 'Unsupported Frida runtime hash.'
        }
        $createdPatchArchive = $true
        Compress-Archive -LiteralPath $helper,$notice -DestinationPath $patchArchive -CompressionLevel Optimal
    }
    $hostPlatform = @(go env GOHOSTOS GOHOSTARCH)
    if ($LASTEXITCODE -or $hostPlatform.Count -ne 2) { throw 'Could not read Go host platform.' }
    $env:GOOS = $hostPlatform[0]
    $env:GOARCH = $hostPlatform[1]
    go run github.com/akavel/rsrc@v0.10.2 -arch amd64 -manifest cmd/rf4login/rf4login.exe.manifest -o $resource
    if ($LASTEXITCODE) { throw 'Windows resource generation failed.' }
    $env:GOOS = 'windows'
    $env:GOARCH = 'amd64'
    $env:CGO_ENABLED = '0'
    go build -trimpath @buildTags -ldflags "-s -w -H windowsgui -X main.embeddedServerCA=$encoded$componentKeyFlag" -o $temporaryLauncher ./cmd/rf4login
    if ($LASTEXITCODE) { throw 'Launcher build failed.' }

    if (-not $Lightweight) {
        Add-Type -AssemblyName System.IO.Compression.FileSystem
        $bundle = [IO.Compression.ZipFile]::Open($temporaryEquipment, [IO.Compression.ZipArchiveMode]::Create)
        try {
            foreach ($asset in $assetManifest) {
                [void][IO.Compression.ZipFileExtensions]::CreateEntryFromFile(
                    $bundle, $assetPaths[$asset.path], $asset.path, [IO.Compression.CompressionLevel]::Optimal)
            }
        } finally {
            $bundle.Dispose()
        }
        $exe = [IO.File]::Open($temporaryLauncher, [IO.FileMode]::Append, [IO.FileAccess]::Write)
        try {
            $archive = [IO.File]::OpenRead($temporaryEquipment)
            try {
                $archive.CopyTo($exe)
                $exe.Flush($true)
            } finally {
                $archive.Dispose()
            }
        } finally {
            $exe.Dispose()
        }
    }
    [IO.File]::Move($temporaryLauncher, $outPath, $true)
    Get-Item -LiteralPath $outPath
} finally {
    foreach ($temporary in @($temporaryEquipment, $temporaryLauncher)) {
        if (Test-Path -LiteralPath $temporary -PathType Leaf) {
            Remove-Item -LiteralPath $temporary
        }
    }
    if ($createdAmethystArchive -and (Test-Path -LiteralPath $amethystArchive)) {
        Remove-Item -LiteralPath $amethystArchive
    }
    if ($createdPatchArchive -and (Test-Path -LiteralPath $patchArchive)) {
        Remove-Item -LiteralPath $patchArchive
    }
    if (Test-Path -LiteralPath $resource) {
        Remove-Item -LiteralPath $resource
    }
    foreach ($name in $previousBuildEnv.Keys) {
        [Environment]::SetEnvironmentVariable($name, $previousBuildEnv[$name], 'Process')
    }
    Pop-Location
}
