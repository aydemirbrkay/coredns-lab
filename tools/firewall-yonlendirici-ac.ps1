<#
.SYNOPSIS
    Yonlendirici/uyari sayfasinin (port 80) LAN'daki diger cihazlardan
    erisilebilir olmasi icin Windows Firewall'da acik bir gelen kural
    olusturur.

.DESCRIPTION
    dnsfilter, engellenen/yonlendirilen bir sorgu icin cihazi
    Corefile'daki uyari_ip:uyari_port adresine (bkz. Corefile, varsayilan
    <LAN IP>:80) yonlendirir; o adreste "bu sayfayi goruntuleyemiyorsunuz"
    uyarisini gosteren bir HTTP sunucusu calisir (dnsfilter/uyari.html).

    Bu sayfanin agdaki BASKA cihazlardan (telefon, diger bilgisayarlar)
    acilabilmesi icin gelen TCP 80 trafiginin bu makineye ulasmasi
    gerekir. NOT: coredns-lab.exe icin Windows'un otomatik olusturdugu,
    TUM TCP portlarini kapsayan bir "Allow" kurali zaten var olabilir
    (Windows ilk calistirmada "Windows Defender Firewall bazi ozellikleri
    engelledi" uyarisinda "Izin ver" secilirse boyle bir kural olusur) --
    o kural zaten port 80'i de kapsar. Bu betik, o genis kapsamli kurala
    GUVENMEK YERINE, ControlPanel 8080 / CoreDNS TCP 53 kurallariyla AYNI
    desende, DAR kapsamli ve ACIKCA ADLANDIRILMIS bir port-80 kurali
    ekler -- boylece:
      - hangi portun neden acik oldugu "netsh advfirewall firewall show
        rule name=all" ciktisinda tek basina okunabilir,
      - genis "her port" kurali birisi tarafindan fark edilmeden
        kaldirilirsa (ornegin coredns-lab.exe programi Windows'a farkli
        bir yoldan taniyip eski kurali gecersiz kilarsa) yonlendirici
        sayfasi yine de calismaya devam eder.

    Betik YENIDEN CALISTIRILABILIR: kural zaten varsa ikinci kez
    eklemeye CALISMAZ, mevcut durumu raporlar.

    Yonetici yetkisi GEREKIR (gelen kural eklemek icin). Bu ortamda
    (sandbox'li Bash araci) yukseltilmis PowerShell calistirilamadigi
    icin betik SADECE elle, Yonetici olarak calistirilmasi icin
    hazirlanmistir -- otomatik calistirilmaz.

.PARAMETER Port
    Acilacak TCP portu. Corefile'daki uyari_port ile AYNI olmali.

.PARAMETER KuralAdi
    Olusturulacak/aranacak firewall kural adi.

.EXAMPLE
    # YONETICI olarak acilmis bir PowerShell'de:
    .\tools\firewall-yonlendirici-ac.ps1

.EXAMPLE
    .\tools\firewall-yonlendirici-ac.ps1 -Port 8081 -KuralAdi 'CoreDNS Yonlendirici 8081'

.NOTES
    Kural, mevcut "ControlPanel 8080" kuraliyla AYNI profile (Private)
    sinirlandirilir -- Public agda (kafe, havaalani vb.) bu makineye
    disaridan port 80 acmak istenmez. Ev agi Windows'ta "Public" olarak
    isaretliyse (yeni bir router/ag ilk baglandiginda varsayilan budur),
    kural eslesmez ve sayfa yine acilmaz -- bu durumda ag profilini
    "Ozel (Private)" yapmak gerekir (Ayarlar -> Ag ve Internet -> Wi-Fi/
    Ethernet -> agin ozellikleri -> Ag profili turu -> Ozel).
#>
[CmdletBinding()]
param(
    [int]$Port = 80,
    [string]$KuralAdi = 'CoreDNS Yonlendirici 80'
)

$ErrorActionPreference = 'Stop'

# --- yonetici kontrolu ---------------------------------------------------
$kimlik = [Security.Principal.WindowsPrincipal][Security.Principal.WindowsIdentity]::GetCurrent()
if (-not $kimlik.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) {
    Write-Error @"
Bu betik YONETICI olarak calistirilmali.

Gelen firewall kurali eklemek yukseltilmis yetki ister.
PowerShell'i "Yonetici olarak calistir" ile acip tekrar dene:
  .\tools\firewall-yonlendirici-ac.ps1
"@
    exit 1
}

# --- aktif ag profili uyarisi --------------------------------------------
# Kural Private'a sinirlandirilacak (asagida); aktif profil Private
# DEGILSE kural eklense bile eslesmeyecegini onceden bildiriyoruz --
# aksi halde kullanici "kurali ekledim ama hala calismiyor" ile sasirir.
try {
    $aktifProfil = Get-NetConnectionProfile | Select-Object -ExpandProperty NetworkCategory -First 1
    if ($aktifProfil -and $aktifProfil -ne 'Private') {
        Write-Warning @"
Aktif ag profili '$aktifProfil' (Private DEGIL). Bu betigin ekledigi
kural yalnizca Private profilde gecerli olacak -- ev aginin Windows'ta
"Ozel (Private)" olarak isaretli oldugundan emin ol, aksi halde port
$Port acik olsa bile yonlendirici sayfasi LAN'dan erisilemez kalir.
"@
    }
} catch {
    # Get-NetConnectionProfile bazi eski/sunucu surumlerinde yok --
    # bilgi amacli bir uyari oldugu icin sessizce atlaniyor.
}

# --- var mi diye kontrol et (idempotent) ---------------------------------
$eskiTercih = $ErrorActionPreference
$ErrorActionPreference = 'Continue'
netsh advfirewall firewall show rule name="$KuralAdi" *> $null
$varMi = ($LASTEXITCODE -eq 0)
$ErrorActionPreference = $eskiTercih

if ($varMi) {
    Write-Host "Kural zaten var, tekrar eklenmiyor: $KuralAdi" -ForegroundColor Green
} else {
    Write-Host "Kural ekleniyor: $KuralAdi (TCP $Port, Private)"
    netsh advfirewall firewall add rule `
        name="$KuralAdi" `
        dir=in `
        action=allow `
        protocol=TCP `
        localport=$Port `
        profile=private | Out-Null
    if ($LASTEXITCODE -ne 0) {
        Write-Error "Kural eklenemedi (netsh cikis kodu: $LASTEXITCODE)."
        exit 1
    }
    Write-Host "Kural eklendi: $KuralAdi" -ForegroundColor Green
}

Write-Host ""
Write-Host "Dogrulama: baska bir LAN cihazindan (telefon/tablet tarayicisi) su adresi ac:"
Write-Host "  http://<bu-makinenin-LAN-IP-adresi>:$Port/"
Write-Host "Corefile'daki uyari_ip ile ayni IP olmali."
