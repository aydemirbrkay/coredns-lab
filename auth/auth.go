// Package auth, panelin kimlik dogrulama ve yetkilendirme katmanidir.
//
// Kimlik dogrulamaya ait her sey burada toplanir: sema, parola hash'leme,
// oturum yonetimi, denetim kaydi ve (api.go icinde) HTTP uclari ile ara
// katmanlar. controlpanel paketi yalnizca baglantiyi kurar.
//
// Veritabani querylog.db'den ayridir; gerekcesi schema.sql'in basinda yazili.
package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	"golang.org/x/crypto/argon2"

	_ "modernc.org/sqlite"
)

//go:embed schema.sql
var schemaSQL string

// Roller.
const (
	RolYonetici = "yonetici"
	RolIzleyici = "izleyici"
)

// Oturum omru. Panel bir izleme araci, gun boyu acik kalmasi normal; ama
// suresiz oturum da istemiyoruz.
const (
	OturumOmru = 12 * time.Hour

	// OturumMutlakOmru, oturumun acilisindan itibaren gecerli kalabilecegi
	// EN UZUN sure. Kayan pencere (her kullanimda +12 saat) tek basina
	// birakildiginda oturum fiilen suresizdi: panel 15 saniyede bir kendini
	// tazeledigi icin acik unutulmus bir sekme aylarca gecerli kalirdi.
	OturumMutlakOmru  = 7 * 24 * time.Hour
	OturumUzatmaEsigi = time.Hour // son kullanimdan bu kadar gecmisse tazele
)

var (
	ErrKimlikGecersiz = errors.New("kullanici adi veya parola hatali")
	ErrKullaniciVar   = errors.New("bu kullanici adi zaten kayitli")
	ErrKullaniciYok   = errors.New("kullanici bulunamadi")
	ErrOturumGecersiz = errors.New("oturum gecersiz veya suresi dolmus")
	ErrRolGecersiz    = errors.New("rol 'yonetici' veya 'izleyici' olmali")
	ErrKayitKapali    = errors.New("kayit kapali, yoneticiden hesap iste")
)

// User, panele giris yapabilen hesap.
type User struct {
	ID          int64      `json:"id"`
	Ad          string     `json:"kullanici_adi"`
	Rol         string     `json:"rol"`
	Olusturuldu time.Time  `json:"olusturuldu"`
	SonGiris    *time.Time `json:"son_giris,omitempty"`

	// ParolaDegistirmeli, kullanicinin parolasini YONETICI belirledigi
	// icin ilk girisinde degistirmesi gerektigini soyler.
	//
	// "Yonetici baskasinin parolasini degistiremez" ilkesi (bkz.
	// api.go parola ucu) kullanici EKLEME yolundan sessizce deliniyordu:
	// yonetici ilk parolayi zaten biliyor ve kullanici degistirmezse hesap
	// kalici olarak ona acik kalirdi; denetim kaydi da yanlis kisiyi
	// gosterirdi.
	ParolaDegistirmeli bool `json:"parola_degistirmeli,omitempty"`

	// GorebilecegiCihazlar, kullanicinin gorebilecegi istemci adresleri.
	// BOS = kisit yok (tum cihazlar).
	//
	// Rol ayrimi yalnizca YAZMA islemlerindeydi: izleyici "hicbir seyi
	// degistiremez" ama agdaki TUM cihazlarin gecmisini okuyabiliyordu.
	// Bir gozetim sisteminde asil hassas yetki okumadir; ev icinde bu,
	// ikinci bir hesap actigin kisiye herkesin gecmisini acmak demekti.
	GorebilecegiCihazlar []string `json:"gorebilecegi_cihazlar,omitempty"`
}

func (u User) YoneticiMi() bool { return u.Rol == RolYonetici }

// ---------------------------------------------------------------- depolama

const tsLayout = "2006-01-02 15:04:05.000"

type Store struct {
	db *sql.DB

	// denetimDosyasi, denetim kaydinin YALNIZCA-EKLEME ikinci kopyasi.
	//
	// Denetim kaydinin tek amaci bir saldirinin izini tutmak; saldirganin
	// silebilecegi bir yerde duran kayit bu amaci karsilamaz. auth.db'yi
	// silmek hem hesaplari hem tum izi TEK HAMLEDE yok ediyordu. Bu dosya
	// O_APPEND ile aciliyor, yani var olan satirlar uzerine yazilamaz.
	denetimMu      sync.Mutex
	denetimDosyasi *os.File

	// sahteHash, var olmayan bir kullanici adi denendiginde dogrulanan
	// kayit. Bkz. Giris -- zamanlama sizintisini kapatir.
	sahteHash string

	// ekDenetim, Denetle'nin SQLite/dosya kopyalarina EK olarak cagirdigi
	// istege bagli ucuncu hedef (bkz. EkDenetimYazici).
	//
	// atomic.Pointer: controlpanel/setup.go reload sirasinda YAZIYOR (yeni
	// authStore acilinca EkDenetimYazici tekrar cagrilir), Denetle ise HTTP
	// handler goroutine'lerinden OKUYOR -- controlpanel/api.go'daki
	// denetimYazici alaniyla AYNI risk, ayni koruma (duz bir fonksiyon
	// degiskeni yaris kosuluna yol acardi).
	ekDenetim atomic.Pointer[func(kullanici, eylem, detay, ip string)]
}

