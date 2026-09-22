<#
.SYNOPSIS
    Windows'ta UDP soketlerinin varsayilan alim (receive) arabellek
    boyutunu buyuterek, yuksek QPS altinda cekirdek seviyesinde sessiz
    paket kaybi riskini azaltir.

.DESCRIPTION
    Ne CoreDNS ne de bu depodaki kod UDP soketinde SO_RCVBUF ayarliyor,
    yani arabellek koddan buyutulemiyor. Kalan tek yol Windows'un
    varsayilan soket arabellegini (AFD\DefaultReceiveWindow) buyutmek --
    Linux'taki net.core.rmem_default'un karsiligi.

    Betik varsayilan olarak sadece raporlar; -Apply verilirse eski degeri
    basip onay ister. Degisiklik ancak yeniden baslatmadan sonra etkili
    olur (AFD parametreleri surucu yuklenirken okunuyor).

    Etkiyi olcmek icin yuk testi oncesi/sonrasi UDP "Receive Errors"
    sayacinin farkina bakilmali; sayac sistem geneli, mutlak degeri
    yaniltir.

.PARAMETER Apply
    Verilmezse sadece raporlar; verilirse onay alip kayit defterine yazar.

.PARAMETER YeniBoyutBayt
    Yeni DefaultReceiveWindow degeri (bayt). Varsayilan 1 MiB -- Windows
    varsayilani 8-16 KiB; cok daha buyugu sistem genelinde bosa bellek ayirir.

.EXAMPLE
    # Sadece mevcut durumu gor, hicbir sey degistirme:
    .\tools\udp-arabellek-ayarla.ps1

.EXAMPLE
    # YONETICI olarak acilmis bir PowerShell'de, degeri buyut:
    .\tools\udp-arabellek-ayarla.ps1 -Apply
    # ... ardindan makineyi yeniden baslat.

.NOTES
    Geri almak icin ekrana basilan "ESKI DEGER"i not al ve betigi
    -YeniBoyutBayt <eski deger> -Apply ile tekrar calistir.
#>
[CmdletBinding()]
param(
    [switch]$Apply,
    [int]$YeniBoyutBayt = 1048576
)

$ErrorActionPreference = 'Stop'

$afdYolu = 'HKLM:\SYSTEM\CurrentControlSet\Services\AFD\Parameters'
$anahtar = 'DefaultReceiveWindow'

Write-Host '--- Mevcut durum -----------------------------------------------'
try {
    $mevcut = Get-ItemProperty -Path $afdYolu -Name $anahtar -ErrorAction Stop
    $mevcutDeger = $mevcut.$anahtar
    Write-Host "AFD\$anahtar = $mevcutDeger bayt (~$([math]::Round($mevcutDeger/1024,1)) KiB)"
} catch {
    $mevcutDeger = $null
    Write-Host "AFD\$anahtar tanimli degil -- Windows dahili varsayilanini kullaniyor (genelde 8-16 KiB)."
}

Write-Host ''
Write-Host '--- Sistem geneli UDP hata sayaci (kiyaslama icin) --------------'
try {
    netstat -s -p udp | Select-String -Pattern 'Receive Errors|Alinan Hatalar'
} catch {
    Write-Warning "netstat calistirilamadi: $_"
}

Write-Host ''
if (-not $Apply) {
    Write-Host "Rapor modu (varsayilan). Degistirmek icin: -Apply -YeniBoyutBayt $YeniBoyutBayt" -ForegroundColor Yellow
    Write-Host "Degisiklik YENIDEN BASLATMA gerektirir ve YONETICI yetkisi ister."
    exit 0
}

# --- yonetici kontrolu ---------------------------------------------------
$kimlik = [Security.Principal.WindowsPrincipal][Security.Principal.WindowsIdentity]::GetCurrent()
if (-not $kimlik.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) {
    Write-Error @"
Bu betik -Apply ile YONETICI olarak calistirilmali.
PowerShell'i "Yonetici olarak calistir" ile acip tekrar dene:
  .\tools\udp-arabellek-ayarla.ps1 -Apply
"@
    exit 1
}

Write-Host "ESKI DEGER (geri almak icin not al): $(if ($null -eq $mevcutDeger) { '(tanimli degildi, Windows varsayilani gecerliydi)' } else { $mevcutDeger })" -ForegroundColor Cyan
Write-Host "YENI DEGER: $YeniBoyutBayt bayt (~$([math]::Round($YeniBoyutBayt/1024,1)) KiB)"
$onay = Read-Host 'Devam edilsin mi? (evet/hayir)'
if ($onay -ne 'evet') {
    Write-Host 'Iptal edildi, hicbir sey degistirilmedi.'
    exit 0
}

New-ItemProperty -Path $afdYolu -Name $anahtar -Value $YeniBoyutBayt -PropertyType DWord -Force | Out-Null
Write-Host "Yazildi. ETKILI OLMASI ICIN MAKINEYI YENIDEN BASLAT." -ForegroundColor Green
