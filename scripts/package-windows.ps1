param(
    [string]$Version = "0.1.0",
    [string]$Arch = "amd64",
    [string]$OutDir = "dist"
)

$ErrorActionPreference = "Stop"

$RootDir = Split-Path -Parent $PSScriptRoot
Push-Location $RootDir
try {
    if (-not (Get-Command go -ErrorAction SilentlyContinue)) {
        throw "go toolchain not found in PATH"
    }
    if ($Arch -ne "amd64" -and $Arch -ne "arm64") {
        throw "unsupported GOARCH '$Arch' (expected amd64 or arm64)"
    }

    $DestDir = Join-Path $RootDir $OutDir
    New-Item -ItemType Directory -Force -Path $DestDir | Out-Null
    $OutExe = Join-Path $DestDir "Reword.exe"
    $SysoFile = Join-Path $RootDir "rsrc_windows_$Arch.syso"

    Write-Host "Building 辞达 (Reword) v$Version (windows/$Arch)..."
    & go run ./tools/genicons -src assets/AppIcon-1024.png -syso $SysoFile -arch $Arch -version $Version -syso-only
    if ($LASTEXITCODE -ne 0) {
        throw "genicons syso generation failed with exit code $LASTEXITCODE"
    }

    $env:CGO_ENABLED = "0"
    $env:GOOS = "windows"
    $env:GOARCH = $Arch

    $ldflags = "-H=windowsgui -s -w -X github.com/egoist/mygo.production=1 -X main.appVersion=$Version"
    & go build -trimpath -tags "mygo_nowebview,mygo_noinspector" -ldflags $ldflags -o $OutExe .
    if ($LASTEXITCODE -ne 0) {
        throw "go build failed with exit code $LASTEXITCODE"
    }

    Write-Host "Packaged $OutExe (windows/$Arch, v$Version)"
} finally {
    if ($Arch -ne "amd64") {
        Remove-Item (Join-Path $RootDir "rsrc_windows_$Arch.syso") -ErrorAction SilentlyContinue
    }
    Remove-Item Env:CGO_ENABLED, Env:GOOS, Env:GOARCH -ErrorAction SilentlyContinue
    Pop-Location
}
