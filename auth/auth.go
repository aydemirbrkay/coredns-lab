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
	"errors"
	"fmt"
	"strings"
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
	OturumOmru        = 12 * time.Hour
	OturumUzatmaEsigi = time.Hour // son kullanimdan bu kadar gecmisse tazele
)

var (
	ErrKimlikGecersiz = errors.New("kullanici adi veya parola hatali")
	ErrKullaniciVar   = errors.New("bu kullanici adi zaten kayitli")
	ErrKullaniciYok   = errors.New("kullanici bulunamadi")
	ErrOturumGecersiz = errors.New("oturum gecersiz veya suresi dolmus")
	ErrRolGecersiz    = errors.New("rol 'yonetici' veya 'izleyici' olmali")
)

// User, panele giris yapabilen hesap.
type User struct {
	ID          int64      `json:"id"`
	Ad          string     `json:"kullanici_adi"`
	Rol         string     `json:"rol"`
	Olusturuldu time.Time  `json:"olusturuldu"`
	SonGiris    *time.Time `json:"son_giris,omitempty"`
}

func (u User) YoneticiMi() bool { return u.Rol == RolYonetici }

// ---------------------------------------------------------------- depolama

const tsLayout = "2006-01-02 15:04:05.000"

type Store struct {
	db *sql.DB

	// sahteHash, var olmayan bir kullanici adi denendiginde dogrulanan
	// kayit. Bkz. Giris -- zamanlama sizintisini kapatir.
	sahteHash string
}

// Open, auth veritabanini acar ve semayi uygular.
func Open(dsn string) (*Store, error) {
	// foreign_keys ON: kullanici silindiginde oturumlari da silinsin.
	// SQLite'ta bu pragma varsayilan olarak KAPALIDIR ve baglanti bazlidir.
	full := dsn + "?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)" +
		"&_pragma=foreign_keys(1)"
	if strings.Contains(dsn, "?") {
		full = dsn + "&_pragma=foreign_keys(1)"
	}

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

	s := &Store{db: db}

	// Sahte hash bir kez uretilir: gercek bir dogrulama kadar surer ama
	// hicbir parolayla eslesmez.
	h, err := ParolaHashle("bu-parola-hicbir-hesaba-ait-degil")
	if err != nil {
		db.Close()
		return nil, err
	}
	s.sahteHash = h

	return s, nil
}

func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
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
		"INSERT INTO users (kullanici_adi, parola_hash, rol, olusturuldu) VALUES (?,?,?,?)",
		ad, hash, rol, simdi.UTC().Format(tsLayout))
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			return User{}, ErrKullaniciVar
		}
		return User{}, fmt.Errorf("kullanici eklenemedi: %w", err)
	}

	id, _ := res.LastInsertId()
	return User{ID: id, Ad: ad, Rol: rol, Olusturuldu: simdi}, nil
}

// Kullanicilar, tum hesaplari doner.
func (s *Store) Kullanicilar() ([]User, error) {
	rows, err := s.db.Query(`SELECT id, kullanici_adi, rol, olusturuldu, son_giris
	                         FROM users ORDER BY olusturuldu`)
	if err != nil {
		return nil, fmt.Errorf("kullanicilar okunamadi: %w", err)
	}
	defer rows.Close()

	out := []User{}
	for rows.Next() {
		var (
			u  User
			ol string
			sg sql.NullString
		)
		if err := rows.Scan(&u.ID, &u.Ad, &u.Rol, &ol, &sg); err != nil {
			return nil, err
		}
		u.Olusturuldu = parseTS(ol)
		if sg.Valid {
			t := parseTS(sg.String)
			u.SonGiris = &t
		}
		out = append(out, u)
	}
	return out, rows.Err()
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

	if _, err := tx.Exec("UPDATE users SET parola_hash = ? WHERE id = ?", hash, id); err != nil {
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
		u    User
		hash string
	)
	err := s.db.QueryRow(
		"SELECT id, kullanici_adi, parola_hash, rol FROM users WHERE kullanici_adi = ?", ad).
		Scan(&u.ID, &u.Ad, &hash, &u.Rol)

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
		u     User
		biter string
	)
	err := s.db.QueryRow(`
		SELECT u.id, u.kullanici_adi, u.rol, s.biter
		FROM sessions s JOIN users u ON u.id = s.user_id
		WHERE s.token_hash = ?`, ozet).Scan(&u.ID, &u.Ad, &u.Rol, &biter)

	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrOturumGecersiz
	}
	if err != nil {
		return User{}, fmt.Errorf("oturum okunamadi: %w", err)
	}

	if time.Now().After(parseTS(biter)) {
		_, _ = s.db.Exec("DELETE FROM sessions WHERE token_hash = ?", ozet)
		return User{}, ErrOturumGecersiz
	}

	// Kullanimda olan oturumun omru uzatilir; her istekte yazmamak icin
	// yalnizca esik asildiginda.
	simdi := time.Now()
	_, _ = s.db.Exec(`
		UPDATE sessions SET son_kullanim = ?, biter = ?
		WHERE token_hash = ? AND son_kullanim < ?`,
		simdi.UTC().Format(tsLayout),
		simdi.Add(OturumOmru).UTC().Format(tsLayout),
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
func (s *Store) Denetle(kullanici, eylem, detay, ip string) {
	_, err := s.db.Exec(
		"INSERT INTO audit (ts, kullanici, eylem, detay, ip) VALUES (?,?,?,?,?)",
		time.Now().UTC().Format(tsLayout), bosNil(kullanici), eylem, bosNil(detay), bosNil(ip))
	if err != nil {
		log.Errorf("denetim kaydi yazilamadi: %v", err)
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
func ParolaHashle(parola string) (string, error) {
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

	gelen := argon2.IDKey([]byte(parola), tuz, gecis, bellek, paralel, uint32(len(beklenen)))
	return subtle.ConstantTimeCompare(gelen, beklenen) == 1
}

// ------------------------------------------------------------- politikalar

// yaygınParolalar, en sik kullanilan parolalar. Tam bir liste degil; amac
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
