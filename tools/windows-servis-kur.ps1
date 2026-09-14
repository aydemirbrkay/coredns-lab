<#
.SYNOPSIS
    coredns-lab.exe'yi NSSM ile bir Windows servisi olarak kaydeder (M9).

.DESCRIPTION
    Su an DNS filtreleme yalnizca ELLE (Start-Process/dogrudan calistirma)
    baslatiliyor -- bilgisayar yeniden baslarsa ya da islem cokerse
    filtreleme SESSIZCE durur, kendiliginden geri gelmez. Bu betik
    coredns-lab.exe'yi NSSM (https://nssm.cc) araciligiyla bir Windows
    servisi olarak kaydeder:

      - Windows acilista OTOMATIK baslar (kullanici oturum acmasa bile).
      - Islem COKERSE NSSM birkac saniye icinde YENIDEN baslatir.
      - stdout/stderr (Corefile'daki "console on" ciktisi dahil) donen
        log dosyalarina yazilir -- konsol penceresi olmadigi icin bu
        olmadan hicbir cikti gorunmezdi.

    NSSM SEcILDI (cIplak "sc.exe create" DEGIL): coredns-lab.exe sIradan
    bir konsol programI, Windows Service Control Manager'In bekledigi
    servis geri cagrIlarInI (Start/Stop/Pause handshake) KENDISI
    UYGULAMIYOR -- sc.exe ile kaydedilirse Windows onu birkac saniye
    icinde "yanIt vermedi" diyip BASLATAMAZ. NSSM bu farkI kapatan,
    yaygIn kullanilan bir sarmalayIcI (Non-Sucking Service Manager):
    programI kendi baslatIp SCM'e onun yerine o cevap verir.

    Betik YENIDEN CALISTIRILABILIR degil -- servis zaten varsa raporlayip
    CIKAR (yeniden yapilandirmak icin once -Kaldir ile kaldir).

    PORT CAKISMASI UYARISI: bu betik calistirildiginda coredns-lab.exe
    ELLE baslatilmis bir surecin CALISIR durumda olmasi COK olasi (bugune
    kadarki tek baslatma yontemi buydu). Servis baslatildiginda AYNI
    Corefile'daki AYNI arayuze (bind Wi-Fi 127.0.0.1) bagLanmaya
    calisacagi icin IKISI AYNI ANDA calisamaz -- betik once ELLE calisan
    bir surec olup olmadigini kontrol eder ve varsa DURDURMADAN once
    UYARIR (bu makinenin DNS'ini o an kullanan cihazlarin kisa bir kesinti
    yasayacagini bilerek onaylaman icin).

    Yonetici yetkisi GEREKIR (servis kaydi icin). Bu ortamda (sandbox'li
    Bash araci) yukseltilmis PowerShell calistirilamadigi icin betik
    SADECE elle, Yonetici olarak calistirilmasi icin hazirlanmistir --
    otomatik calistirilmaz.

.PARAMETER IkiliYol
    coredns-lab.exe'nin tam yolu. Varsayilan: bu betigin ust dizinindeki
    (repo koku) coredns-lab.exe.

.PARAMETER CorefileYol
    Kullanilacak Corefile'in tam yolu. Varsayilan: repo kokundeki Corefile.

.PARAMETER CalismaDizini
    Servisin CALISMA DIZINI (NSSM AppDirectory) -- Corefile'daki TUM
    goreli yollar (data/querylog.db, GeoLite2-Country.mmdb,
    openobserve.env...) buna gore cozulur, YANLIS ayarlanirsa servis
    Corefile'i bulsa bile calisma-zamani dosyalarini goremez. Varsayilan:
    repo koku.

.PARAMETER ServisAdi
    Windows servis adi (Get-Service ile gorunecek).

.PARAMETER LogDizini
    stdout/stderr log dosyalarinin yazilacagi dizin. Varsayilan:
    CalismaDizini\data\servis-loglari.

.PARAMETER Kaldir
    Verilirse servisi kurmak yerine KALDIRIR (once durdurur, sonra NSSM
    ile siler). Log dosyalarina DOKUNMAZ.

.EXAMPLE
    # YONETICI olarak acilmis bir PowerShell'de:
    .\tools\windows-servis-kur.ps1

.EXAMPLE
    .\tools\windows-servis-kur.ps1 -Kaldir

.NOTES
    NSSM bu makinede kurulu degilse betik actionable bir mesajla cikar
    (asagida). Kurulumdan SONRA servis hemen baslatilmiyor -- ELLE calisan
    surecin durumuna gore kullaniciya son bir "simdi baslat" adimi
    birakiliyor, betik kendi basina agdaki cihazlarin DNS'ini kesintiye
    UGRATMIYOR.
#>
[CmdletBinding()]
param(
    [string]$IkiliYol,
    [string]$CorefileYol,
    [string]$CalismaDizini,
    [string]$ServisAdi = 'CoreDNSLab',
    [string]$LogDizini,
    [switch]$Kaldir
)

$ErrorActionPreference = 'Stop'

# Varsayilanlar govdede cozuluyor: $PSScriptRoot param() blogunda henuz
# dolu olmayabiliyor (PowerShell 5.1) -- tools/openobserve-baslat.ps1 ile
# AYNI desen.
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
# Ayni Corefile'daki ayni arayuze (bind Wi-Fi 127.0.0.1) IKI surec BIRDEN
# baglanamaz -- servis kurulumundan SONRA kullanici "simdi baslat" derse
# bu cakisma sessizce basarisiz olur. Once bilgilendiriyoruz, KENDIMIZ
# DURDURMUYORUZ (agdaki cihazlarin DNS'ini o an kullanan bir sureci
# betigin kendisi kesintiye ugratmamali -- karar kullaniciya kaliyor).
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

# Cokme sonrasi YENIDEN BASLATMA: NSSM varsayilani zaten "Restart" ama
# aciklikla ayarliyoruz. Throttle: 90 saniye icinde cokerse "cok hizli
# cokuyor" sayilip NSSM'in kendi geri-cekilme mantigina birakilir --
# boylece bozuk bir Corefile/config surekli-yeniden-baslama donguSune
# girip CPU tuketmez.
& nssm set $ServisAdi AppExit Default Restart | Out-Null
& nssm set $ServisAdi AppRestartDelay 5000 | Out-Null
& nssm set $ServisAdi AppThrottle 90000 | Out-Null

# stdout/stderr: "console on" ciktisi dahil TUM konsol ciktisi bu
# dosyalara gider (servis modunda gorunecek konsol penceresi yok).
# Donme: dosya 10 MB'i asinca eskisi .old'a tasinir -- sinirsiz buyumeyi
# engeller (querylog/sink.go'daki disk kuyrugu ust siniriyla AYNI ilke:
# kalici loglama bile sinirsiz olmamali).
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
