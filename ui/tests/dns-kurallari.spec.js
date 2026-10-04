import { expect, test } from '@playwright/test'

import { apiSahte } from './api-sahte.js'
import { kuraliAc, sekmeyiAc } from './yardimcilar.js'

// DNS sorgu kurallari sekmesinin istemci tarafi davranislari (bulgular
// K1, Ö5, Ö6, 3b). Sunucuya hic baglanilmiyor -- apiSahte() tum /api
// uclarini sahteler.

test('odak tus tus korunur', async ({ page }) => {
  await apiSahte(page)
  await sekmeyiAc(page)
  await kuraliAc(page)

  const deger = page.locator('.kosul-yuvasi [aria-label="Değer"]').first()
  await deger.fill('')
  await deger.pressSequentially('test', { delay: 30 })

  await expect(deger).toHaveValue('test')
  const odaktaMi = await deger.evaluate((el) => el === document.activeElement)
  expect(odaktaMi).toBe(true)
})

test('acik liste yoklamada kapanmaz', async ({ page }) => {
  await apiSahte(page)
  await sekmeyiAc(page)
  await kuraliAc(page)

  const yuva = page.locator('.kosul-yuvasi')
  await expect(yuva).toBeVisible()
  // SADECE konteynerin GORUNUR kalmasi yetmez: DegerKutusu'nun kimligi
  // (RQB'nin controlElements.valueEditor olarak aldigi fonksiyon REFERANSI)
  // her yoklamada degisirse React o elemani SOKUP YENIDEN TAKAR --
  // konteyner GORUNUR kalir ama ICERIDEKI girdi/secim BASKA bir DOM
  // dugumudur (bulgu: final inceleme, App.jsx'teki
  // "kategoriAdlari.filter(...)" HER render'da yeni bir dizi -- ve
  // dolayisiyla DegerKutusu'nun useCallback'i YENI bir fonksiyon --
  // uretiyordu). Asil dugumun AYNI kalip kalmadigini dogrudan olcuyoruz.
  const degerTutamagi = await page.locator('.kosul-yuvasi [aria-label="Değer"]').first().elementHandle()
  await page.waitForTimeout(1300)
  const halaBagliMi = await degerTutamagi.evaluate((el) => el.isConnected)
  expect(halaBagliMi).toBe(true)
  await expect(yuva).toBeVisible()
})

// K1'in poll-tetikli varyanti: odak kaybi/deger kesilmesi yalnizca HIZLI
// yazimda (ayni render penceresinde) degil, bir yoklama turunu KAPSAYAN
// normal insan yazim hizinda da olmamali.
test('odak yoklama turu boyunca korunur', async ({ page }) => {
  await apiSahte(page)
  await sekmeyiAc(page)
  await kuraliAc(page)

  const deger = page.locator('.kosul-yuvasi [aria-label="Değer"]').first()
  await deger.fill('')
  await deger.click()
  // App.jsx'teki POLL_ARALIGI_MS = 1000: 5 karakter x 300ms = 1500ms,
  // en az bir yoklama turunu KESINLIKLE kapsar.
  for (const ch of 'abcde') {
    await deger.press(ch)
    await page.waitForTimeout(300)
  }

  await expect(deger).toHaveValue('abcde')
  const odaktaMi = await deger.evaluate((el) => el === document.activeElement)
  expect(odaktaMi).toBe(true)
})

test('kategori bos deger yer tutucu', async ({ page }) => {
  await apiSahte(page)
  await sekmeyiAc(page)
  await kuraliAc(page)

  await page.getByRole('button', { name: '+ Koşul' }).click()
  const alanSecimleri = page.locator('.kosul-yuvasi select[aria-label="Değer"]')
  // Yeni eklenen kosulun ALAN secimi varsayilan olarak "domain" -- Kategori'ye
  // cevirmek icin ilk .rule'un alan <select>'ini bulup degistiriyoruz.
  const yeniKural = page.locator('.kosul-yuvasi .rule').last()
  await yeniKural.locator('select').first().selectOption('kategori')

  const degerSecimi = yeniKural.locator('select[aria-label="Değer"]')
  await expect(degerSecimi).toHaveValue('')
  await expect(degerSecimi.locator('option:checked')).toHaveText('seçin…')
})

test('kaydet suruyorken devre disi', async ({ page }) => {
  await apiSahte(page, { postGecikmeMs: 600 })
  await sekmeyiAc(page)

  const ad = page.locator('.kural-ad').first()
  await ad.pressSequentially(' !', { delay: 30 })

  const kaydetBtn = page.locator('#kural-kaydet')
  await expect(kaydetBtn).toBeEnabled()
  await kaydetBtn.click()
  // Mock yanit 600ms surdugu icin dar bir zaman asimiyla kontrol ediyoruz:
  // eski kod istek bitene KADAR degil, hic devre disi BIRAKMIYORDU
  // (disabled={!degisti} -- degisti yalnizca YANIT geldikten SONRA false
  // oluyordu). Bu dar pencere, "sonunda devre disi olur" gibi YANLIS
  // POZITIF bir yesili (yanit tamamlanip degisti=false oldugunda da
  // disabled=true olur) elemek icin bilerek kisa tutuldu.
  await expect(kaydetBtn).toBeDisabled({ timeout: 200 })
})

test('arada duzenleme kaydedildi sayilmaz', async ({ page }) => {
  await apiSahte(page, { postGecikmeMs: 500 })
  await sekmeyiAc(page)

  const ad = page.locator('.kural-ad').first()
  await ad.pressSequentially(' !', { delay: 30 })

  const kaydetBtn = page.locator('#kural-kaydet')
  await kaydetBtn.click()

  // Istek SURERKEN baska bir duzenleme yap.
  await ad.pressSequentially('?', { delay: 30 })

  // Istek bitsin (600ms gecikmeden fazla bekle).
  await page.waitForTimeout(800)

  await expect(page.locator('#kural-durum')).not.toHaveText('kaydedildi')
  await expect(kaydetBtn).toBeEnabled()
})

test('gecersiz CIDR kaydeti kapatir', async ({ page }) => {
  await apiSahte(page)
  await sekmeyiAc(page)
  await kuraliAc(page)

  const ilkKural = page.locator('.kosul-yuvasi .rule').first()
  await ilkKural.locator('select').first().selectOption('istemci_ip')

  const degerKutusu = ilkKural.locator('input[aria-label="Değer"]')
  await degerKutusu.fill('boyle-bir-cidr-yok')

  await expect(page.locator('#kural-kaydet')).toBeDisabled()
})