// EkDenetimYazici, denetim kaydinin GONDERILECEGI ek bir hedef baglar.
//
// Denetle bu paketin ICINDEKI iki hedefe (SQLite audit tablosu, yerel
// yalnizca-ekleme dosya) yazdiktan SONRA bu kancayi da cagirir. auth paketi
// storage'i IMPORT ETMEZ (katmanlama korunuyor, bkz. paket yorumu) -- bu
// yuzden kanca somut bir OpenObserve/storage.Store tipi degil, duz bir
// func aliyor; baglantiyi controlpanel/setup.go kurar.
//
// f nil verilirse kanca kaldirilir (Denetle sessizce atlar). Kanca panik
// atarsa Denetle'nin geri kalanini etkilememesi cagiranin sorumlulugunda
// degil -- ayri bir goroutine'de (bkz. controlpanel'deki denetim sink'i)
// calistirmak cagiranin isi, burasi yalnizca senkron cagirir.
func (s *Store) EkDenetimYazici(f func(kullanici, eylem, detay, ip string)) {
	if f == nil {
		s.ekDenetim.Store(nil)
		return
	}
	s.ekDenetim.Store(&f)
}

// Open, auth veritabanini acar ve semayi uygular.
func Open(dsn string) (*Store, error) {
	// foreign_keys ON: kullanici silindiginde oturumlari da silinsin.
	// SQLite'ta bu pragma varsayilan olarak KAPALIDIR ve baglanti bazlidir.
	//
	// Pragma listesi TEK yerde duruyor ve yalnizca ayrac degisiyor. Onceki
	// surumde dsn zaten '?' iceriyorsa yalnizca foreign_keys ekleniyordu ve
	// journal_mode ile busy_timeout SESSIZCE dusuyordu: journal_mode=delete
	// + busy_timeout=0, yani es zamanli panel istekleri aninda SQLITE_BUSY
	// aliyordu. Corefile'daki auth_dsn ayariyla tetiklenebiliyordu.
	const pragmalar = "_pragma=journal_mode(WAL)" +
		"&_pragma=busy_timeout(5000)" +
		"&_pragma=foreign_keys(1)"

	ayrac := "?"
	if strings.Contains(dsn, "?") {
		ayrac = "&"
	}
	full := dsn + ayrac + pragmalar

	db, err := sql.Open("sqlite", full)
	if err != nil {
		return nil, fmt.Errorf("auth veritabani acilamadi: %w", err)
	}
	db.SetMaxOpenConns(4)

	if err := db.Ping(); err != nil {
		db.Close()
		return nil, fmt.Errorf("auth veritabani ping: %w", err)
	}
	if _, err := db.Exec(schemaSQL); err != nil {
		db.Close()
		return nil, fmt.Errorf("auth semasi uygulanamadi: %w", err)
	}
	if err := semaGocu(db); err != nil {
		db.Close()
		return nil, err
	}

	s := &Store{db: db}

	// Sahte hash bir kez uretilir: gercek bir dogrulama kadar surer ama
	// hicbir parolayla eslesmez.
	h, err := ParolaHashle("bu-parola-hicbir-hesaba-ait-degil")
	if err != nil {
		db.Close()
		return nil, err
	}
	s.sahteHash = h

	// Denetim kaydinin yalnizca-ekleme kopyasi. Acilamazsa sistem yine
	// calisir: kayit tutamamak girisi engellememeli.
	if f, err := os.OpenFile(denetimDosyaAdi(dsn),
		os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); err != nil {
		log.Errorf("denetim dosyasi acilamadi: %v", err)
	} else {
		s.denetimDosyasi = f
	}

	return s, nil
}

