import { expect, test } from '@playwright/test'

import { VARSAYILAN_PROFIL, apiSahte } from './api-sahte.js'
import { kuraliAc, sekmeyiAc } from './yardimcilar.js'

// Genel panel davranislari (bulgular Ö3, Ö4, Ö2'nin arayuz tarafi,
// UlkeDagilimi yarisi, sekme klavye erisimi). Sunucuya hic baglanilmiyor
// -- apiSahte() tum /api uclarini sahteler.

test.describe('silinen id yeniden kullanilmaz (bulgu Ö3)', () => {
  test('kural', async ({ page }) => {
    page.on('dialog', (d) => d.accept())
    await apiSahte(page)
    await sekmeyiAc(page)

    await page.getByRole('button', { name: 'test kurali kuralını sil' }).click()
    await page.locator('#kural-yeni').click()

    const yuva = page.locator('.kosul-yuvasi[data-kural-id]')
    await expect(yuva).toHaveAttribute('data-kural-id', '2')
  })

  test('grup', async ({ page }) => {
    await apiSahte(page, { gruplarYaniti: [{ id: 1, ad: 'g1', uyeler: ['10.0.0.0/24'] }] })
    await sekmeyiAc(page, 'Gruplar')

    await page.getByRole('button', { name: 'g1 grubunu sil' }).click()
    await page.locator('#grup-yeni').click()

    await expect(page.locator('[data-grup-id]')).toHaveAttribute('data-grup-id', '2')
  })

  test('plan', async ({ page }) => {
    page.on('dialog', (d) => d.accept())
    await apiSahte(page, {
      planlarYaniti: [{ id: 1, ad: 'Ders', tur: 'tekil', gunler: ['pzt'], baslangic: '08:00', bitis: '16:00' }],
    })
    await sekmeyiAc(page, 'Zaman planları')

    await page.getByRole('button', { name: 'Ders planını sil' }).click()
    await expect(page.locator('#zp-liste tr.bos')).toBeVisible()

    await page.locator('#zp-yeni-tekil').click()
    await page.locator('#zp-tekil-isim').fill('Yeni plan')
    await page.locator('.zp-gun[value="sal"]').check()
    await page.locator('#zp-tekil-baslangic').fill('09:00')
    await page.locator('#zp-tekil-bitis').fill('10:00')
    await page.locator('#zp-tekil-kaydet').click()

    await expect(page.locator('[data-plan-id]')).toHaveAttribute('data-plan-id', '2')
  })

  test('yönlendirme', async ({ page }) => {
    // YonlendirmeSecici'de adres SILME eylemi yok (adresler yalnizca
    // Kaydet sirasinda kullanilmayanlar budanarak sunucuda kaybolur,
    // spec S3.4) -- bu yuzden "sil, sonra ekle" senaryosu diger uctekine
    // (kural/grup/plan) ayni sekilde kurulamiyor. Burada id ATAMASININ
    // (artik PARENT'ta, YonlendirmeSecici'de DEGIL -- bkz. DnsKurallariSekmesi.
    // yeniAdresEklendi) ARKA ARKAYA IKI ekleme icin de DOGRU ve BENZERSIZ
    // calistigini dogruluyoruz: fixture'daki tek adres id=1 iken ardidan
    // eklenen iki adres 2 ve 3 almali, 1'i ya da birbirini TEKRARLAMAMALI.
    await apiSahte(page, {
      kurallarYaniti: {
        ad: 'varsayilan',
        yonlendirmeler: [{ id: 1, ad: 'A', hedef: '1.1.1.1' }],
        kurallar: [{ id: 1, ad: 'yonlendiren', aksiyon: 'yonlendir', hedef_id: 1, kosul: { combinator: 'and', rules: [] } }],
      },
    })
    await sekmeyiAc(page)
    await kuraliAc(page, 'yonlendiren')

    const hedefSecici = page.locator('.kural-baslik select[aria-label="Yönlendirme hedefi"]')

    await hedefSecici.selectOption('__yeni__')
    await page.getByLabel('Yeni yönlendirme adı').fill('B')
    await page.getByLabel('Yeni yönlendirme hedefi').fill('2.2.2.2')
    await page.getByRole('button', { name: 'Ekle' }).click()
    await expect(hedefSecici).toHaveValue('2')

    await hedefSecici.selectOption('__yeni__')
    await page.getByLabel('Yeni yönlendirme adı').fill('C')
    await page.getByLabel('Yeni yönlendirme hedefi').fill('3.3.3.3')
    await page.getByRole('button', { name: 'Ekle' }).click()
    await expect(hedefSecici).toHaveValue('3')
  })
})

test('sekme degisince taslak korunur (bulgu Ö4)', async ({ page }) => {
  await apiSahte(page)
  await sekmeyiAc(page)

  const adGirdisi = page.locator('.kural-ad').first()
  await adGirdisi.fill('değişmiş ad')

  await page.getByRole('tab', { name: 'Panel' }).click()
  await page.getByRole('tab', { name: 'DNS sorgu kuralları' }).click()

  await expect(adGirdisi).toHaveValue('değişmiş ad')
  await expect(page.locator('#kural-kaydet')).toBeEnabled()
})

