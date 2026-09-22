<#
.SYNOPSIS
    Yonlendirici/uyari sayfasinin (port 80) LAN'daki diger cihazlardan
    erisilebilir olmasi icin Windows Firewall'da acik bir gelen kural
    olusturur.

.DESCRIPTION
    Engellenen bir sorguda cihaz uyari sayfasina (Corefile'daki
    uyari_ip:uyari_port) yonlendirilir; sayfanin LAN'daki diger
    cihazlardan acilabilmesi icin gelen TCP 80 trafigi gerekir.

    Windows'un coredns-lab.exe icin otomatik olusturdugu genis "her port"
    kurali port 80'i zaten kapsiyor olabilir; buna guvenmek yerine dar ve
    acikca adlandirilmis ayri bir kural ekliyoruz: hangi portun neden acik
    oldugu kural listesinde okunabilir kalsin, genis kural kaldirilsa bile
    sayfa calissin.

    Kural zaten varsa ikinci kez eklenmez. Yonetici yetkisi gerekir.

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
    Kural Private profile sinirli: public agda (kafe vb.) disaridan port 80
    acilmasi istenmez. Ev agi Windows'ta "Public" isaretliyse kural
    eslesmez; ag profilini "Ozel (Private)" yapmak gerekir.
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
# Kural Private'a sinirli; aktif profil Private degilse kural eklense de
# eslesmeyecegini onceden soyluyoruz.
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
    # Get-NetConnectionProfile bazi surumlerde yok; uyari bilgi amacli, atlaniyor.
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
