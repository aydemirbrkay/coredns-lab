<#
.SYNOPSIS
    coredns-lab.exe'yi NSSM ile bir Windows servisi olarak kaydeder (M9).

.DESCRIPTION
    Servis olarak kaydedilince coredns-lab acilista otomatik baslar,
    cokerse NSSM yeniden baslatir, konsol ciktisi donen log dosyalarina
    yazilir. sc.exe yerine NSSM: coredns-lab.exe siradan bir konsol
    programi, SCM'in bekledigi servis handshake'ini uygulamiyor.

    Servis zaten kayitliysa betik raporlayip cikar; yeniden yapilandirmak
    icin once -Kaldir. Elle baslatilmis bir surec varsa uyarir ama
    durdurmaz -- ayni arayuze iki surec baglanamaz, karar kullanicinin.

    Yonetici yetkisi gerekir.

.PARAMETER IkiliYol
    coredns-lab.exe'nin tam yolu. Varsayilan: bu betigin ust dizinindeki
    (repo koku) coredns-lab.exe.

.PARAMETER CorefileYol
    Kullanilacak Corefile'in tam yolu. Varsayilan: repo kokundeki Corefile.

.PARAMETER CalismaDizini
    Servisin calisma dizini (NSSM AppDirectory) -- Corefile'daki goreli
    yollar buna gore cozulur. Varsayilan: repo koku.

.PARAMETER ServisAdi
    Windows servis adi (Get-Service ile gorunecek).

.PARAMETER LogDizini
    stdout/stderr log dosyalarinin yazilacagi dizin. Varsayilan:
    CalismaDizini\data\servis-loglari.

.PARAMETER Kaldir
    Servisi kurmak yerine kaldirir; log dosyalarina dokunmaz.

.PARAMETER Sikilastir
    coredns-lab.exe, Corefile ve env dosyalarinda (openobserve.env,
    geoip.env) BUILTIN\Users yazma izni bulunursa, kurulumla DEVAM ETMEK
    yerine durup bu anahtari onermek varsayilan davranistir; bu anahtar
    verilirse bulunan izinler sikilastirilir ve kuruluma devam edilir.

.EXAMPLE
    # YONETICI olarak acilmis bir PowerShell'de:
    .\tools\windows-servis-kur.ps1

.EXAMPLE
    .\tools\windows-servis-kur.ps1 -Kaldir

.NOTES
    NSSM kurulu degilse betik ne yapilmasi gerektigini soyleyip cikar.
    Kurulumdan sonra servis baslatilmaz; "simdi baslat" adimi kullaniciya
    kalir, betik agdaki DNS'i kendi basina kesmez.
#>
[CmdletBinding()]
param(
    [string]$IkiliYol,
    [string]$CorefileYol,
    [string]$CalismaDizini,
    [string]$ServisAdi = 'CoreDNSLab',
    [string]$LogDizini,
    [switch]$Kaldir,
    [switch]$Sikilastir
)

$ErrorActionPreference = 'Stop'

. (Join-Path $PSScriptRoot 'izin-ortak.ps1')

# Varsayilanlar govdede cozuluyor: $PSScriptRoot param() blogunda henuz
# dolu olmayabiliyor (PowerShell 5.1).
$repoKoku = Split-Path -Parent $PSScriptRoot
if (-not $IkiliYol) { $IkiliYol = Join-Path $repoKoku 'coredns-lab.exe' }
if (-not $CorefileYol) { $CorefileYol = Join-Path $repoKoku 'Corefile' }
if (-not $CalismaDizini) { $CalismaDizini = $repoKoku }
if (-not $LogDizini) { $LogDizini = Join-Path $CalismaDizini 'data\servis-loglari' }

# --- yonetici kontrolu ----------------------------------------------------
$kimlik = [Security.Principal.WindowsPrincipal][Security.Principal.WindowsIdentity]::GetCurrent()
if (-not $kimlik.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) {
    Write-Error @"
Bu betik YONETICI olarak calistirilmali.

Servis kaydi/kaldirimi yukseltilmis yetki ister. PowerShell'i "Yonetici
olarak calistir" ile acip tekrar dene:
  .\tools\windows-servis-kur.ps1
"@
    exit 1
}