// semaGocu, var olan veritabanlarina sonradan eklenen sutunlari ekler.
//
// SQLite'ta "ALTER TABLE ... ADD COLUMN IF NOT EXISTS" yok, o yuzden once
// sutunun varligina bakiyoruz. Mevcut kurulumlar bu sayede silinmeden
// guncelleniyor.
func semaGocu(db *sql.DB) error {
	rows, err := db.Query("PRAGMA table_info(users)")
	if err != nil {
		return fmt.Errorf("sema okunamadi: %w", err)
	}
	defer rows.Close()

	var parolaVar, kapsamVar bool
	for rows.Next() {
		var (
			cid, notnull, pk int
			ad, tip          string
			varsayilan       sql.NullString
		)
		if err := rows.Scan(&cid, &ad, &tip, &notnull, &varsayilan, &pk); err != nil {
			return fmt.Errorf("sema satiri okunamadi: %w", err)
		}
		switch ad {
		case "parola_degistirmeli":
			parolaVar = true
		case "gorebilecegi_cihazlar":
			kapsamVar = true
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}

	// Var olan hesaplar icin 0: parolalarini kendileri belirlemis sayiliyor,
	// aksi halde mevcut kullanicilar bir anda kilitlenirdi.
	if !parolaVar {
		if _, err := db.Exec(
			"ALTER TABLE users ADD COLUMN parola_degistirmeli INTEGER NOT NULL DEFAULT 0"); err != nil {
			return fmt.Errorf("parola_degistirmeli sutunu eklenemedi: %w", err)
		}
	}
	// Bos = kisit yok; mevcut hesaplar eskisi gibi her seyi gorur.
	if !kapsamVar {
		if _, err := db.Exec(
			"ALTER TABLE users ADD COLUMN gorebilecegi_cihazlar TEXT NOT NULL DEFAULT ''"); err != nil {
			return fmt.Errorf("gorebilecegi_cihazlar sutunu eklenemedi: %w", err)
		}
	}
	return nil
}

// kapsamAyristir, virgulle ayrilmis adres listesini dilime cevirir.
func kapsamAyristir(v string) []string {
	v = strings.TrimSpace(v)
	if v == "" {
		return nil
	}
	var out []string
	for _, p := range strings.Split(v, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// KullaniciKapsamiAyarla, kullanicinin gorebilecegi cihazlari belirler.
// Bos liste kisiti kaldirir.
func (s *Store) KullaniciKapsamiAyarla(id int64, adresler []string) error {
	temiz := make([]string, 0, len(adresler))
	for _, a := range adresler {
		a = strings.TrimSpace(a)
		if a == "" {
			continue
		}
		// Yalnizca gecerli adresler: bozuk deger kapsami sessizce bosa
		// dusurup kisiti kaldirabilirdi.
		if _, err := netip.ParseAddr(a); err != nil {
			return fmt.Errorf("gecersiz istemci adresi %q", a)
		}
		temiz = append(temiz, a)
	}

	res, err := s.db.Exec("UPDATE users SET gorebilecegi_cihazlar = ? WHERE id = ?",
		strings.Join(temiz, ","), id)
	if err != nil {
		return fmt.Errorf("kapsam yazilamadi: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrKullaniciYok
	}
	return nil
}

// denetimDosyaAdi, dsn'den yalnizca-ekleme denetim dosyasinin adini uretir.
func denetimDosyaAdi(dsn string) string {
	if i := strings.IndexByte(dsn, '?'); i >= 0 {
		dsn = dsn[:i]
	}
	return dsn + ".denetim.log"
}

// Close, kapanista WAL'i ana dosyaya isleyip veritabanini kapatir.
//
// internal/state.Close (querylog.db icin) bunu zaten yapiyordu; auth.db
// icin UNUTULMUSTU -- sonucu ayni sinifta bir hataydi: WAL dosyasi
// checkpoint edilmeden birikiyor, ham okuyan harici araclarda (VS Code'un
// SQLite gorunumu gibi) eksik veri gorunuyordu. Ayni desen burada da
// uygulaniyor (bkz. docs/2026-09-08-veritabani-tasarimi.md Bolum 0,
// madde 4 -- kanit tabanli denetimde bulundu).
func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}

	// TRUNCATE kipi WAL'i ana dosyaya isler ve -wal dosyasini sifirlar.
	// Hata kritik degil: kapanisi engellememeli.
	var busy, walSayfa, tasinan int
	if err := s.db.QueryRow("PRAGMA wal_checkpoint(TRUNCATE)").
		Scan(&busy, &walSayfa, &tasinan); err != nil {
		log.Errorf("auth.db wal checkpoint yapilamadi: %v", err)
	}

	s.denetimMu.Lock()
	if s.denetimDosyasi != nil {
		_ = s.denetimDosyasi.Close()
		s.denetimDosyasi = nil
	}
	s.denetimMu.Unlock()

	return s.db.Close()
}

// KullaniciSayisi, kurulum tamamlanmis mi sorusunu cevaplar. Sifirsa panel
// ilk kullaniciyi (yonetici) olusturma ekranini gosterir.
func (s *Store) KullaniciSayisi() (int, error) {
	var n int
	err := s.db.QueryRow("SELECT COUNT(*) FROM users").Scan(&n)
	return n, err
}

// KullaniciEkle, yeni hesap olusturur.
func (s *Store) KullaniciEkle(ad, parola, rol string) (User, error) {
	ad = strings.TrimSpace(ad)
	if err := AdPolitikasi(ad); err != nil {
		return User{}, err
	}
	if rol != RolYonetici && rol != RolIzleyici {
		return User{}, ErrRolGecersiz
	}
	if err := ParolaPolitikasi(ad, parola); err != nil {
		return User{}, err
	}

	hash, err := ParolaHashle(parola)
	if err != nil {
		return User{}, err
	}

	simdi := time.Now()
	res, err := s.db.Exec(
		`INSERT INTO users (kullanici_adi, parola_hash, rol, olusturuldu, parola_degistirmeli)
		 VALUES (?,?,?,?,1)`,
		ad, hash, rol, simdi.UTC().Format(tsLayout))
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			return User{}, ErrKullaniciVar
		}
		return User{}, fmt.Errorf("kullanici eklenemedi: %w", err)
	}

	id, _ := res.LastInsertId()
	return User{
		ID: id, Ad: ad, Rol: rol, Olusturuldu: simdi,
		// Parolayi yonetici belirledi: kullanici ilk girisinde degistirmeli.
		ParolaDegistirmeli: true,
	}, nil
}

