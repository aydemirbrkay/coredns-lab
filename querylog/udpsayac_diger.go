//go:build !windows

package querylog

// udpGirisHatalari, Windows DISI platformlarda "olculemiyor" doner.
//
// Projenin hedef/calisma platformu Windows (bkz. README, tools/*.ps1);
// Linux karsiligi (/proc/net/snmp -> Udp: RcvbufErrors) BILEREK
// yazilmadi -- test edilemeyen, dogrulanmamis bir uygulama koymak,
// olmayan bir uygulamadan daha kotudur: panel "0 hata" gosterir ve kor
// nokta KAPATILMIS gibi gorunur.
//
// Ikinci donus degeri (destekleniyor) tam da bu ayrimi tasiyor: panel
// "0 hata" ile "olculemiyor"u ayirt edebilmeli (bkz.
// docs/mimari-denetim-2026-09-06.md Bulgu 3).
func udpGirisHatalari() (uint64, bool) { return 0, false }
