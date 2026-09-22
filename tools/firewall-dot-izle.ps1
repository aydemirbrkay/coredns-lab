<#
.SYNOPSIS
    DNS-over-TLS (DoT, port 853) denemelerini ENGELLEMEDEN, yalnizca
    LOGLAR -- bu ag uzerindeki hangi cihazlarin fiilen DoT kullandigini
    ogrenmek icin pasif bir gozlem araci.

.DESCRIPTION
    DoT'u engellemeden once hangi cihazlarin onu denedigini gormek icin:
    Android "Private DNS - Strict" modundaki bir cihaz atanan DoT
    sunucusuna baglanamazsa hicbir trafige izin vermez, yani port 853'u
    kosulsuz engellemek o cihazin internetini tumden keser. Bu betik
    hicbir sey engellemez, yalnizca ALLOW kural + loglama ekler; gercek
    engelleme firewall-dot-engelle.ps1 ile ayrica yapilir.

    Windows Firewall gunlugu varsayilan kapali ve 4 KB'lik dosyasi
    saniyeler icinde doluyor; betik loglamayi acip boyutu 8 MB'a cikarir.

.PARAMETER KuralAdi
    Olusturulacak/aranacak firewall kural adi.

.EXAMPLE
    # YONETICI olarak acilmis bir PowerShell'de:
    .\tools\firewall-dot-izle.ps1

.EXAMPLE
    # Bir-iki hafta sonra logu incele:
    Get-Content "$env:SystemRoot\System32\LogFiles\Firewall\pfirewall.log" -Tail 200 |
        Select-String ':853 '

.NOTES
    Geri almak icin:
      netsh advfirewall firewall delete rule name="<KuralAdi>"
      netsh advfirewall set allprofiles logging successfulconnections disable
#>
[CmdletBinding()]
param(
    [string]$KuralAdi = 'CoreDNS DoT Izleme (853, ALLOW+LOG)'
)

$ErrorActionPreference = 'Stop'

# --- yonetici kontrolu ---------------------------------------------------
$kimlik = [Security.Principal.WindowsPrincipal][Security.Principal.WindowsIdentity]::GetCurrent()
if (-not $kimlik.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) {
    Write-Error @"
Bu betik YONETICI olarak calistirilmali.
PowerShell'i "Yonetici olarak calistir" ile acip tekrar dene:
  .\tools\firewall-dot-izle.ps1
"@
    exit 1
}

# --- basarili baglanti loglamasini ac (varsayilan KAPALI) ----------------
Write-Host 'Firewall gunlugu ayarlaniyor (basarili baglantilar loglanacak, boyut 8 MB)...'
netsh advfirewall set allprofiles logging successfulconnections enable | Out-Null
netsh advfirewall set allprofiles logging maxfilesize 8192 | Out-Null

$logYolu = "$env:SystemRoot\System32\LogFiles\Firewall\pfirewall.log"
Write-Host "Log dosyasi: $logYolu"

# --- var mi diye kontrol et (idempotent) ---------------------------------
$eskiTercih = $ErrorActionPreference
$ErrorActionPreference = 'Continue'
netsh advfirewall firewall show rule name="$KuralAdi" *> $null
$varMi = ($LASTEXITCODE -eq 0)
$ErrorActionPreference = $eskiTercih

if ($varMi) {
    Write-Host "Kural zaten var, tekrar eklenmiyor: $KuralAdi" -ForegroundColor Green
} else {
    # allow + log: trafigi degistirmez, eslesen baglantilari dosyaya yazar.
    netsh advfirewall firewall add rule `
        name="$KuralAdi" `
        dir=out `
        action=allow `
        protocol=TCP `
        remoteport=853 | Out-Null
    if ($LASTEXITCODE -ne 0) {
        Write-Error "Kural eklenemedi (netsh cikis kodu: $LASTEXITCODE)."
        exit 1
    }
    Write-Host "Kural eklendi: $KuralAdi" -ForegroundColor Green
}

Write-Host ''
Write-Host 'Bir-iki hafta sonra hangi cihazlarin DoT denedigini gormek icin:'
Write-Host "  Get-Content `"$logYolu`" -Tail 500 | Select-String ':853 '"
Write-Host ''
Write-Host 'Sonrasi icin bkz. docs/2026-09-10-doh-dot-karar-notu.md.'