// IlkYoneticiOlustur, YALNIZCA hesap tablosu bosken ilk yoneticiyi acar.
//
// Sayim ve ekleme tek SQL ifadesinde: onceki surumde KullaniciSayisi ile
// KullaniciEkle arasinda kilit yoktu ve es zamanli iki kayit istegi IKI
// yonetici olusturabiliyordu. Kosul INSERT'in kendi icinde degerlendigi
// icin yaris penceresi kalmiyor.
func (s *Store) IlkYoneticiOlustur(ad, parola string) (User, error) {
	ad = strings.TrimSpace(ad)
	if err := AdPolitikasi(ad); err != nil {
		return User{}, err
	}
	if err := ParolaPolitikasi(ad, parola); err != nil {
		return User{}, err
	}

	// UCUZ ON KONTROL: kayit zaten kapaliysa (bir yonetici var) Argon2id'yi
	// (~300ms, ~64MiB, bkz. ParolaHashle) HIC calistirmadan reddet. Asil
	// dogruluk INSERT'in WHERE (SELECT COUNT(*) FROM users) = 0 kosulunda
	// (asagida, es zamanli iki istek arasindaki yarisa karsi) -- bu kontrol
	// yalniz PAHALI islemi ATLAMAK icin, kurulum ACIKKEN yarisiz cagirilan
	// tek-kullanicilik yolunu degistirmez. Kanit tabanli denetimde bulundu:
	// kurulum kapandiktan SONRA bile bu uca gelen HER istek tam maliyetli
	// hash calistiriyordu -- ayni semaforu (argonEszamanlilik) paylasan
	// giris/parola-degistirme uclarini kuyruga sokabilirdi.
	if n, err := s.KullaniciSayisi(); err == nil && n > 0 {
		return User{}, ErrKayitKapali
	}

	hash, err := ParolaHashle(parola)
	if err != nil {
		return User{}, err
	}

	simdi := time.Now()
	res, err := s.db.Exec(`
		INSERT INTO users (kullanici_adi, parola_hash, rol, olusturuldu)
		SELECT ?, ?, ?, ? WHERE (SELECT COUNT(*) FROM users) = 0`,
		ad, hash, RolYonetici, simdi.UTC().Format(tsLayout))
	if err != nil {
		return User{}, fmt.Errorf("ilk yonetici olusturulamadi: %w", err)
	}

	n, err := res.RowsAffected()
	if err != nil {
		return User{}, err
	}
	if n == 0 {
		return User{}, ErrKayitKapali
	}

	id, err := res.LastInsertId()
	if err != nil {
		return User{}, err
	}
	return User{ID: id, Ad: ad, Rol: RolYonetici, Olusturuldu: simdi}, nil
}

// Kullanicilar, tum hesaplari doner.
func (s *Store) Kullanicilar() ([]User, error) {
	rows, err := s.db.Query(`SELECT id, kullanici_adi, rol, olusturuldu, son_giris,
	                                parola_degistirmeli, gorebilecegi_cihazlar
	                         FROM users ORDER BY olusturuldu`)
	if err != nil {
		return nil, fmt.Errorf("kullanicilar okunamadi: %w", err)
	}
	defer rows.Close()

	out := []User{}
	for rows.Next() {
		var (
			u      User
			ol     string
			sg     sql.NullString
			kapsam string
		)
		if err := rows.Scan(&u.ID, &u.Ad, &u.Rol, &ol, &sg,
			&u.ParolaDegistirmeli, &kapsam); err != nil {
			return nil, err
		}
		u.GorebilecegiCihazlar = kapsamAyristir(kapsam)
		u.Olusturuldu = parseTS(ol)
		if sg.Valid {
			t := parseTS(sg.String)
			u.SonGiris = &t
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// ParolaDegistirmeBayraginiDusur, kullaniciyi "parolasini degistirmis"
// sayar.
//
// Yonetici bir hesabi acarken parolayi kendisi belirledigi icin bayrak
// aciliyor; kullanici parolayi degistirince ParolaDegistir zaten dusuruyor.
// Bu metot, hesabi baska bir yolla hazir hale getirmesi gereken cagiranlar
// icin (kurulum betikleri, testler).
func (s *Store) ParolaDegistirmeBayraginiDusur(ad string) error {
	_, err := s.db.Exec(
		"UPDATE users SET parola_degistirmeli = 0 WHERE kullanici_adi = ?", ad)
	return err
}

// KullaniciSil, hesabi ve ona ait oturumlari siler (ON DELETE CASCADE).
//
// Son yoneticinin silinmesine izin verilmez: panele girilemez hale gelirdi.
func (s *Store) KullaniciSil(id int64) error {
	var rol string
	if err := s.db.QueryRow("SELECT rol FROM users WHERE id = ?", id).Scan(&rol); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrKullaniciYok
		}
		return err
	}

	if rol == RolYonetici {
		var n int
		if err := s.db.QueryRow(
			"SELECT COUNT(*) FROM users WHERE rol = ?", RolYonetici).Scan(&n); err != nil {
			return err
		}
		if n <= 1 {
			return errors.New("son yonetici silinemez")
		}
	}

	_, err := s.db.Exec("DELETE FROM users WHERE id = ?", id)
	return err
}

// ----------------------------------------------------- parola degistirme

// ParolaDegistir, kullanicinin kendi parolasini degistirir.
//
// Eski parola SORULUR: oturumu ele geciren biri (calinmis cerez, acik
// birakilmis tarayici) yeni parolayi belirleyip hesabi tamamen devralamasin.
//
// korunanToken disindaki oturumlar kapatilir -- parola sizmis olabilir, o
// jetonla acik kalan oturumlar devam etmemeli. Bos verilirse hepsi duser.
func (s *Store) ParolaDegistir(id int64, eskiParola, yeniParola, korunanToken string) error {
	var ad, mevcut string
	err := s.db.QueryRow(
		"SELECT kullanici_adi, parola_hash FROM users WHERE id = ?", id).Scan(&ad, &mevcut)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrKullaniciYok
	}
	if err != nil {
		return fmt.Errorf("kullanici okunamadi: %w", err)
	}

	if !ParolaDogrula(mevcut, eskiParola) {
		return ErrKimlikGecersiz
	}
	// Politika KullaniciEkle'deki ile ayni; parola degistirerek kural
	// atlanabilseydi politikanin anlami kalmazdi.
	if err := ParolaPolitikasi(ad, yeniParola); err != nil {
		return err
	}

	hash, err := ParolaHashle(yeniParola)
	if err != nil {
		return err
	}

	// Tek islem: yarim kalirsa parola degismis ama oturumlar acik kalmis
	// olmaz.
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("islem baslatilamadi: %w", err)
	}
	defer tx.Rollback()

	// Bayrak da dusuyor: kullanici artik kendi belirledigi parolayi
	// kullaniyor, yonetici bilmiyor.
	if _, err := tx.Exec(
		"UPDATE users SET parola_hash = ?, parola_degistirmeli = 0 WHERE id = ?",
		hash, id); err != nil {
		return fmt.Errorf("parola yazilamadi: %w", err)
	}
	if _, err := tx.Exec(
		"DELETE FROM sessions WHERE user_id = ? AND token_hash != ?",
		id, TokenOzeti(korunanToken)); err != nil {
		return fmt.Errorf("oturumlar kapatilamadi: %w", err)
	}
	return tx.Commit()
}

