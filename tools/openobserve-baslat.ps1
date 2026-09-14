<#
.SYNOPSIS
    OpenObserve kapsayicisini baslatir ve CoreDNS'in kullanacagi kimlik
    bilgisini hazirlar.

.DESCRIPTION
    OpenObserve'un OSS surumunun Windows binary'si yayinlanmiyor (bkz.
    docs/superpowers/specs/2026-08-20-openobserve-gecisi-design.md bolum 11);
    bu yuzden Docker Desktop (WSL2 arka ucu) uzerinden bir kapsayici olarak
    calistiriliyor. Bu betik su adimlari yapar:

      1. Docker'in calisir durumda oldugunu dogrular -- calismiyorsa
         SESSIZCE BASARISIZ OLMAZ, eyleme donusturulebilir bir mesajla cikar.
      2. openobserve.env dosyasi YOKSA: rastgele guclu bir parola uretir,
         dosyayi Corefile ile AYNI dizine BOM'suz yazar ve izinlerini
         AYNI ADIMDA sikilastirir (ayri bir sertlestirme betigi yok).
         openobserve.env VARSA: parolayi OLDUGU GIBI okur, YENIDEN URETMEZ
         -- aksi halde kapsayicidaki parolayla uyusmaz ve sistem sessizce
         kimlik dogrulama hatasi almaya baslar.
      3. Kapsayiciyi SABITLENMIS surumle (v0.92.2, "latest" DEGIL -- kullanilan
         API uclari surume bagli) baslatir. Veri birimi (Docker volume)
         /data'ya baglanir ki kapsayici silinince veri gitmesin. Kapsayici
         zaten calisiyorsa ikinci kez baslatmaya CALISMAZ (idempotent).
      4. OpenObserve'in http://127.0.0.1:<Port> uzerinde cevap vermeye
         baslamasini bekler.

    Betik YENIDEN CALISTIRILABILIR: ikinci calistirmada ne parola degisir
    ne de kapsayici hata verir.

.PARAMETER Dizin
    openobserve.env dosyasinin okunacagi/yazilacagi dizin -- Corefile ile
    AYNI dizin olmali (bkz. querylog/kimlik.go:kimlikOku). Varsayilan:
    betigin ust dizini (repo koku).

.PARAMETER KullaniciEposta
    openobserve.env ILK KEZ olusturulurken kullanilacak kok kullanici
    e-postasi (OpenObserve kullanici adini e-posta bicimde bekliyor).
    Dosya zaten varsa bu parametre YOK SAYILIR -- kullanici dosyadan okunur.

.PARAMETER Port
    OpenObserve'un ana makinede acacagi port.

.PARAMETER KapsayiciAdi
    Docker kapsayici adi.

.PARAMETER Imaj
    Kullanilacak Docker imaji. SABIT surum -- degistirmeden once
    tasarim belgesi bolum 11'deki adim 0 yoklamasini tekrarla.

.PARAMETER VeriBirimi
    Kapsayici verisinin kalici tutuldugu Docker named volume adi.

.EXAMPLE
    .\tools\openobserve-baslat.ps1

.EXAMPLE
    .\tools\openobserve-baslat.ps1 -Port 5080 -KullaniciEposta admin@ev.local

