# Test verisi

`GeoIP2-Country-Test.mmdb`, MaxMind'in **resmi test fixture**'idir.

- Kaynak: <https://github.com/maxmind/MaxMind-DB> (`test-data/` dizini)
- Lisans: **Apache License 2.0**
- Boyut: ~19 KB

## Neden depoda duruyor

Gercek `GeoLite2-Country.mmdb` (~9 MB) depoya commit **edilmiyor**: MaxMind
lisansina tabi, haftalik degisiyor ve ikili bir dosya. Testler yalnizca ona
baglansaydi CI'da (windows-latest, dosya yok) **sessizce atlanirlardi** --
ozellikle es zamanlilik (`TestReloadEszamanliAramaylaGuvenli`) ve nil
guvenligi testleri, yani otomatik kosmasi en kritik olanlar.

Bu fixture ile yapisal davranisin tamami CI'da dogrulaniyor. Yalnizca
"gercek dunya verisi dogru mu" diyen tek bir test (`TestLookupGercekVeritabaniylaCalisir`)
ve olcumler (benchmark) gercek dosyayi arar; yoksa atlanir.

## Icerdigi adresler (testlerde kullanilanlar)

| Adres | Ulke |
|---|---|
| `81.2.69.142` | GB |
| `2.125.160.216` | GB |
| `89.160.20.112` | SE |
| `2a02:d900::1` | SE |

Ozel/yerel adresler (`127.0.0.1`, `192.168.1.50`, `10.0.0.1`, `::1`) ve
`8.8.8.8` bu fixture'da **yoktur** -- "bulunamadi" yolunu test etmek icin
kullanilirlar.
