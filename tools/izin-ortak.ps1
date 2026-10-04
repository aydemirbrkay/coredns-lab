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

# GenisGruplarSID: Everyone, Authenticated Users, BUILTIN\Users -- SID
# ile, yerellestirilmis GORUNEN ada BAGIMLI OLMADAN. icacls ciktisinda
# "BUILTIN\Users:" dizgisini arayan ONCEKI surum (final inceleme
# bulgusu): (a) Everyone (S-1-1-0) ve Authenticated Users (S-1-5-11)'i
# HIC KONTROL ETMIYORDU -- ustelik Sikilastir-Izin'in KENDISI tam da bu
# UC SID'i kaldiriyordu, denetim ile duzeltme TUTARSIZDI; (b) Ingilizce
# DISINDAKI Windows kurulumlarinda "BUILTIN\Users" yerellestirilmis bir
# ad gosterir, dizgi eslesmesi orada da BOS donerdi.
$script:GenisGruplarSID = @('S-1-1-0', 'S-1-5-11', 'S-1-5-32-545')

# YazmaSiniflari: FileSystemRights'in "yazma" sayilan alt kumesi.
# Read/ReadAndExecute/Synchronize/ListDirectory gibi SADECE-OKUMA
# haklari burada YOK.
$script:YazmaSiniflari = [System.Security.AccessControl.FileSystemRights](
    [System.Security.AccessControl.FileSystemRights]::Write -bor
    [System.Security.AccessControl.FileSystemRights]::Modify -bor
    [System.Security.AccessControl.FileSystemRights]::FullControl -bor
    [System.Security.AccessControl.FileSystemRights]::WriteData -bor
    [System.Security.AccessControl.FileSystemRights]::AppendData -bor
    [System.Security.AccessControl.FileSystemRights]::Delete
)

# GenisGrubaYazmaIzniVarMi, TEK bir dosya/dizinin ACL'inde Everyone/
# Authenticated Users/BUILTIN\Users'a (SID ile, yerellestirilmis ada
# BAGIMLI OLMADAN) YAZMA sinifinda bir Allow ACE'si olup olmadigina
# bakar. Get-Acl MIRAS ALINMIS ACE'leri de dahil eder (icacls'in
# gosterdigi (I) isaretli kayitlarla ayni kapsam).
function GenisGrubaYazmaIzniVarMi($yol) {
    if (-not (Test-Path -LiteralPath $yol)) { return $false }
    $acl = Get-Acl -LiteralPath $yol
    foreach ($ace in $acl.Access) {
        if ($ace.AccessControlType -ne [System.Security.AccessControl.AccessControlType]::Allow) { continue }
        if (($ace.FileSystemRights -band $script:YazmaSiniflari) -eq 0) { continue }
        try {
            $sid = $ace.IdentityReference.Translate([System.Security.Principal.SecurityIdentifier]).Value
        } catch {
            continue
        }
        if ($script:GenisGruplarSID -contains $sid) { return $true }
    }
    return $false
}

# BuiltinUsersYazabiliyorMu, YOL'un KENDISINDE ve -- yol henuz yoksa ya
# da ayrica -- onu ICEREN DIZINDE genis bir gruba yazma izni olup
# olmadigina bakar. Dizin de kontrol edilir: YOL henuz olusturulmamis
# olsa bile (orn. geoip.env henuz yok), DIZIN genis izinliyse ileride
# o dizinde olusturulacak dosya bunu MIRAS alir (final inceleme
# bulgusu).
function BuiltinUsersYazabiliyorMu($yol) {
    if (GenisGrubaYazmaIzniVarMi $yol) { return $true }
    $dizin = Split-Path -Parent $yol
    if ($dizin -and (GenisGrubaYazmaIzniVarMi $dizin)) { return $true }
    return $false
}
