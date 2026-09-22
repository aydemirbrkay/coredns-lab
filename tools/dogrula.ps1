<#
.SYNOPSIS
    Commit oncesi yerel dogrulama: bicim, vet, cgo'suz derleme, testler.

.DESCRIPTION
    CI'in (.github/workflows/ci.yml) yaptigini yerelde yapar, boylece
    hatayi push'tan once gorursun.

    cgo'suz derleme ayri adim: gcc kurulu oldugu icin cgo'lu bir bagimlilik
    burada sessizce derlenir, temiz bir Windows'ta bozulur.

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

# Panel React'e tasindi: kaynak ui/, cikti webpanel/web/.
# Cikti bilerek commit ediliyor -- //go:embed derleme zamaninda calisiyor,
# webpanel/web bos olsa "go build" bile kirilirdi.
#
# Bu adim Go arac zincirinin goremedigi iki seyi yakalar:
#   1) JSX/sozdizimi hatasi -- panel kodu Go'ya ham bayt olarak gorunur
#   2) BAYAT cikti -- kaynak degismis ama derlenip commit edilmemis;
#      bu durumda binary sessizce ESKI paneli gomer
#
# Go adimlarindan ONCE: gomulecek dosyalar once uretilsin.
Adim "panel derlemesi" {
    if (-not (Test-Path ui/node_modules)) {
        Write-Host "  node_modules yok, atlandi (once: npm --prefix ui install)" -ForegroundColor Yellow
        $global:LASTEXITCODE = 0
        return
    }

    & npm --prefix ui run build
    if ($LASTEXITCODE -ne 0) { return }

    $kirli = & git status --porcelain webpanel/web
    if ($kirli) {
        Write-Host "  panel derlemesi BAYAT -- webpanel/web yeniden uretilince degisti:" -ForegroundColor Red
        $kirli | ForEach-Object { Write-Host "    $_" }
        Write-Host "  Bu dosyalari commit'e ekle, yoksa binary eski paneli gomer." -ForegroundColor Yellow
        $global:LASTEXITCODE = 1
        return
    }
    $global:LASTEXITCODE = 0
}

Adim "go vet" { & go vet ./... }

Adim "cgo'suz derleme" {
    $env:CGO_ENABLED = '0'
    try { & go build ./... } finally { Remove-Item Env:\CGO_ENABLED -ErrorAction SilentlyContinue }
}

if ($Hizli) {
    Adim "testler" { & go test -count=1 ./... }
} else {
    Adim "testler (yaris dedektoru)" { & go test -race -count=1 ./... }
}

Write-Host ""
Write-Host "Hepsi gecti." -ForegroundColor Green
