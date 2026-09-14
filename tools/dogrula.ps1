<#
.SYNOPSIS
    Commit oncesi yerel dogrulama: bicim, vet, cgo'suz derleme, testler.

.DESCRIPTION
    CI'in (.github/workflows/ci.yml) yaptigini yerelde yapar, boylece
    hatayi push'tan once gorursun.

    cgo'suz derleme AYRI bir adim: bu makinede gcc kurulu oldugu icin cgo
    gerektiren bir bagimlilik sessizce derlenir ama temiz bir Windows'ta
    bozulur. CGO_ENABLED=0 bunu hemen yakalar.

.PARAMETER Hizli
    Yaris dedektorunu atlar (-race testleri birkac dakika surebiliyor).

.EXAMPLE
    .\tools\dogrula.ps1
    .\tools\dogrula.ps1 -Hizli
#>
[CmdletBinding()]
param([switch]$Hizli)

$ErrorActionPreference = 'Stop'
$kok = Split-Path -Parent $PSScriptRoot
Set-Location $kok

function Adim($ad, $blok) {
    Write-Host ""
    Write-Host "--- $ad" -ForegroundColor Cyan
    & $blok
    if ($LASTEXITCODE -ne 0) {
        Write-Host "BASARISIZ: $ad" -ForegroundColor Red
        exit 1
    }
}

Write-Host "--- gofmt" -ForegroundColor Cyan
$bicimsiz = & gofmt -l .
if ($bicimsiz) {
    Write-Host "gofmt uygulanmamis dosyalar:" -ForegroundColor Red
    $bicimsiz | ForEach-Object { Write-Host "  $_" }
    Write-Host "Duzeltmek icin: gofmt -w ." -ForegroundColor Yellow
    exit 1
}

Adim "go vet" { & go vet ./... }

Adim "cgo'suz derleme" {
    $env:CGO_ENABLED = '0'
    try { & go build ./... } finally { Remove-Item Env:\CGO_ENABLED -ErrorAction SilentlyContinue }
}

# Panel varliklari (JS) Go arac zincirinden GORUNMUYOR: go:embed ham bayt
# gomuyor. Sozdizimi hatasi / tanimsiz degisken / olmayan element id'si
# panelin tamamini oldurebilir ve hicbir Go testi bunu yakalayamaz.
Adim "panel duman testi" {
    if (Get-Command node -ErrorAction SilentlyContinue) {
        & node tools/panel-duman.js
    } else {
        Write-Host "  node bulunamadi, atlandi (CI'da calisiyor)" -ForegroundColor Yellow
    }
}

if ($Hizli) {
    Adim "testler" { & go test -count=1 ./... }
} else {
    Adim "testler (yaris dedektoru)" { & go test -race -count=1 ./... }
}

Write-Host ""
Write-Host "Hepsi gecti." -ForegroundColor Green