// ------------------------------------------------------------------ giris

// Giris, kimlik bilgilerini dogrular ve yeni bir oturum jetonu doner.
//
// ZAMANLAMA SIZINTISI: kullanici bulunamadiginda da bir Argon2id dogrulamasi
// calistiriyoruz. Aksi halde var olmayan kullanici adi ~0 ms'de, var olan
// ~100 ms'de cevaplanir; saldirgan bu farki olcerek hangi hesaplarin var
// oldugunu ogrenir.
func (s *Store) Giris(ad, parola string) (User, string, error) {
	ad = strings.TrimSpace(ad)

	var (
		u      User
		hash   string
		kapsam string
	)
	err := s.db.QueryRow(
		`SELECT id, kullanici_adi, parola_hash, rol, parola_degistirmeli,
		        gorebilecegi_cihazlar
		 FROM users WHERE kullanici_adi = ?`, ad).
		Scan(&u.ID, &u.Ad, &hash, &u.Rol, &u.ParolaDegistirmeli, &kapsam)

	if errors.Is(err, sql.ErrNoRows) {
		ParolaDogrula(s.sahteHash, parola) // sureyi esitle
		return User{}, "", ErrKimlikGecersiz
	}
	if err != nil {
		return User{}, "", fmt.Errorf("kullanici okunamadi: %w", err)
	}

	if !ParolaDogrula(hash, parola) {
		return User{}, "", ErrKimlikGecersiz
	}

	// Kayit eski parametrelerle uretilmisse guncelle. Parolayi yalnizca
	// burada duz metin olarak goruyoruz, tek firsat bu.
	//
	// Zamanlama savunmasi buna bagli: olmayan kullanici icin uretilen sahte
	// hash guncel parametrelerle hesaplaniyor. Eski kayitlar guncellenmezse
	// parametreler yukseltildiginde var olan hesap ile olmayan hesap farkli
	// surelerde cevaplanir ve sizinti TERS yonde geri gelir.
	if !hashGuncel(hash) {
		if yeni, herr := ParolaHashle(parola); herr == nil {
			_, _ = s.db.Exec("UPDATE users SET parola_hash = ? WHERE id = ?", yeni, u.ID)
		}
	}

	u.GorebilecegiCihazlar = kapsamAyristir(kapsam)

	token, err := s.OturumAc(u.ID)
	if err != nil {
		return User{}, "", err
	}

	simdi := time.Now()
	_, _ = s.db.Exec("UPDATE users SET son_giris = ? WHERE id = ?",
		simdi.UTC().Format(tsLayout), u.ID)
	u.SonGiris = &simdi

	return u, token, nil
}

// --------------------------------------------------------------- oturumlar