.NOTES
    Parola KONSOLA YAZILMAZ (bkz. querylog/kimlik.go: "PAROLA ASLA
    LOGLANMAZ" ilkesiyle tutarli). Gerekirse openobserve.env dosyasindan
    okunabilir.

    KALAN RISK: parola `docker run -e ZO_ROOT_USER_PASSWORD=...` ile
    kapsayici yapilandirmasina gomuluyor. `docker-users` grubundaki HER
    yerel hesap (Administrators olmasi gerekmez) `docker inspect
    openobserve` ile bu parolayi duz metin okuyabilir -- Docker'da bunun
    teknik bir cozumu yok (`--env-file` de ayni sekilde gorunur olur).
    openobserve.env'in icacls ile daraltilmasi bu riski KAPATMAZ, sadece
    ikinci bir yolu kapatir. Ayrinti ve hafifletme:
    docs/openobserve.md ("Kalan risk: parola docker inspect ile gorunur").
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
# dolu olmayabiliyor (PowerShell 5.1) -- tools/dogrula.ps1 ile ayni desen.
if (-not $Dizin) { $Dizin = Split-Path -Parent $PSScriptRoot }

# --- 1. Docker calisiyor mu? --------------------------------------------
# `docker info` daemon'a ulasamazsa DOLU CIKIS KODUYLA doner; ciplak hata
# yerine ne yapilmasi gerektigini soyleyen bir mesajla cikiyoruz.
#
# DIKKAT: `docker info *> $null` (stderr'i REDIRECT ETMEK) burada
# $ErrorActionPreference='Stop' altinda native komutun stderr satirlarini
# birer ErrorRecord'a SARIP betigi PowerShell'in kendi (ciplak, Turkce
# olmayan) NativeCommandError'iyla DURDURUYOR -- tam da onlemeye
# calistigimiz "ciplak hata dokme" durumunu yaratiyor. Bu yuzden cagri
# sirasinda tercih GECICI olarak 'Continue'ya cekiliyor: docker'in
# ciktisi (hem stdout hem stderr) sessizce yutuluyor, cikis kodu
# $dockerExit'e okunuyor, sonra tercih eski haline donuyor -- ASIL hata
# isleme asagidaki Write-Error ile YAPILIYOR.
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
    # OpenObserve kok parolasi icin ZORUNLU kurallar (kapsayici GERCEKTEN
    # calistirilip ogrenildi -- panik mesaji): 8-128 karakter, en az bir
    # kucuk harf, bir buyuk harf, bir rakam, bir ozel karakter. Karisiklik
    # yaratabilecek harfler (l/I/O/0 gibi) havuzdan cikarildi.
    param([int]$Uzunluk = 24)

    $kucuk = 'abcdefghijkmnopqrstuvwxyz'
    $buyuk = 'ABCDEFGHJKLMNPQRSTUVWXYZ'
    $rakam = '23456789'
    # '=' , '"', "'", '#' KACINILIYOR: openobserve.env "KEY=VALUE" bicimi
    # kullaniyor ve deger tirnakla sarilirsa querylog/kimlik.go:soyTirnak
    # tirnaklari soyar -- parola tesadufen tirnakla baslayip bitseydi
    # bozulurdu. '=' de ayni sebeple disarida.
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
        # Once her sinifdan bir tane -- kural GARANTI karsilansin.
        $secilen.Add((KarakterSec $kucuk))
        $secilen.Add((KarakterSec $buyuk))
        $secilen.Add((KarakterSec $rakam))
        $secilen.Add((KarakterSec $ozel))
        while ($secilen.Count -lt $Uzunluk) {
            $secilen.Add((KarakterSec $tumHavuz))
        }

        # Fisher-Yates karistirma: ilk 4 karakterin hep ayni siniftan
        # gelmesi (kucuk,buyuk,rakam,ozel sirasi) taninabilir bir desen
        # birakmasin.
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
    # Dosyayi BIZ olusturduk, yani sahibiyiz -- icacls'in DACL'i
    # degistirmesi icin yukseltilmis yetki GEREKMIYOR (izinleri-sikistir.ps1
    # var olan/miras alinmis dosyalar icin admin istiyor, bu farkli bir
    # durum). Erisim SYSTEM + Administrators + bu hesapla sinirlaniyor.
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
    # querylog/kimlik.go:envDosyasiOku ile UYUMLU basit bir okuyucu: yorum
    # satirlari, bos satirlar, BOM, tek/cift tirnak soyma.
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

    # PowerShell'in Out-File/> yonlendirmesi VARSAYILAN olarak BOM'lu UTF-8
    # uretiyor (bu ortamda dogrulandi). BOM'suz yazmak icin WriteAllText +
    # ASCII encoding kullaniliyor -- parola sadece ASCII karakterlerden
    # olustugu icin ASCII yeterli. (Go tarafi da BOM'u soyuyor, bkz.
    # querylog/kimlik.go; bu CIFT taraflica savunma.)
    $icerik = "OPENOBSERVE_KULLANICI=$kullanici`nOPENOBSERVE_PAROLA=$parola`n"
    [System.IO.File]::WriteAllText($envYol, $icerik, [System.Text.Encoding]::ASCII)

    # Izinler AYNI ADIMDA sikilastiriliyor -- ayri bir sertlestirme adimi
    # YOK. Sebep (bkz. tasarim belgesi bolum 10): parolayi makine seviyesi
    # ortam degiskeni yerine dosyada tutmanin butun anlami ACL'i standart
    # kullanicilardan daha dar tutabilmek; dosya bir sure genis izinle
    # ortada dursa bu pencere bosa gider.
    Sikilastir-Izin $envYol

    Write-Host "openobserve.env olusturuldu ve izinleri sikilastirildi: $envYol" -ForegroundColor Green
    Write-Host "(Parola konsola yazilmiyor; gerekirse dosyadan oku.)"
}

