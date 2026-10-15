# ui/ — kontrol panelinin arayuz kaynagi

React + Vite. Bu dizin panelin **kaynak kodu**; uretilen cikti
`webpanel/web/`'e yaziliyor.

## Kaynak ve cikti neden ayri agaclarda

Teknik bir kisit: **`//go:embed` paket dizininin disina cikamaz** --
desende `..` kullanilamaz. Gomulen dosyalar bu yuzden `webpanel/` icinde
kalmak ZORUNDA. Kaynagin kokte (`ui/`) durmasi ise karisik Go+JS
depolarinin standardi: depoyu klonlayan biri bir frontend oldugunu
hemen gorur.

```
ui/                 <- KAYNAK, elle duzenlenen
  src/
  vite.config.js    outDir: '../webpanel/web'
webpanel/
  embed.go          //go:embed web
  web/              <- URETILEN, elle duzenlenmez
```

## `webpanel/web/` URETILMISTIR -- elle duzenleme

Oradaki `index.html`, `panel.js` ve `panel.css` dosyalarini **elle
degistirme**. Her `npm run build` onlari siliyor (`emptyOutDir`) ve
bastan yaziyor. Degisiklik buraya, `src/` altina yapilir.

## Cikti neden git'e commit ediliyor

`go:embed` **derleme zamaninda** calisiyor. `webpanel/web/` bos olursa
yalnizca `go build` degil, `go vet`, `go test` ve editordeki gopls de
kirilir -- yani `webpanel` paketi npm kurulu olmadan var olamaz hale
gelir. Cikti commit edildigi icin depoyu klonlayan biri Node kurmadan
`go build` yapabiliyor ve CI'in "saf Go" adimlari degismeden calisiyor.

Diff gurultusu olmasin diye dosya adlari **hash'siz ve sabit**: her
derlemede ayni uc dosya degisiyor, silinen/eklenen dosya olmuyor.

## Gelistirme

```bash
npm --prefix ui install          # bir kez

# 1. terminal: Go tarafi (API'yi 8080'de servis eder)
go run . -conf Corefile.test

# 2. terminal: Vite dev sunucusu (5173), /api'yi 8080'e proxy'ler
npm --prefix ui run dev
```

Dev sunucusunda React StrictMode effect'leri iki kez calistiriyor, bu
yuzden acilista `/api/katalog` **iki** istek olarak gorunur. Beklenen
davranis; istek sayisini dogrulaman gerekiyorsa production derlemesi
uzerinden bak.

## Derleme

```bash
npm --prefix ui run build     # ../webpanel/web'e yazar
go build ./...                # ciktiyi binary'ye gomer
```

Derledikten sonra `webpanel/web/` degisikliklerini commit'e eklemeyi
unutma -- yoksa binary eski paneli gomer. `tools/dogrula.ps1` bunu
kontrol ediyor.

## Dizin duzeni

```
src/
  main.jsx          giris; style.css'i import eder
  App.jsx           TUM state burada, sekmeler HEP monte (hidden ile gizlenir)
  style.css         tek global stil
  uclar.js          /api cagrilari
  bicim.js          tarih/sure/IP bicimlendirme
  useIpucu.js       [data-ne] ipucu sistemi
  bilesenler/       tekrar kullanilan parcalar
  sekmeler/         yedi sekme; ikisi canli, besi olu markup
```
