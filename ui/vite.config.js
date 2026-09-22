import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'

export default defineConfig({
  plugins: [react()],

  // Panel kok yoldan servis ediliyor: setup.go'da mux.Handle("/", FileServer).
  // Panel bir alt yola tasinirsa burasi './' olmali.
  base: '/',

  build: {
    // Cikti go:embed'in baktigi dizine yaziliyor.
    //
    // KAYNAK ile CIKTI AYRI AGACLARDA: kaynak ui/, cikti webpanel/web/.
    // Sebep teknik bir kisit -- //go:embed paket dizininin DISINA cikamaz
    // (desende ".." kullanilamaz), dolayisiyla gomulen dosyalar
    // webpanel/ icinde kalmak ZORUNDA. Kaynagin kokte durmasi ise
    // karisik Go+JS depolarinin standardi.
    outDir: '../webpanel/web',

    // outDir proje kokunun DISINDA: Vite normalde uyarir ve temizlemez.
    // Acikca izin veriyoruz, yoksa eski cikti birikir.
    emptyOutDir: true,

    // Duz yerlesim: index.html + panel.js + panel.css. Eski panelin
    // dosya duzeniyle ayni.
    assetsDir: '',

    rollupOptions: {
      output: {
        // Icerik hash'i YOK. Uc sebep:
        //  1) Eski panel de hash'siz app.js/style.css sunuyordu -- birebir
        //     port'un onbellek davranisi da ayni kalsin.
        //  2) Cikti git'e commit edildigi icin her derlemede dosya ADI
        //     degismesin; diff yalnizca icerik olsun, silinen/eklenen
        //     dosya olmasin.
        //  3) go:embed "." veya "_" ile baslayan dosyalari ATLAR. Sabit ad
        //     ve "parca-" oneki, rollup'in uretebilecegi
        //     "_commonjsHelpers-<hash>.js" gibi bir dosyanin sessizce
        //     gomulmemesini imkansiz kiliyor.
        entryFileNames: 'panel.js',
        chunkFileNames: 'parca-[name].js',
        // DIKKAT: tek bir CSS dosyasi varsayiliyor (src/style.css). Ikinci
        // bir CSS eklenirse ad cakisir -- bu kisit bilincli.
        assetFileNames: 'panel.[ext]',
      },
    },
  },

  server: {
    port: 5173,
    // "npm run dev" sirasinda /api istekleri ayakta olan Go surecine gider.
    // Yollar birebir eslestigi icin rewrite, ayni makine oldugu icin de
    // changeOrigin gerekmiyor.
    proxy: { '/api': 'http://127.0.0.1:8080' },
  },
})
