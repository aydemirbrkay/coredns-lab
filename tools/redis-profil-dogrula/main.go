// redis-profil-dogrula, Redis'teki profil/gruplar/zaman_planlari
// hash'lerinin BIRLIKTE derlenip derlenemeyecegini SALT-OKUNUR olarak
// kontrol eder -- HICBIR SEY YAZMAZ, HICBIR SEY TAKAS ETMEZ.
//
// Neden gerekli (final inceleme bulgusu Önemli#3): kural motorunun
// dogrulama kurallari bu gozden gecirmede sikilastirildi (sifir uyeli
// grup, ic ice bos alt grup, taninmayan alan, vb. artik yukleme
// hatasi). kaydet() uc parcayi (profil/gruplar/planlar) BIRLIKTE
// derler (spec S9.2, capraz referans dogrulamasi icin) -- bu yuzden
// Redis'teki ESKI bir grup/plan artik gecersizse, PROFIL'i duzeltmeye
// calisan bir panel kaydi da basarisiz OLABILIR, cunku derle() STOKTAKI
// gruplar/planlari da yeniden derliyor. Bu arac, panelden hicbir sey
// degistirmeden "hangi parca bozuk?" sorusunu yanitlar.
//
//	go run ./tools/redis-profil-dogrula
//	go run ./tools/redis-profil-dogrula -redis 127.0.0.1:6379
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/aydemirbrkay/coredns-lab/kural"
	"github.com/aydemirbrkay/coredns-lab/redis"
)

func main() {
	redisAdresi := flag.String("redis", redis.VarsayilanAdres, "Redis adresi")
	flag.Parse()

	dep := redis.Yeni(*redisAdresi)
	ctx, iptal := context.WithTimeout(context.Background(), 5*time.Second)
	defer iptal()

	profilHam, profilVarMi, err := dep.ProfilJSON(ctx)
	if err != nil {
		fmt.Fprintf(os.Stderr, "HATA: profil okunamadi (Redis'e erisilemedi mi?): %v\n", err)
		os.Exit(1)
	}
	gruplarHam, gruplarVarMi, err := dep.GruplarJSON(ctx)
	if err != nil {
		fmt.Fprintf(os.Stderr, "HATA: gruplar okunamadi: %v\n", err)
		os.Exit(1)
	}
	planlarHam, planlarVarMi, err := dep.PlanlarJSON(ctx)
	if err != nil {
		fmt.Fprintf(os.Stderr, "HATA: planlar okunamadi: %v\n", err)
		os.Exit(1)
	}

	fmt.Printf("dns:profiller      : %s\n", durumMetni(profilVarMi, len(profilHam)))
	fmt.Printf("dns:gruplar        : %s\n", durumMetni(gruplarVarMi, len(gruplarHam)))
	fmt.Printf("dns:zaman_planlari : %s\n", durumMetni(planlarVarMi, len(planlarHam)))
	fmt.Println()

	if err := kural.Dogrula(profilHam, gruplarHam, planlarHam); err == nil {
		fmt.Println("TAMAMI BIRLIKTE DERLENDI -- yeni motor bu profili sorunsuz yukler.")
		return
	} else {
		fmt.Printf("BIRLIKTE DERLEME BASARISIZ: %v\n\n", err)
	}

	// Hangi PARCA bozuk? Her birini SIRAYLA "bos" kabul ederek, hangisi
	// cikarilinca hata GECTIGINI bulmaya calisiyoruz -- kesin bir tani
	// degil (ikisi birlikte de bozuk olabilir), ama panelden elle
	// redis-cli ile kazmaktan cok daha hizli bir baslangic noktasi.
	fmt.Println("Parca parca tani (hatali parca BOS sayilarak):")
	if err := kural.Dogrula(nil, gruplarHam, planlarHam); err != nil {
		fmt.Printf("  dns:profiller BOS sayilsa bile HALA basarisiz        : %v\n", err)
	} else {
		fmt.Println("  dns:profiller BOS sayilinca BASARILI -- supheli parca: dns:profiller")
	}
	if err := kural.Dogrula(profilHam, nil, planlarHam); err != nil {
		fmt.Printf("  dns:gruplar BOS sayilsa bile HALA basarisiz          : %v\n", err)
	} else {
		fmt.Println("  dns:gruplar BOS sayilinca BASARILI -- supheli parca: dns:gruplar")
	}
	if err := kural.Dogrula(profilHam, gruplarHam, nil); err != nil {
		fmt.Printf("  dns:zaman_planlari BOS sayilsa bile HALA basarisiz   : %v\n", err)
	} else {
		fmt.Println("  dns:zaman_planlari BOS sayilinca BASARILI -- supheli parca: dns:zaman_planlari")
	}
	os.Exit(1)
}

func durumMetni(varMi bool, uzunluk int) string {
	if !varMi {
		return "yok"
	}
	return fmt.Sprintf("var (%d bayt)", uzunluk)
}