# --- izinler sikilastirilmis mi? (bulgu Ö11) --------------------------------
# Yalnizca KURULUM yolunda: -Kaldir hicbir dosyaya YAZMIYOR, bu kontrole
# ihtiyaci yok. Servis LocalSystem olarak calisir (NSSM varsayilani) --
# bu zaten en genis yerel yetki, ama ikili/Corefile/sir dosyalari TUM
# yerel kullanicilara (BUILTIN\Users) ACIK kalirsa, servis hesabindan
# BAGIMSIZ olarak makinedeki herhangi bir hesap bunlari degistirebilir
# ya da (env dosyalarinda) okuyabilir.
if (-not $Kaldir) {
    $denetlenecekler = @($IkiliYol, $CorefileYol)
    foreach ($envAdi in @('openobserve.env', 'geoip.env')) {
        $denetlenecekler += Join-Path $repoKoku $envAdi
    }
    $genisIzinli = @($denetlenecekler | Where-Object { (Test-Path -LiteralPath $_) -and (BuiltinUsersYazabiliyorMu $_) })

    if ($genisIzinli.Count -gt 0) {
        if (-not $Sikilastir) {
            Write-Error @"
Su dosyalarda BUILTIN\Users (bu makinedeki TUM yerel hesaplar) yazma
izni var:

$($genisIzinli -join "`n")

Servis LocalSystem olarak calisir ve bu dosyalara bagimli; TUM yerel
hesaplarin bunlari degistirebilmesi (ikili/Corefile icin) ya da
okuyabilmesi (env dosyalarindaki sirlar icin) bulgu Ö11'in riski.

Kuruluma devam etmek icin izinleri sikilastirip tekrar calistir:
  .\tools\windows-servis-kur.ps1 -Sikilastir
"@
            exit 1
        }
        foreach ($yol in $genisIzinli) {
            Sikilastir-Izin $yol
            Write-Host "izinler sikilastirildi: $yol" -ForegroundColor Green
        }
    }
}

# --- NSSM kurulu mu? --------------------------------------------------------
$nssmKomut = Get-Command nssm.exe -ErrorAction SilentlyContinue
if (-not $nssmKomut) {
    Write-Error @"
NSSM (Non-Sucking Service Manager) bulunamadi -- PATH'te 'nssm.exe' yok.

coredns-lab.exe siradan bir konsol programi oldugu icin Windows'un servis
altyapisiyla dogrudan konusamiyor; NSSM bu ikisi arasindaki sarmalayici.

Kurulum secenekleri:
  1. winget ile:      winget install NSSM.NSSM
  2. Elle indir:       https://nssm.cc/download (zip'ten nssm.exe'yi
                        PATH'e ekli bir dizine, orn. C:\Windows\System32,
                        kopyala -- 64-bit icin win64 klasorundeki dosya)

Kurduktan sonra bu betigi tekrar calistir:
  .\tools\windows-servis-kur.ps1
"@
    exit 1
}
Write-Host "NSSM bulundu: $($nssmKomut.Source)" -ForegroundColor Green

# --- servis zaten var mi? ---------------------------------------------------
$mevcutServis = Get-Service -Name $ServisAdi -ErrorAction SilentlyContinue

if ($Kaldir) {
    # --- KALDIRMA YOLU ------------------------------------------------------
    if (-not $mevcutServis) {
        Write-Host "Servis zaten yok, kaldirilacak bir sey bulunamadi: $ServisAdi"
        exit 0
    }
    if ($mevcutServis.Status -eq 'Running') {
        Write-Host "Servis durduruluyor: $ServisAdi"
        Stop-Service -Name $ServisAdi -Force
        Start-Sleep -Seconds 2
    }
    & nssm remove $ServisAdi confirm | Out-Null
    if ($LASTEXITCODE -ne 0) {
        Write-Error "servis kaldirilamadi: $ServisAdi (NSSM cikis kodu $LASTEXITCODE)"
        exit 1
    }
    Write-Host "Servis kaldirildi: $ServisAdi" -ForegroundColor Green
    exit 0
}

# --- KURULUM YOLU ------------------------------------------------------------
if ($mevcutServis) {
    Write-Error @"
Servis zaten kayitli: $ServisAdi (durum: $($mevcutServis.Status))

Yeniden yapilandirmak icin once kaldir:
  .\tools\windows-servis-kur.ps1 -Kaldir
sonra bu betigi tekrar calistir.
"@
    exit 1
}

