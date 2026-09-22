<#
.SYNOPSIS
    OpenObserve kapsayicisini baslatir ve kimlik bilgisini hazirlar.

.DESCRIPTION
    OpenObserve OSS'un Windows binary'si olmadigi icin Docker uzerinden
    calistiriliyor. Betik sirayla: Docker'i dogrular, openobserve.env'i
    olusturur ya da oldugu gibi okur, kapsayiciyi sabit surumle baslatir
    ve ayaga kalkmasini bekler. Yeniden calistirilabilir -- parola
    degismez, kapsayici ikinci kez baslatilmaz.

.PARAMETER Dizin
    openobserve.env'in okunacagi/yazilacagi dizin; Corefile ile ayni
    olmali. Varsayilan: repo koku.

.PARAMETER KullaniciEposta
    Dosya ilk kez olusturulurken kullanilacak kok kullanici e-postasi.
    Dosya varsa yok sayilir.

.PARAMETER Port
    OpenObserve'un ana makinede acacagi port.

.PARAMETER KapsayiciAdi
    Docker kapsayici adi.

.PARAMETER Imaj
    Kullanilacak Docker imaji -- sabit surum, API uclari surume bagli.

.PARAMETER VeriBirimi
    Kapsayici verisinin kalici tutuldugu Docker volume adi.

.EXAMPLE
    .\tools\openobserve-baslat.ps1

.EXAMPLE
    .\tools\openobserve-baslat.ps1 -Port 5080 -KullaniciEposta admin@ev.local

.NOTES
    Parola konsola yazilmaz, gerekirse openobserve.env'den okunur.

    Kalan risk: parola kapsayici yapilandirmasina gomulu oldugu icin
    docker-users grubundaki her yerel hesap `docker inspect` ile duz metin
    okuyabilir; Docker'da teknik cozumu yok.
#>
[CmdletBinding()]
param(
    [string]$Dizin,
    [string]$KullaniciEposta = 'admin@coredns-lab.local',
    [int]$Port = 5080,
    [string]$KapsayiciAdi = 'openobserve',
    [string]$Imaj = 'openobserve/openobserve:v0.92.2',
    [string]$VeriBirimi = 'openobserve-data'
)

$ErrorActionPreference = 'Stop'

# Varsayilan Dizin govdede cozuluyor: $PSScriptRoot param() blogunda henuz
# dolu olmayabiliyor (PowerShell 5.1).
if (-not $Dizin) { $Dizin = Split-Path -Parent $PSScriptRoot }

# --- 1. Docker calisiyor mu? --------------------------------------------
# Tercih gecici olarak 'Continue': 'Stop' altinda native komutun stderr'i
# betigi ciplak bir NativeCommandError'la durdururdu. Cikti yutuluyor,
# hata isleme asagidaki Write-Error ile yapiliyor.
$eskiTercih = $ErrorActionPreference
$ErrorActionPreference = 'Continue'
docker info *> $null
$dockerExit = $LASTEXITCODE
$ErrorActionPreference = $eskiTercih
if ($dockerExit -ne 0) {
    Write-Error @"
Docker calismiyor ya da erisilemiyor.

Cozum:
  1. Docker Desktop'i baslat (Baslat menusu -> "Docker Desktop").
  2. Sistem tepsisindeki balina simgesinin sabitlenmesini bekle
     (durum "Docker Desktop is running" olmali; 10-30 sn surebilir).
  3. Bu betigi tekrar calistir:  .\tools\openobserve-baslat.ps1

Docker Desktop hic kurulu degilse docs/openobserve.md'deki kurulum
adimlarini izle (WSL2 arka ucu, yonetici yetkisi + yeniden baslatma
gerektirir).
"@
    exit 1
}
Write-Host "Docker calisiyor." -ForegroundColor Green

# --- 2. openobserve.env: olustur (ilk kez) ya da oldugu gibi oku --------
function Yeni-GucluParola {
    # OpenObserve'un kok parola kurallari: 8-128 karakter, en az bir kucuk,
    # bir buyuk, bir rakam, bir ozel karakter. Karistirilabilen harfler
    # (l/I/O/0) havuzda yok.
    param([int]$Uzunluk = 24)

    $kucuk = 'abcdefghijkmnopqrstuvwxyz'
    $buyuk = 'ABCDEFGHJKLMNPQRSTUVWXYZ'
    $rakam = '23456789'
    # '=', '"', "'", '#' havuzda yok: env dosyasi "KEY=VALUE" bicimi
    # kullaniyor, tirnakli/esitlikli parola okunurken bozulur.
    $ozel = '!@%^*-_+.,~'
    $tumHavuz = $kucuk + $buyuk + $rakam + $ozel

    $rng = [System.Security.Cryptography.RandomNumberGenerator]::Create()
    try {
        function KarakterSec($havuz) {
            $b = New-Object byte[] 4
            $rng.GetBytes($b)
            $i = [BitConverter]::ToUInt32($b, 0) % $havuz.Length
            return $havuz[$i]
        }

        $secilen = New-Object System.Collections.Generic.List[char]
        # Once her siniftan bir tane, kural garanti karsilansin.
        $secilen.Add((KarakterSec $kucuk))
        $secilen.Add((KarakterSec $buyuk))
        $secilen.Add((KarakterSec $rakam))
        $secilen.Add((KarakterSec $ozel))
        while ($secilen.Count -lt $Uzunluk) {
            $secilen.Add((KarakterSec $tumHavuz))
        }

        # Fisher-Yates: ilk 4 karakterin sinif sirasi desen birakmasin.
        for ($i = $secilen.Count - 1; $i -gt 0; $i--) {
            $b = New-Object byte[] 4
            $rng.GetBytes($b)
            $j = [BitConverter]::ToUInt32($b, 0) % ($i + 1)
            $gecici = $secilen[$i]
            $secilen[$i] = $secilen[$j]
            $secilen[$j] = $gecici
        }
        -join $secilen
    } finally {
        $rng.Dispose()
    }
}

