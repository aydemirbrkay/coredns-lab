// RedisErisilemezMesaji, kural/grup/plan sekmelerinin UCUNUN 503
// dondurdugu (Redis'e erisilemedi) durumda gosterilen ortak blok.
// Bu sekmelerde DUZENLEME ekrani GOSTERILMEZ: Redis gecici cokmusken
// acilan bos bir ekranda yapilan bir Kaydet, GERCEKTE VAR OLAN kayitlarin
// uzerine bos bir liste yazabilirdi (bulgu Ö2'nin arayuz tarafi).
export default function RedisErisilemezMesaji({ onYenidenDene }) {
  return (
    <div className="redis-erisilemez">
      <p className="hata">Redis’e ulaşılamadı, veriler yüklenemedi.</p>
      <button type="button" onClick={onYenidenDene}>Yeniden dene</button>
    </div>
  )
}
