<#
.SYNOPSIS
    coredns-lab veritabani dosyalarinin erisim izinlerini daraltir.

.DESCRIPTION
    Sorun: dosyalar Masaustu altinda durdugu icin izinleri oradan miras
    aliyor ve BUILTIN\Users grubuna "Modify" veriliyor. Yani yonetici
    yetkisi GEREKMEDEN:

      - makinedeki ikinci bir Windows hesabi,
      - senin hesabinla calisan herhangi bir program (yedekleme araci,
        senkronizasyon istemcisi, bilgi hirsizi zararlisi)

    tum hane halkinin gezinti gecmisini (querylog.db), parola hash'lerini
    ve DENETIM KAYDINI (auth.db) okuyabilir, degistirebilir, silebilir.

    Bu betik kalitimi kapatir ve erisimi sunlarla sinirlar:

      - SYSTEM            (isletim sistemi)
      - Administrators    (yoneticiler)
      - CoreDNS'i calistiran hesap  (varsayilan: betigi calistiran kullanici)

    Son madde SART: CoreDNS o hesapla calisiyor ve kendi veritabanina
    yazamazsa sistem hic calismaz.

    Sifreleme AYRI bir konu ve bu betigin kapsaminda degil -- dosyalar
    duz SQLite olarak kalir. Disk sifrelemesi (BitLocker) icin
    docs/gizlilik-notu.md'ye bak.

.PARAMETER Dizin
    Veritabanlarinin bulundugu klasor. Varsayilan: betigin ust dizini.

.PARAMETER Hesap
    Erisim verilecek hesap. Varsayilan: betigi calistiran kullanici.

.EXAMPLE
    # YONETICI olarak acilmis bir PowerShell'de:
    .\tools\izinleri-sikistir.ps1

.EXAMPLE
    .\tools\izinleri-sikistir.ps1 -Dizin 'C:\ProgramData\coredns-lab' -Hesap 'AYDEMIR\sasss'

.NOTES
    Geri almak icin: icacls <dosya> /reset  (sonra kalitim yeniden gecerli olur)
#>
[CmdletBinding()]
param(
    [string]$Dizin,
    [string]$Hesap
)

$ErrorActionPreference = 'Stop'

# Varsayilanlar govdede cozuluyor: $PSScriptRoot param() bloğunda henuz
# dolu olmayabiliyor (PowerShell 5.1).
if (-not $Dizin) { $Dizin = Split-Path -Parent $PSScriptRoot }
if (-not $Hesap) { $Hesap = "$env:USERDOMAIN\$env:USERNAME" }

# --- yonetici kontrolu -------------------------------------------------
$kimlik = [Security.Principal.WindowsPrincipal][Security.Principal.WindowsIdentity]::GetCurrent()
if (-not $kimlik.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) {
    Write-Error @"
Bu betik YONETICI olarak calistirilmali.

icacls ile sahiplik/kalitim degistirmek yukseltilmis yetki ister.
PowerShell'i "Yonetici olarak calistir" ile acip tekrar dene.
"@
    exit 1
}

if (-not (Test-Path $Dizin)) {
    Write-Error "Dizin bulunamadi: $Dizin"
    exit 1
}

Write-Host "Dizin : $Dizin"
Write-Host "Hesap : $Hesap"
Write-Host ""

# --- hedef dosyalar ----------------------------------------------------
# WAL ve SHM dosyalari da ayni korumayi almali: -wal icinde ana dosyaya
# henuz islenmemis KAYITLARIN TAMAMI durur.
$desenler = @('querylog.db', 'querylog.db-wal', 'querylog.db-shm',
              'auth.db', 'auth.db-wal', 'auth.db-shm')

$hedefler = foreach ($d in $desenler) {
    $yol = Join-Path $Dizin $d
    if (Test-Path $yol) { $yol }
}

if (-not $hedefler) {
    Write-Warning "Bu dizinde veritabani dosyasi bulunamadi. CoreDNS hic calistirildi mi?"
    exit 0
}

# --- izinleri daralt ---------------------------------------------------
foreach ($yol in $hedefler) {
    Write-Host "-> $([IO.Path]::GetFileName($yol))"

    # /inheritance:r  kalitimi kaldirir (Masaustu'nden gelen Users:(M) boylece gider)
    # /grant:r        varsa mevcut girisi degistirir, yoksa ekler
    & icacls $yol /inheritance:r `
        /grant:r "*S-1-5-18:(F)" `
        /grant:r "*S-1-5-32-544:(F)" `
        /grant:r "${Hesap}:(M)" | Out-Null

    if ($LASTEXITCODE -ne 0) {
        Write-Error "icacls basarisiz oldu: $yol"
        exit 1
    }
}

Write-Host ""
Write-Host "Tamam. Yeni izinler:" -ForegroundColor Green
Write-Host ""
foreach ($yol in $hedefler) {
    & icacls $yol
}

Write-Host ""
Write-Host @"
Not: bundan sonra olusturulacak YENI dosyalar (ornegin veritabani silinip
yeniden yaratilirsa) yine kalitimla gelir. Veritabanlarini yeniden
olusturdugunda bu betigi tekrar calistir.
"@
