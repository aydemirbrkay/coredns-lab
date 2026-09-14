<#
.SYNOPSIS
    DNS-over-TLS (DoT, port 853) denemelerini ENGELLEMEDEN, yalnizca
    LOGLAR -- bu ag uzerindeki hangi cihazlarin fiilen DoT kullandigini
    ogrenmek icin pasif bir gozlem araci.

.DESCRIPTION
    Bu betik docs/2026-09-10-doh-dot-karar-notu.md'deki katmanli
    yaklasimin 1. adimidir: DoT'u dogrudan engellemeden ONCE hangi
    cihazlarin onu fiilen denedigini gormek gerekir. Sebebi:

    Android "Private DNS - Strict" modu (ve bazi kurumsal MDM profilleri)
    bir cihaza BELIRLI bir DoT sunucusu atadiginda, o sunucuya
    baglanamazsa cihaz HICBIR ag trafigine izin VERMEZ (fail-closed --
    "Otomatik" moddan farkli). Port 853'u kosulsuz engellemek boyle bir
    cihazi filtreyi atlatmak yerine TUM internetini kaybettirir. Bu
    betik hicbir sey ENGELLEMEZ -- yalnizca ALLOW kural + loglama ekler,
    boylece bir-iki hafta gozlemleyip "kimse strict modda degil" ya da
    "su cihazlar strict modda, once onlarin ayari degismeli" sonucuna
    VERI ile varilabilir. Gercek engelleme (tools/firewall-dot-engelle.ps1)
    bu gozlemden SONRA, ayri bir betik olarak elle calistirilir.

    Windows Firewall gunlugu varsayilan olarak KAPALIDIR ve varsayilan
    boyutu (4 KB) saniyeler icinde dolar -- bu betik loglamayi acar VE
    makul bir boyuta (8 MB) buyutur.

.PARAMETER KuralAdi
    Olusturulacak/aranacak firewall kural adi (yalniz ALLOW + log,
    hicbir trafigi degistirmez).

.EXAMPLE
    # YONETICI olarak acilmis bir PowerShell'de:
    .\tools\firewall-dot-izle.ps1

.EXAMPLE
    # Bir-iki hafta sonra logu incele:
    Get-Content "$env:SystemRoot\System32\LogFiles\Firewall\pfirewall.log" -Tail 200 |
        Select-String ':853 '

.NOTES
    Bu betik GERI ALINABILIR: kurali kaldirmak icin
    `netsh advfirewall firewall delete rule name="<KuralAdi>"`.
    Log dosyasi ayarini geri almak icin
    `netsh advfirewall set allprofiles logging droppedconnections disable`
    (bu betigin ACTIGI "successful connections" loglamasini kapatir --
    dropped connections zaten varsayilan olarak izlenmiyordu, DOKUNULMADI).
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
    # allow + log: hicbir trafigi degistirmez, yalnizca eslesen baglantilari
    # yukaridaki logging ayari sayesinde dosyaya yazdirir.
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