# --- 3. Kapsayiciyi baslat (idempotent) ----------------------------------
# Yeniden calistirma yolunda (var olan kapsayici bulunursa, calisiyor ya da
# durmus) SESSIZCE kullanmadan once IMAJINI dogruluyoruz. "Sabitlenmis
# surum" garantisi degerini yalnizca burada, gercekten kontrol edilirse
# korur -- aksi halde 'openobserve' adinda ama 'latest' ya da eski bir
# surumle olusturulmus bir kapsayici sessizce devam ettirilebilir ve
# surume bagli ingest/arama/saklama silme uclarinin davranisi degisebilir
# (bkz. docs/openobserve.md bolum 1).
#
# `docker inspect` var olmayan bir ad icin stderr'e yazip hata koduyla
# doner; `docker info` kontrolundeki AYNI GEREKCEYLE (yukaridaki DIKKAT
# notu) tercih gecici olarak 'Continue'ya cekiliyor.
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

Bu betik surum uyusmazligini SESSIZCE gecistirmez -- kayit yazma, arama ve
saklama suresi silme uclarinin davranisi surume bagli (bkz.
docs/openobserve.md bolum 1). Karari sana birakiyoruz, kapsayiciyi kendi
basimiza silmiyoruz (veri birimi $VeriBirimi zaten korunuyor):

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
        # 127.0.0.1'e BAGLA, 0.0.0.0'a DEGIL. "-p 5080:5080" yazilirsa
        # Docker portu tum arayuzlere yayimlar ve TUM DNS gecmisinin
        # bulundugu OpenObserve arayuzu/API'si LAN'daki her cihazdan
        # erisilebilir olur. Panel 127.0.0.1'e bagli (bkz. Corefile
        # controlpanel satiri) ama asil veri deposu acikta kalirdi;
        # ustelik OpenObserve'e dogrudan sorgu, panelin gizleme
        # (gizlenen_cihazlar) ve rol denetimini TAMAMEN atlar.
        # ZO_INGEST_ALLOWED_UPTO: OpenObserve'un varsayilani 5 saat --
        # bundan eski veriyi ingest ucu HTTP 200 icinde "failed" olarak
        # SESSIZCE reddediyor ("Too old data, only last 5 hours data can
        # be ingested. Data discarded.", canli hatayla dogrulandi). Bu
        # proje kesintiyi (Docker/WSL2 kapali, gelistirme sirasinda GUNLER
        # surebiliyor) diskte SINIRSIZ kuyruklayip donunce gondermek
        # uzerine kurulu (bkz. storage/kuyruk.go) -- kuyruk ne kadar
        # sabirli olursa olsun, OpenObserve'un kendi 5 saatlik kabul
        # penceresi asilirsa gonderim biz denemeden REDDEDILIRDI. 720 saat
        # (30 gun), Corefile'daki "sakla 168h" (7 gun) saklama suresinden
        # BILEREK daha genis -- ingest penceresi saklama suresinden dar
        # olursa ayni "kesin red, asla duzelmez" durumu (bkz. kuyruk.go
        # openObserveTazeSinir yorumu) baska bir esikte tekrar olusur.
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
            # PowerShell 5.1'in Invoke-WebRequest'i 308 (OpenObserve "/" ->
            # "/web/" yonlendirmesi) gibi bazi durum kodlarini OTOMATIK
            # TAKIP ETMIYOR ve bunu WebException olarak firlatiyor --
            # gercekte sunucu ayakta ve HTTP ile cevap veriyor demek.
            # (Elle dogrulandi: curl -L ayni adrese 200 donuyor.) Bu yuzden
            # "Response doldu mu" HTTP dustuyu bagimsiz "ayakta mi" olcutu.
            $hazir = $true
            break
        }
        # Response YOK: baglanti reddedildi/kurulamadi -- kapsayici hala
        # aciliyor, bekleyip tekrar dene.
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
