import { defineConfig } from '@playwright/test'

// Panelin Playwright testleri: gercek bir CoreDNS/Redis'e BAGLANMAZ --
// her test /api/* uclarini page.route() ile sahteler (bkz. tests/api-sahte.js).
// Amac YALNIZCA istemci davranisi (odak korunumu, kaydet kilidi, istemci
// dogrulamasi); sunucu entegrasyonu Go taraftaki testlerde zaten kapsanmis.
export default defineConfig({
  testDir: 'tests',
  fullyParallel: true,
  reporter: 'list',
  use: {
    baseURL: 'http://127.0.0.1:5174',
  },
  webServer: {
    // --host 127.0.0.1: Windows'ta "localhost" bazen ::1'e cozulup
    // Playwright'in asagidaki 127.0.0.1 saglik kontrolunu suresiz
    // bekletebiliyor -- ikisini de AYNI arayuze sabitliyoruz.
    command: 'npm run dev -- --port 5174 --strictPort --host 127.0.0.1',
    url: 'http://127.0.0.1:5174',
    reuseExistingServer: !process.env.CI,
    timeout: 30000,
  },
  projects: [
    { name: 'chromium', use: { browserName: 'chromium' } },
  ],
})