function Sikilastir-Izin($yol) {
    # Erisimi SYSTEM + Administrators + bu hesapla sinirlar. Dosyanin
    # sahibi biz oldugumuz icin yukseltilmis yetki gerekmiyor.
    $hesap = "$env:USERDOMAIN\$env:USERNAME"
    & icacls $yol /inheritance:r `
        /grant:r '*S-1-5-18:(F)' `
        /grant:r '*S-1-5-32-544:(F)' `
        /grant:r "${hesap}:(F)" | Out-Null
    if ($LASTEXITCODE -ne 0) {
        throw "izinler sikilastirilamadi: $yol"
    }
}

function EnvDosyasiOku($yol) {
    # Basit KEY=VALUE okuyucu: yorum/bos satir atlar, BOM ve tirnak soyar.
    $kullanici = $null
    $parola = $null
    $ilkSatir = $true
    foreach ($satirHam in Get-Content -LiteralPath $yol -Encoding UTF8) {
        $satir = $satirHam
        if ($ilkSatir) {
            $satir = $satir.TrimStart([char]0xFEFF)
            $ilkSatir = $false
        }
        $satir = $satir.Trim()
        if ($satir -eq '' -or $satir.StartsWith('#')) { continue }
        $idx = $satir.IndexOf('=')
        if ($idx -lt 0) { continue }
        $anahtar = $satir.Substring(0, $idx).Trim()
        $deger = $satir.Substring($idx + 1).Trim()
        if ($deger.Length -ge 2) {
            $ilkK = $deger[0]; $sonK = $deger[$deger.Length - 1]
            if (($ilkK -eq '"' -and $sonK -eq '"') -or ($ilkK -eq "'" -and $sonK -eq "'")) {
                $deger = $deger.Substring(1, $deger.Length - 2)
            }
        }
        switch ($anahtar) {
            'OPENOBSERVE_KULLANICI' { $kullanici = $deger }
            'OPENOBSERVE_PAROLA' { $parola = $deger }
        }
    }
    return [pscustomobject]@{ Kullanici = $kullanici; Parola = $parola }
}

$envYol = Join-Path $Dizin 'openobserve.env'

if (Test-Path -LiteralPath $envYol) {
    $mevcut = EnvDosyasiOku $envYol
    if (-not $mevcut.Kullanici -or -not $mevcut.Parola) {
        Write-Error "openobserve.env var ama OPENOBSERVE_KULLANICI/OPENOBSERVE_PAROLA eksik: $envYol`nBozuk dosyayi elle duzelt ya da sil (kapsayicidaki parolayla senkron olmadigi icin BETIK BUNU YENIDEN URETMEZ)."
        exit 1
    }
    $kullanici = $mevcut.Kullanici
    $parola = $mevcut.Parola
    Write-Host "openobserve.env zaten var, parola OLDUGU GIBI kullaniliyor (yeniden uretilmiyor): $envYol"
} else {
    $kullanici = $KullaniciEposta
    $parola = Yeni-GucluParola

    # Out-File BOM'lu UTF-8 yaziyor; BOM'suz olmasi icin WriteAllText +
    # ASCII (parola zaten ASCII).
    $icerik = "OPENOBSERVE_KULLANICI=$kullanici`nOPENOBSERVE_PAROLA=$parola`n"
    [System.IO.File]::WriteAllText($envYol, $icerik, [System.Text.Encoding]::ASCII)

    # Izinler ayni adimda sikilastiriliyor: dosya bir sure genis izinle
    # ortada durursa parolayi dosyada tutmanin anlami kalmaz.
    Sikilastir-Izin $envYol

    Write-Host "openobserve.env olusturuldu ve izinleri sikilastirildi: $envYol" -ForegroundColor Green
    Write-Host "(Parola konsola yazilmiyor; gerekirse dosyadan oku.)"
}