// OturumAc, yeni bir jeton uretip ozetini saklar. Jetonun kendisi yalnizca
// bu donusle disari cikar; veritabaninda karsiligi yoktur.
func (s *Store) OturumAc(userID int64) (string, error) {
	ham := make([]byte, 32)
	if _, err := rand.Read(ham); err != nil {
		return "", fmt.Errorf("jeton uretilemedi: %w", err)
	}
	token := base64.RawURLEncoding.EncodeToString(ham)

	simdi := time.Now()
	_, err := s.db.Exec(
		"INSERT INTO sessions (token_hash, user_id, olusturuldu, son_kullanim, biter) VALUES (?,?,?,?,?)",
		TokenOzeti(token), userID,
		simdi.UTC().Format(tsLayout),
		simdi.UTC().Format(tsLayout),
		simdi.Add(OturumOmru).UTC().Format(tsLayout))
	if err != nil {
		return "", fmt.Errorf("oturum acilamadi: %w", err)
	}
	return token, nil
}

// Oturum, jetona karsilik gelen kullaniciyi doner. Suresi dolmus oturumlar
// reddedilir ve temizlenir.
func (s *Store) Oturum(token string) (User, error) {
	if token == "" {
		return User{}, ErrOturumGecersiz
	}
	ozet := TokenOzeti(token)

	var (
		u           User
		biter       string
		olusturuldu string
		kapsam      string
	)
	err := s.db.QueryRow(`
		SELECT u.id, u.kullanici_adi, u.rol, u.parola_degistirmeli,
		       u.gorebilecegi_cihazlar, s.biter, s.olusturuldu
		FROM sessions s JOIN users u ON u.id = s.user_id
		WHERE s.token_hash = ?`, ozet).
		Scan(&u.ID, &u.Ad, &u.Rol, &u.ParolaDegistirmeli, &kapsam, &biter, &olusturuldu)

	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrOturumGecersiz
	}
	if err != nil {
		return User{}, fmt.Errorf("oturum okunamadi: %w", err)
	}

	// Kapsam HER ISTEKTE veritabanindan okunuyor: yonetici bir kullanicinin
	// gorebilecegi cihazlari daralttiginda degisiklik aninda etkili olsun,
	// oturum yenilenene kadar beklemesin.
	u.GorebilecegiCihazlar = kapsamAyristir(kapsam)

	// Iki ayri sinir: kayan pencere (biter) ve acilistan itibaren mutlak
	// tavan. Ikisinden biri dolduysa oturum biter.
	mutlakSon := parseTS(olusturuldu).Add(OturumMutlakOmru)
	simdi := time.Now()
	if simdi.After(parseTS(biter)) || simdi.After(mutlakSon) {
		_, _ = s.db.Exec("DELETE FROM sessions WHERE token_hash = ?", ozet)
		return User{}, ErrOturumGecersiz
	}

	// Kullanimda olan oturumun omru uzatilir; her istekte yazmamak icin
	// yalnizca esik asildiginda. Uzatma mutlak tavani asamaz.
	yeniBiter := simdi.Add(OturumOmru)
	if yeniBiter.After(mutlakSon) {
		yeniBiter = mutlakSon
	}
	_, _ = s.db.Exec(`
		UPDATE sessions SET son_kullanim = ?, biter = ?
		WHERE token_hash = ? AND son_kullanim < ?`,
		simdi.UTC().Format(tsLayout),
		yeniBiter.UTC().Format(tsLayout),
		ozet,
		simdi.Add(-OturumUzatmaEsigi).UTC().Format(tsLayout))

	return u, nil
}

// OturumKapat, tek bir oturumu siler (cikis).
func (s *Store) OturumKapat(token string) error {
	_, err := s.db.Exec("DELETE FROM sessions WHERE token_hash = ?", TokenOzeti(token))
	return err
}

// SuresiDolanlariTemizle, biten oturumlari siler. Panel acilisinda cagrilir.
func (s *Store) SuresiDolanlariTemizle() error {
	_, err := s.db.Exec("DELETE FROM sessions WHERE biter < ?",
		time.Now().UTC().Format(tsLayout))
	return err
}

// TokenOzeti, jetonun veritabaninda saklanan karsiligi.
func TokenOzeti(token string) string {
	toplam := sha256.Sum256([]byte(token))
	return hex.EncodeToString(toplam[:])
}

// ------------------------------------------------------------ denetim kaydi

type AuditKaydi struct {
	TS        time.Time `json:"ts"`
	Kullanici string    `json:"kullanici,omitempty"`
	Eylem     string    `json:"eylem"`
	Detay     string    `json:"detay,omitempty"`
	IP        string    `json:"ip,omitempty"`
}

