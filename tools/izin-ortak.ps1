<#
.SYNOPSIS
    Dosya izinlerini sikilastirma/denetleme icin paylasilan yardimcilar.

.DESCRIPTION
    openobserve-baslat.ps1 ve windows-servis-kur.ps1 tarafindan dot-source
    edilir: . (Join-Path $PSScriptRoot 'izin-ortak.ps1')

    Tek bir yerde tutulmasinin nedeni: ikisi de AYNI riski ele aliyor --
    sir/ikili dosyalar varsayilan olarak bu makinedeki TUM yerel
    kullanicilara (BUILTIN\Users) okunabilir/yazilabilir durumda kalabilir
    (bulgu Ö11).
#>

# Sikilastir-Izin, dosyanin kalitimini KAPATIR ve erisimi SYSTEM +
# Administrators + bu hesapla SINIRLAR. Dosyanin sahibi biz oldugumuz
# icin yukseltilmis yetki gerekmiyor. HER cagrildiginda calisir --
# yalnizca dosya ilk olusturuldugunda degil, zaten var olan bir dosyada
# da (bulgu Ö11: openobserve-baslat.ps1 bunu eskiden SADECE ilk
# olusturmada yapiyordu, dosya onceden genis izinle varsa hic
# duzeltilmiyordu).
#
# /remove:g ucu SART: /inheritance:r yalnizca MIRAS ALINMIS ACE'leri
# siler, /grant:r de SADECE verilen uc hesabin HAKLARINI ayarlar --
# BUILTIN\Users/Everyone/Authenticated Users'a EXPLICIT (mirassiz) bir
# ACE varsa (orn. eski bir icacls /grant komutundan, bir paylasimdan
# kopyalanmistan) ikisi de bunu SILMEZ, dogrulama bunu DOGRULADI.
function Sikilastir-Izin($yol) {
    $hesap = "$env:USERDOMAIN\$env:USERNAME"
    & icacls $yol /inheritance:r `
        /remove:g '*S-1-1-0' `
        /remove:g '*S-1-5-11' `
        /remove:g '*S-1-5-32-545' `
        /grant:r '*S-1-5-18:(F)' `
        /grant:r '*S-1-5-32-544:(F)' `
        /grant:r "${hesap}:(F)" | Out-Null
    if ($LASTEXITCODE -ne 0) {
        throw "izinler sikilastirilamadi: $yol"
    }
}

# BuiltinUsersYazabiliyorMu, icacls ciktisinda BUILTIN\Users icin
# F(ull)/M(odify)/W(rite) haklarindan biri VAR MI diye bakar. icacls'in
# tanidigi hak kodlari (F, M, RX, R, W, D) arasinda F/M/W DISINDA bu
# harfleri iceren baska bir kod YOK (RX'teki X, D, R ayri) -- bu yuzden
# BUILTIN\Users satirinda bu harflerin GECMESI, YAZMA izni oldugu
# anlamina gelir.
function BuiltinUsersYazabiliyorMu($yol) {
    $cikti = (& icacls $yol 2>$null) -join "`n"
    if ($cikti -notmatch 'BUILTIN\\Users:((?:\([A-Z,]*\))+)') { return $false }
    return $Matches[1] -match '[FMW]'
}