# --- 3. Kapsayiciyi baslat (idempotent) ----------------------------------
# Var olan kapsayiciyi kullanmadan once imajini dogruluyoruz: yanlis surumle
# olusturulmus bir kapsayici sessizce devam etmesin. Tercih yine gecici
# olarak 'Continue' (docker inspect olmayan ad icin hata koduyla doner).
$eskiTercih = $ErrorActionPreference
$ErrorActionPreference = 'Continue'
$varOlanImajCiktisi = docker inspect -f '{{.Config.Image}}' $KapsayiciAdi 2>$null
$inspectExit = $LASTEXITCODE
$ErrorActionPreference = $eskiTercih

$varOlanImaj = $null
if ($inspectExit -eq 0) {
    $varOlanImaj = ($varOlanImajCiktisi | Out-String).Trim()
}

if ($varOlanImaj -and $varOlanImaj -ne $Imaj) {
    Write-Error @"
Var olan '$KapsayiciAdi' adli kapsayici BEKLENEN imajla degil.

  Kapsayicidaki imaj : $varOlanImaj
  Beklenen (sabit) imaj: $Imaj

Kayit yazma, arama ve saklama uclarinin davranisi surume bagli oldugu icin
bu uyusmazlik gecistirilmiyor. Kapsayiciyi kendi basimiza silmiyoruz (veri
birimi $VeriBirimi korunuyor):

  1. Kapsayiciyi kaldir (veri birimi SILINMEZ, kalir):
       docker rm -f $KapsayiciAdi
  2. Bu betigi tekrar calistir -- dogru, sabitlenmis imajla yeniden
     olusturulacak.
"@
    exit 1
}

$calisanlar = @(docker ps --filter "name=^/$KapsayiciAdi`$" --format '{{.Names}}')
if ($calisanlar -contains $KapsayiciAdi) {
    Write-Host "Kapsayici zaten calisiyor: $KapsayiciAdi (ikinci kez baslatilmiyor)"
} else {
    $hepsi = @(docker ps -a --filter "name=^/$KapsayiciAdi`$" --format '{{.Names}}')
    if ($hepsi -contains $KapsayiciAdi) {
        Write-Host "Var olan (durmus) kapsayici yeniden baslatiliyor: $KapsayiciAdi"
        docker start $KapsayiciAdi | Out-Null
        if ($LASTEXITCODE -ne 0) {
            Write-Error "kapsayici baslatilamadi: $KapsayiciAdi"
            exit 1
        }
    } else {
        Write-Host "Yeni kapsayici olusturuluyor: $KapsayiciAdi ($Imaj)"
        # Port 127.0.0.1'e baglanir, 0.0.0.0'a degil: "-p 5080:5080"
        # yazilsa tum DNS gecmisinin durdugu arayuz LAN'dan erisilir olurdu.
        #
        # ZO_INGEST_ALLOWED_UPTO: varsayilan 5 saat, bundan eskisi HTTP 200
        # icinde sessizce reddediliyor. Kesinti gunlerce surebildigi icin
        # kabul penceresi 720 saate (30 gun) aciliyor -- saklama suresinden
        # daha genis olsun.
        docker run -d --name $KapsayiciAdi `
            --restart unless-stopped `
            -p "127.0.0.1:${Port}:5080" `
            -v "${VeriBirimi}:/data" `
            -e "ZO_ROOT_USER_EMAIL=$kullanici" `
            -e "ZO_ROOT_USER_PASSWORD=$parola" `
            -e "ZO_INGEST_ALLOWED_UPTO=720" `
            $Imaj | Out-Null
        if ($LASTEXITCODE -ne 0) {
            Write-Error "kapsayici olusturulamadi (imaj: $Imaj). 'docker pull $Imaj' ile imaji elle cekmeyi dene."
            exit 1
        }
    }
}

# --- 4. Ayaga kalkmasini bekle -------------------------------------------
Write-Host "OpenObserve'in ayaga kalkmasi bekleniyor (http://127.0.0.1:$Port)..."
$hazir = $false
for ($deneme = 0; $deneme -lt 30; $deneme++) {
    try {
        Invoke-WebRequest -Uri "http://127.0.0.1:$Port/" -UseBasicParsing -TimeoutSec 2 | Out-Null
        $hazir = $true
        break
    } catch [System.Net.WebException] {
        if ($_.Exception.Response) {
            # PowerShell 5.1 bazi yonlendirmeleri (OpenObserve "/" -> "/web/",
            # 308) takip etmeyip WebException firlatiyor. Response dolu ise
            # sunucu ayakta demek, durum kodu ne olursa olsun.
            $hazir = $true
            break
        }
        # Response yok: baglanti kurulamadi, kapsayici hala aciliyor.
        Start-Sleep -Seconds 1
    } catch {
        Start-Sleep -Seconds 1
    }
}

if ($hazir) {
    Write-Host ""
    Write-Host "OpenObserve hazir: http://127.0.0.1:$Port" -ForegroundColor Green
} else {
    Write-Warning "OpenObserve $deneme saniyede yanit vermedi. Kapsayici loglarina bak: docker logs $KapsayiciAdi"
    exit 1
}