// Denetle, bir olayi denetim kaydina yazar. Hata durumunda cagiran tarafi
// bloklamaz -- denetim kaydi yazilamadi diye giris reddedilmemeli.
//
// Iki dahili hedefe (SQLite audit tablosu, yerel yalnizca-ekleme dosya)
// yazdiktan SONRA, kayitliysa EkDenetimYazici kancasini da cagirir (bkz.
// yukarida) -- bu, auth/api.go'nun DOGRUDAN cagirdigi TUM denetim
// olaylarinin (giris, cikis, parola_degistir, kullanici yonetimi, kurulum)
// ucuncu bir hedefe (OpenObserve, controlpanel/setup.go baglar) de
// ulasmasini saglar. Eskiden bu baglanti yalnizca controlpanel paketindeki
// bir sarmalayicidaydi ve auth/api.go'nun 13 dogrudan Denetle cagrisi o
// sarmalayicidan HIC gecmiyordu (Gorev 9c inceleme Bulgu 1).
func (s *Store) Denetle(kullanici, eylem, detay, ip string) {
	simdi := time.Now().UTC()

	_, err := s.db.Exec(
		"INSERT INTO audit (ts, kullanici, eylem, detay, ip) VALUES (?,?,?,?,?)",
		simdi.Format(tsLayout), bosNil(kullanici), eylem, bosNil(detay), bosNil(ip))
	if err != nil {
		log.Errorf("denetim kaydi yazilamadi: %v", err)
	}

	s.denetimDosyasinaYaz(simdi, kullanici, eylem, detay, ip)

	if f := s.ekDenetim.Load(); f != nil {
		(*f)(kullanici, eylem, detay, ip)
	}
}

// denetimDosyasinaYaz, kaydi yalnizca-ekleme dosyaya da dusurur.
//
// Veritabanindaki kopya silinebilir; bu dosya en azindan silme isleminin
// KENDISININ izini tasir. Tam koruma degil (dosya da silinebilir) ama iki
// ayri yerin birden temizlenmesi gerekir ve bu, tek bir DELETE'ten cok
// daha gorunur bir istir.
func (s *Store) denetimDosyasinaYaz(ts time.Time, kullanici, eylem, detay, ip string) {
	s.denetimMu.Lock()
	defer s.denetimMu.Unlock()

	if s.denetimDosyasi == nil {
		return
	}
	satir, err := json.Marshal(map[string]string{
		"ts": ts.Format(time.RFC3339Nano), "kullanici": kullanici,
		"eylem": eylem, "detay": detay, "ip": ip,
	})
	if err != nil {
		return
	}
	// 10 = satir sonu. Kacis dizisi yerine bayt degeri.
	if _, err := s.denetimDosyasi.Write(append(satir, 10)); err != nil {
		log.Errorf("denetim dosyasina yazilamadi: %v", err)
	}
}

