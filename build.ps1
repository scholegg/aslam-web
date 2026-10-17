# Build no Windows (equivalente ao Makefile).
#   ./build.ps1 css     gera o CSS
#   ./build.ps1 dev     servidor local em http://127.0.0.1:8080
#   ./build.ps1 test    vet + testes
#   ./build.ps1 dist    binários Linux amd64/arm64 em dist/
param([string]$Alvo = "dist")
$ErrorActionPreference = "Stop"
Set-Location $PSScriptRoot

$TailwindVersion = "v4.3.3"
$Tailwind = "tools/tailwindcss.exe"

function Css {
    if (-not (Test-Path $Tailwind)) {
        New-Item -ItemType Directory -Force tools | Out-Null
        Invoke-WebRequest -Uri "https://github.com/tailwindlabs/tailwindcss/releases/download/$TailwindVersion/tailwindcss-windows-x64.exe" -OutFile $Tailwind
    }
    & $Tailwind -i assets/app.css -o web/static/css/app.css --minify
    if ($LASTEXITCODE -ne 0) { throw "falha no Tailwind" }
}

function Test {
    go vet ./...; if ($LASTEXITCODE -ne 0) { throw "go vet falhou" }
    go test ./...; if ($LASTEXITCODE -ne 0) { throw "testes falharam" }
}

$versao = (git describe --tags --always --dirty 2>$null)
if (-not $versao) { $versao = "dev" }
$ldflags = "-s -w -X main.version=$versao"

switch ($Alvo) {
    "css"  { Css }
    "test" { Test }
    "dev"  { Css; go run ./cmd/aslam serve -dev -cookie-seguro=false -proxy=false -backup-manter 0 }
    "build" { Css; $env:CGO_ENABLED = "0"; go build -trimpath -ldflags $ldflags -o bin/aslam.exe ./cmd/aslam }
    "dist" {
        Css; Test
        New-Item -ItemType Directory -Force dist | Out-Null
        $env:CGO_ENABLED = "0"; $env:GOOS = "linux"
        foreach ($arch in "amd64", "arm64") {
            $env:GOARCH = $arch
            go build -trimpath -ldflags $ldflags -o "dist/aslam-linux-$arch" ./cmd/aslam
            if ($LASTEXITCODE -ne 0) { throw "build $arch falhou" }
        }
        Remove-Item Env:GOOS, Env:GOARCH
        Get-ChildItem dist
    }
    default { throw "alvo desconhecido: $Alvo (css, dev, test, build, dist)" }
}
