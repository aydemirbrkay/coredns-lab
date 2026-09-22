<#
.SYNOPSIS
    DNS-over-TLS'i (DoT, port 853) giden yonde engeller. Once
    firewall-dot-izle.ps1 ile gozlem yapip strict modda cihaz olmadigini
    dogrula, sonra elle calistir.

.DESCRIPTION
    Windows Firewall'un "block" eylemi paketi sessizce dusurur (netsh'te
    "TCP RST gonder" secenegi yok), yani DoT deneyen istemci aninda degil
    kendi TCP zaman asimi kadar bekleyip duz DNS'e duser.

    Betik hangi cihazin Android "Private DNS - Strict" modunda oldugunu
    bilmez; onceden gozlem yapilmadiysa calistirma -- strict moddaki cihaz
    tum internetini kaybeder.

.PARAMETER KuralAdi
    Olusturulacak/aranacak firewall kural adi.

.EXAMPLE
    # YONETICI olarak, SADECE gozlem/dogrulama sonrasi:
    .\tools\firewall-dot-engelle.ps1

.NOTES
    Geri almak icin (bir cihaz internetini kaybederse ilk is budur):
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
