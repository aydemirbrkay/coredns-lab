<#
.SYNOPSIS
    DNS-over-TLS'i (DoT, port 853) giden yonde ENGELLER -- SADECE
    tools/firewall-dot-izle.ps1 ile bir-iki hafta gozlem yapip hangi
    cihazlarin DoT kullandigini VE bunlarin "strict" modda olmadigini
    dogruladiktan SONRA, elle calistir.

.DESCRIPTION
    docs/2026-09-10-doh-dot-karar-notu.md'deki katmanli yaklasimin
    3. (son) adimi. ONEMLI KISIT: Windows Firewall'un "block" eylemi
    paketi SESSIZCE DUSURUR (drop) -- Linux iptables'in REJECT
    hedefinin aksine, netsh'te "TCP RST gonder" secenegi YOK. Yani
    "Otomatik/firsatci" DoT deneyen bir istemci (buyuk cogunluk) ANINDA
    degil, kendi TCP baglanti zaman asimi suresi kadar (genelde birkac
    saniye) bekleyip DUZ DNS'e duser -- bu, hicbir sekilde engellemesiz
    kalmaktan iyi ama "aninda" degil, durustce boyle belgeleniyor.

    ANDROID "PRIVATE DNS - STRICT" RISKI HALA GECERLI: bu betik hangi
    cihazin strict modda oldugunu BILMEZ. tools/firewall-dot-izle.ps1
    ile onceden gozlem yapilmadiysa VE gozlemde bulunan cihazlarin
    "Otomatik" moda cekildigi teyit edilmediyse bu betigi CALISTIRMA --
    strict moddaki bir cihaz interneti TAMAMEN kaybeder.

.PARAMETER KuralAdi
    Olusturulacak/aranacak firewall kural adi.

.EXAMPLE
    # YONETICI olarak, SADECE gozlem/dogrulama sonrasi:
    .\tools\firewall-dot-engelle.ps1

.NOTES
    Geri almak icin (herhangi bir cihaz internetini kaybederse ILK
    yapilacak sey budur):
      netsh advfirewall firewall delete rule name="<KuralAdi>"
#>
[CmdletBinding()]
param(
    [string]$KuralAdi = 'CoreDNS DoT Engelle (853)'
)

$ErrorActionPreference = 'Stop'

$kimlik = [Security.Principal.WindowsPrincipal][Security.Principal.WindowsIdentity]::GetCurrent()
if (-not $kimlik.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) {
    Write-Error @"
Bu betik YONETICI olarak calistirilmali.
PowerShell'i "Yonetici olarak calistir" ile acip tekrar dene:
  .\tools\firewall-dot-engelle.ps1
"@
    exit 1
}

Write-Warning @'
Bu betik giden port 853'u (DoT) ENGELLEYECEK.

DEVAM ETMEDEN ONCE:
  1. tools/firewall-dot-izle.ps1 ile en az bir-iki hafta gozlem yaptin mi?
  2. Loglanan cihazlardan HERHANGI biri Android "Private DNS - Strict"
     (ya da benzeri fail-closed) modda mi? Oyleyse o cihazin ayarini
     "Otomatik" yapmadan bu betigi calistirma -- o cihaz TUM internetini
     kaybeder.
'@
$onay = Read-Host 'Yukaridaki iki maddeyi dogruladin mi? (evet/hayir)'
if ($onay -ne 'evet') {
    Write-Host 'Iptal edildi, hicbir sey degistirilmedi.'
    exit 0
}

$eskiTercih = $ErrorActionPreference
$ErrorActionPreference = 'Continue'
netsh advfirewall firewall show rule name="$KuralAdi" *> $null
$varMi = ($LASTEXITCODE -eq 0)
$ErrorActionPreference = $eskiTercih

if ($varMi) {
    Write-Host "Kural zaten var, tekrar eklenmiyor: $KuralAdi" -ForegroundColor Green
} else {
    netsh advfirewall firewall add rule `
        name="$KuralAdi" `
        dir=out `
        action=block `
        protocol=TCP `
        remoteport=853 | Out-Null
    if ($LASTEXITCODE -ne 0) {
        Write-Error "Kural eklenemedi (netsh cikis kodu: $LASTEXITCODE)."
        exit 1
    }
    Write-Host "Kural eklendi: $KuralAdi (giden TCP 853 ENGELLI)" -ForegroundColor Yellow
}

Write-Host ''
Write-Host 'Geri almak icin:'
Write-Host "  netsh advfirewall firewall delete rule name=`"$KuralAdi`""