test('GET 503 te kaydet kapali', async ({ page }) => {
  await apiSahte(page, { gruplarDurum: 503 })
  await sekmeyiAc(page, 'Gruplar')

  await expect(page.getByText('Redis’e ulaşılamadı, veriler yüklenemedi.')).toBeVisible()
  await expect(page.locator('#grup-kaydet')).toHaveCount(0)
  await expect(page.locator('#grup-yeni')).toHaveCount(0)
})

test('ulke dagilimi gec yanit eski satira yazilmaz', async ({ page }) => {
  await apiSahte(page)
  await page.route('**/api/ulkeler', (route) => route.fulfill({
    json: [{ ulke: 'DE', alan_sayisi: 2 }, { ulke: 'TR', alan_sayisi: 1 }],
  }))
  await page.route('**/api/ulkeler/DE*', async (route) => {
    // DE'nin yaniti YAVAS -- TR'ye gecildiginde hala ucuyor olacak.
    await new Promise((r) => setTimeout(r, 500))
    await route.fulfill({ json: ['de-alani.com'] })
  })
  await page.route('**/api/ulkeler/TR*', (route) => route.fulfill({ json: ['tr-alani.com'] }))

  await sekmeyiAc(page, 'Panel')

  await page.getByRole('button', { name: /DE$/ }).click()
  // DE henuz YANIT VERMEDEN TR'ye gec.
  await page.getByRole('button', { name: /TR$/ }).click()
  await expect(page.getByText('tr-alani.com')).toBeVisible()

  // DE'nin GECIKMIS yaniti simdi gelsin -- TR'nin satirinin UZERINE
  // YAZMAMALI.
  await page.waitForTimeout(700)
  await expect(page.getByText('tr-alani.com')).toBeVisible()
  await expect(page.getByText('de-alani.com')).toHaveCount(0)
})

// Sekmeler artik hep monte (bulgu Ö4) -- ama bu, DnsKurallariSekmesi'nin
// grup/zaman acilir listelerini YALNIZCA ILK yuklemede cekip bir daha
// HIC tazelememesi riskini doguruyordu (final inceleme bulgusu):
// Gruplar sekmesinde olusturulan yeni bir grup, DNS kurallari sekmesine
// DONULENE kadar kosul agacinin "Istemci grubu" acilir listesinde HIC
// gorunmuyordu.
test('gruplar sekmesinde eklenen grup, DNS kurallarina DONULDUGUNDE acilir listede gorunur', async ({ page }) => {
  // Mock'un KENDI durumu: test, araya girip "Redis'teki" grup listesini
  // degistiriyor -- hangi /api/gruplar cagrisinin tam olarak ne zaman
  // oldugunu saymaya BAGIMLI olmadan (mount'ta BIRDEN FAZLA yakin
  // cagri olabilir, bu test onlarin SAYISINI degil SONUCUNU dogrular).
  let gruplar = [{ id: 1, ad: 'eski-grup', uyeler: ['10.0.0.0/24'] }]
  await apiSahte(page, {
    kurallarYaniti: {
      ad: 'varsayilan',
      yonlendirmeler: [],
      kurallar: [{
        id: 1, ad: 'grup kurali', aksiyon: 'block',
        kosul: { combinator: 'and', rules: [{ field: 'grup', operator: '=', value: '' }] },
      }],
    },
  })
  await page.route('**/api/gruplar', (route) => route.fulfill({ json: gruplar }))

  await sekmeyiAc(page)
  await kuraliAc(page, 'grup kurali')
  const grupSecimi = page.locator('.kosul-yuvasi select[aria-label="Değer"]')
  await expect(grupSecimi.locator('option')).toHaveCount(2) // "— grup seç —" + eski-grup

  // "Gruplar" sekmesinde YENI bir grup olustu (Redis'teki liste degisti).
  gruplar = [...gruplar, { id: 2, ad: 'yeni-grup', uyeler: ['10.0.1.0/24'] }]

  await page.getByRole('tab', { name: 'Gruplar' }).click()
  await page.getByRole('tab', { name: 'DNS sorgu kuralları' }).click()

  await expect(grupSecimi.locator('option')).toHaveCount(3)
  await expect(grupSecimi.locator('option').last()).toHaveText('yeni-grup')
})

test('sekmeler ok tuslariyla gezilir', async ({ page }) => {
  await apiSahte(page)
  await page.goto('/')

  await page.getByRole('tab', { name: 'Panel' }).click()
  await page.keyboard.press('ArrowRight')
  await expect(page.getByRole('tab', { name: 'Kayıtlar' })).toBeFocused()
  await expect(page.getByRole('tab', { name: 'Kayıtlar' })).toHaveAttribute('aria-selected', 'true')

  await page.keyboard.press('End')
  await expect(page.getByRole('tab', { name: 'Kullanıcılar' })).toBeFocused()

  await page.keyboard.press('Home')
  await expect(page.getByRole('tab', { name: 'Panel' })).toBeFocused()
})