func (s *Store) DenetimKayitlari(limit int) ([]AuditKaydi, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := s.db.Query(`SELECT ts, COALESCE(kullanici,''), eylem,
	                                COALESCE(detay,''), COALESCE(ip,'')
	                         FROM audit ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, fmt.Errorf("denetim kaydi okunamadi: %w", err)
	}
	defer rows.Close()

	out := []AuditKaydi{}
	for rows.Next() {
		var (
			k  AuditKaydi
			ts string
		)
		if err := rows.Scan(&ts, &k.Kullanici, &k.Eylem, &k.Detay, &k.IP); err != nil {
			return nil, err
		}
		k.TS = parseTS(ts)
		out = append(out, k)
	}
	return out, rows.Err()
}

// -------------------------------------------------------------- Argon2id

// Argon2id parametreleri.
//
// 64 MB bellek, bir dogrulamayi ~100 ms'ye cikarir. Onemli olan bellek
// maliyeti: GPU'lar cok sayida cekirdege sahiptir ama her cekirdege 64 MB
// veremezler, bu yuzden paralel deneme sayisi cokuyor. SHA-256'da bir GPU
// saniyede milyarlarca deneme yaparken burada binlerle sinirli kalir.
const (
	argonBellek  = 64 * 1024 // KiB
	argonGecis   = 3
	argonParalel = 4
	argonUzunluk = 32
	tuzUzunluk   = 16
)

// ParolaHashle, parolayi saklanabilir bir kayda cevirir.
//
// Kayit bicimi parametreleri de tasir:
//
//	$argon2id$v=19$m=65536,t=3,p=4$<tuz>$<hash>
//
// Boylece ileride parametreler guclendirildiginde eski parolalar bozulmaz --
// dogrulama her kaydin kendi parametrelerini okur.
// Argon2 her cagrida 64 MiB ayirir. Es zamanlilik sinirsiz olsaydi 100
// paralel istek ~6.4 GB anlik ayirma demek olurdu; panel CoreDNS ile AYNI
// surecte calistigi icin surecin OOM olmasi DNS'i de oldururdu ve ag
// internetsiz kalirdi. Yani en dusuk yetkili rol (izleyici) bile tasarimda
// olmayan bir "agi dusurme" yetkisine sahip olurdu.
//
// Ust sinir 4 -> en fazla ~256 MiB. Kuyruga girenler bekler, reddedilmez;
// normal kullanimda bu bekleme hissedilmez.
const argonEszamanlilik = 4

var (
	argonSemafor = make(chan struct{}, argonEszamanlilik)
	argonAktif   atomic.Int32
	argonZirve   atomic.Int32
)

// argonGir, semafordan yer alir ve gorulen zirve es zamanliligi gunceller.
func argonGir() {
	argonSemafor <- struct{}{}
	aktif := argonAktif.Add(1)
	for {
		zirve := argonZirve.Load()
		if aktif <= zirve || argonZirve.CompareAndSwap(zirve, aktif) {
			break
		}
	}
}

func argonCik() {
	argonAktif.Add(-1)
	<-argonSemafor
}

// ArgonZirve, surec boyunca gorulen en yuksek es zamanli Argon2 sayisi.
// Panelde saglik gostergesi olarak kullanilabilir.
func ArgonZirve() int { return int(argonZirve.Load()) }

func ParolaHashle(parola string) (string, error) {
	argonGir()
	defer argonCik()

	tuz := make([]byte, tuzUzunluk)
	if _, err := rand.Read(tuz); err != nil {
		return "", fmt.Errorf("tuz uretilemedi: %w", err)
	}

	hash := argon2.IDKey([]byte(parola), tuz, argonGecis, argonBellek, argonParalel, argonUzunluk)

	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, argonBellek, argonGecis, argonParalel,
		base64.RawStdEncoding.EncodeToString(tuz),
		base64.RawStdEncoding.EncodeToString(hash)), nil
}

// hashGuncel, kaydin su anki Argon2 parametreleriyle uretilip
// uretilmedigini soyler.
func hashGuncel(kayit string) bool {
	return strings.Contains(kayit,
		fmt.Sprintf("$m=%d,t=%d,p=%d$", argonBellek, argonGecis, argonParalel))
}

// ParolaDogrula, parolayi kayitla karsilastirir.
//
// Karsilastirma subtle.ConstantTimeCompare ile yapilir: normal bir bayt
// karsilastirmasi ilk farkli baytta durur ve gecen sure kac baytin dogru
// oldugunu ele verir.
func ParolaDogrula(kayit, parola string) bool {
	parcalar := strings.Split(kayit, "$")
	if len(parcalar) != 6 || parcalar[1] != "argon2id" {
		return false
	}

	var surum int
	if _, err := fmt.Sscanf(parcalar[2], "v=%d", &surum); err != nil || surum != argon2.Version {
		return false
	}

	var bellek uint32
	var gecis uint32
	var paralel uint8
	if _, err := fmt.Sscanf(parcalar[3], "m=%d,t=%d,p=%d", &bellek, &gecis, &paralel); err != nil {
		return false
	}

	tuz, err := base64.RawStdEncoding.DecodeString(parcalar[4])
	if err != nil {
		return false
	}
	beklenen, err := base64.RawStdEncoding.DecodeString(parcalar[5])
	if err != nil {
		return false
	}

	argonGir()
	gelen := argon2.IDKey([]byte(parola), tuz, gecis, bellek, paralel, uint32(len(beklenen)))
	argonCik()

	return subtle.ConstantTimeCompare(gelen, beklenen) == 1
}

// ------------------------------------------------------------- politikalar

// yayginParolalar, en sik kullanilan parolalar. Tam bir liste degil; amac
// en bariz secimleri engellemek.
var yayginParolalar = map[string]struct{}{
	"123456": {}, "123456789": {}, "12345678": {}, "qwerty": {},
	"password": {}, "parola": {}, "111111": {}, "123123": {},
	"admin": {}, "yonetici": {}, "sifre": {}, "abc123": {},
	"password123": {}, "qwerty123": {}, "1q2w3e4r": {}, "iloveyou": {},
}

// ParolaPolitikasi, parolanin kabul edilebilir olup olmadigini soyler.
// Hata mesaji dogrudan kullaniciya gosterilecek sekilde yazilmistir.
func ParolaPolitikasi(kullaniciAdi, parola string) error {
	if len([]rune(parola)) < 12 {
		return errors.New("parola en az 12 karakter olmali")
	}
	if len(parola) > 256 {
		// Cok uzun parola Argon2id'yi gereksiz yorar; ust sinir koyuyoruz.
		return errors.New("parola en fazla 256 karakter olabilir")
	}
	if _, yaygin := yayginParolalar[strings.ToLower(parola)]; yaygin {
		return errors.New("bu parola cok yaygin, baska bir sey sec")
	}
	if strings.EqualFold(parola, kullaniciAdi) {
		return errors.New("parola kullanici adiyla ayni olamaz")
	}

	var harf, digerKarakter bool
	for _, r := range parola {
		switch {
		case unicode.IsLetter(r):
			harf = true
		default:
			digerKarakter = true
		}
	}
	if !harf || !digerKarakter {
		return errors.New("parola yalnizca harflerden veya yalnizca rakamlardan olusamaz")
	}
	return nil
}

// AdPolitikasi, kullanici adini dogrular.
func AdPolitikasi(ad string) error {
	if n := len([]rune(ad)); n < 3 || n > 32 {
		return errors.New("kullanici adi 3-32 karakter olmali")
	}
	for _, r := range ad {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '.' && r != '_' && r != '-' {
			return errors.New("kullanici adi yalnizca harf, rakam, nokta, alt cizgi ve tire icerebilir")
		}
	}
	return nil
}

// --------------------------------------------------------------- yardimci

func parseTS(s string) time.Time {
	for _, layout := range []string{tsLayout, "2006-01-02 15:04:05", time.RFC3339Nano} {
		if t, err := time.ParseInLocation(layout, s, time.UTC); err == nil {
			return t.Local()
		}
	}
	return time.Time{}
}

func bosNil(s string) any {
	if s == "" {
		return nil
	}
	return s
}
