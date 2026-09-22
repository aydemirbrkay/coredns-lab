package kural

import "sync/atomic"

// aktifProfil, sicak yolun (Handler.ServeDNS) okudugu GUNCEL profil.
// Takastan sonra SALT-OKUNUR kabul edilir; yerinde degistirilmez.
// Guncelleme her zaman "yenisini derle, isaretciyi takas et" bicimindedir
// (spec S9.2) -- bir sorgu ya TAMAMEN eski ya TAMAMEN yeni politikayi
// gorur, yari guncellenmis bir profili ASLA gormez.
var aktifProfil atomic.Pointer[Profil]

// Aktif, sicak yolda okunan GUNCEL profili doner. Hic profil
// yuklenmemisse (acilista Redis erisilemedi) nil doner -- ServeDNS bunu
// "hicbir kural yok, hepsi allow" olarak ele alir.
func Aktif() *Profil { return aktifProfil.Load() }

// Takas, yeni derlenmis profili SICAK olarak devreye sokar. Cagirandan
// (YuklePolitika/ProfilKaydet) TAM derlenmis bir Profil beklenir --
// yarim/gecersiz bir profil ASLA buraya verilmemeli.
func Takas(p *Profil) { aktifProfil.Store(p) }
