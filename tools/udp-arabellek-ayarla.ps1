<#
.SYNOPSIS
    Windows'ta UDP soketlerinin varsayilan alim (receive) arabellek
    boyutunu buyuterek, yuksek QPS altinda cekirdek seviyesinde sessiz
    paket kaybi riskini azaltir.

.DESCRIPTION
    Bu depodaki hicbir Go kodu (CoreDNS'in kendisi de dahil) UDP soketi
    acarken SetReadBuffer/SO_RCVBUF cagirmiyor -- coredns@v1.14.6 ve
    miekg/dns@v1.1.72 kutuphanelerinde de boyle bir cagri yok, ve bu
    depodaki hicbir eklentinin ham net.PacketConn'a erisimi de yok (bkz.
    docs/2026-09-10-yuk-bellek-dogruluk-test-plani.md, madde 4a). Yani
    "SO_RCVBUF'u koddan ayarla" secenegi YOK -- Go/CoreDNS'i fork etmeden
    bu proje icinden duzeltilemez.

    Geriye kalan tek lever: Windows'un, uygulama SO_RCVBUF cagirmadiginda
    kullandigi VARSAYILAN soket arabellek boyutunu (AFD parametresi
    DefaultReceiveWindow) buyutmek. Bu, Linux'taki
    "sysctl net.core.rmem_default" ile ES DEGER bir ayar -- Windows'ta
    Linux'un net.core.rmem_max'ina birebir karsilik gelen tek bir sysctl
    YOK, ama AFD'nin varsayilan pencere boyutu ayni rolu oynar.

    Bu betik VARSAYILAN OLARAK SADECE RAPORLAR (hicbir sey degistirmez).
    Degisiklik yapmak icin ACIKCA -Apply gecmek gerekir; o zaman da
    kayit defteri yazmadan once ESKI degeri ekrana basar (elle geri
    almak icin) ve bir onay ister.

    ETKI ICIN YENIDEN BASLATMA GEREKIR: AFD parametreleri surucu
    yuklenirken okunur, calisirken degil -- degisiklik ancak bir sonraki
    yeniden baslatmadan sonra etkili olur.

    DOGRULAMA: bu betik kaybi SIFIRLAMAZ, yalnizca arabellegi buyutur.
    Gercek etkiyi olcmek icin yuk testi ONCESI/SONRASI
    GET /api/health'teki "udp.giris_hatasi" sayacinin FARKINA (mutlak
    degerine degil -- bu sayac SISTEM GENELIDIR, yalniz bizim soketimiz
    degil, bkz. querylog/udpsayac_windows.go) bakilmali. Windows'un kendi
    "netstat -s -p udp" ciktisindaki "Receive Errors" ayni sayacin ham
    halidir.

.PARAMETER Apply
    Verilmezse SADECE mevcut degeri ve onerilen degeri raporlar.
    Verilirse kayit defterine yazar (onay ister) -- YENIDEN BASLATMA
    GEREKTIRIR.

.PARAMETER YeniBoyutBayt
    Yeni DefaultReceiveWindow degeri (bayt). Varsayilan 1048576 (1 MiB) --
    Windows varsayilani (genelde 8-16 KiB) ile karsilastirildiginda
    yuksek QPS'li bir DNS sunucusu icin makul bir buyutme; asiri
    buyutmek (orn. yuz MB) sistem genelinde gereksiz bellek ayirir,
    onerilmez.

.EXAMPLE
    # Sadece mevcut durumu gor, hicbir sey degistirme:
    .\tools\udp-arabellek-ayarla.ps1

.EXAMPLE
    # YONETICI olarak acilmis bir PowerShell'de, degeri buyut:
    .\tools\udp-arabellek-ayarla.ps1 -Apply
    # ... ardindan makineyi yeniden baslat.

.NOTES
    Bu betik geri alinabilir: -Apply calistirilmadan once yazdigi "ESKI
    DEGER" satirini not al, geri almak icin ayni betigi
    -YeniBoyutBayt <eski deger> ile tekrar -Apply ile calistir.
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