if (-not (Test-Path -LiteralPath $IkiliYol)) {
    Write-Error @"
coredns-lab.exe bulunamadi: $IkiliYol

Once derle:
  go build -o coredns-lab.exe .
"@
    exit 1
}
if (-not (Test-Path -LiteralPath $CorefileYol)) {
    Write-Error "Corefile bulunamadi: $CorefileYol"
    exit 1
}

# --- ELLE calisan bir surec var mi? -----------------------------------------
# Ayni arayuze iki surec baglanamaz; sadece uyariyoruz, durdurmuyoruz.
$ikiliAdi = [System.IO.Path]::GetFileNameWithoutExtension($IkiliYol)
$calisanSurec = Get-Process -Name $ikiliAdi -ErrorAction SilentlyContinue
if ($calisanSurec) {
    Write-Warning @"
coredns-lab.exe ELLE baslatilmis, su an calisiyor (PID: $($calisanSurec.Id -join ', ')).

Servis kurulacak ama HEMEN baslatilmayacak -- ayni Corefile'daki ayni
arayuze iki surec birden baglanamaz. Servisi devreye almadan once ELLE
calisan sureci kendin durdurmalisin (bu, o an DNS'ini bu makineden alan
cihazlarda KISA bir kesintiye yol acar):

  Stop-Process -Id $($calisanSurec.Id -join ',')

Sonra servisi baslat:
  Start-Service -Name $ServisAdi
"@
}

New-Item -ItemType Directory -Force -Path $LogDizini | Out-Null

Write-Host "Servis kaydediliyor: $ServisAdi"
& nssm install $ServisAdi $IkiliYol "-conf `"$CorefileYol`""
if ($LASTEXITCODE -ne 0) {
    Write-Error "servis kaydedilemedi (NSSM cikis kodu $LASTEXITCODE)"
    exit 1
}

& nssm set $ServisAdi AppDirectory $CalismaDizini | Out-Null
& nssm set $ServisAdi DisplayName 'CoreDNS Lab (Ev DNS Filtreleme)' | Out-Null
& nssm set $ServisAdi Description 'Ev agi icin DNS sorgu kaydi + kategori/zaman-plani tabanli filtreleme. coredns-lab (M9).' | Out-Null
& nssm set $ServisAdi Start SERVICE_AUTO_START | Out-Null

# Cokme sonrasi yeniden baslatma. Throttle: 90 saniye icinde cokerse NSSM
# geri cekilir, bozuk config surekli yeniden baslama dongusune girmesin.
& nssm set $ServisAdi AppExit Default Restart | Out-Null
& nssm set $ServisAdi AppRestartDelay 5000 | Out-Null
& nssm set $ServisAdi AppThrottle 90000 | Out-Null

# stdout/stderr: servis modunda konsol penceresi olmadigi icin tum cikti
# bu dosyalara gider. 10 MB'i asinca eskisi .old'a tasinir.
$stdoutYol = Join-Path $LogDizini 'coredns-lab.out.log'
$stderrYol = Join-Path $LogDizini 'coredns-lab.err.log'
& nssm set $ServisAdi AppStdout $stdoutYol | Out-Null
& nssm set $ServisAdi AppStderr $stderrYol | Out-Null
& nssm set $ServisAdi AppRotateFiles 1 | Out-Null
& nssm set $ServisAdi AppRotateOnline 1 | Out-Null
& nssm set $ServisAdi AppRotateBytes 10485760 | Out-Null

Write-Host ""
Write-Host "Servis kaydedildi: $ServisAdi" -ForegroundColor Green
Write-Host "  Ikili        : $IkiliYol"
Write-Host "  Corefile     : $CorefileYol"
Write-Host "  Calisma dizini: $CalismaDizini"
Write-Host "  Loglar       : $LogDizini"
Write-Host ""
if (-not $calisanSurec) {
    Write-Host "ELLE calisan bir surec bulunamadi -- guvenle simdi baslatabilirsin:"
    Write-Host "  Start-Service -Name $ServisAdi"
} else {
    Write-Host "ELLE calisan sureci once durdurup SONRA servisi baslat (yukaridaki uyariya bak)." -ForegroundColor Yellow
}
