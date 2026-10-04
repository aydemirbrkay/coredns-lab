// api-sahte.js, DNS sorgu kurallari sekmesinin Playwright testleri icin
// TUM /api/* uclarini sahteler. Gercek bir CoreDNS/Redis'e hic ihtiyac
// yok: page.route() istegi TARAYICI icinde yakalar, vite dev sunucusunun
// /api proxy'sine (vite.config.js) hic ulasmaz.
export const VARSAYILAN_PROFIL = {
  ad: 'varsayilan',
  yonlendirmeler: [],
  kurallar: [
    {
      id: 1,
      ad: 'test kurali',
      aksiyon: 'block',
      block_bicimi: 'ZERO_IP',
      kosul: {
        combinator: 'and',
        rules: [{ field: 'domain', operator: 'subdomainOf', value: 'instagram.com' }],
      },
    },
  ],
}

const VARSAYILAN_KATALOG = [
  { alan: 'instagram.com', kategori: 'sosyal_medya', platform: 'instagram' },
]

// apiSahte, sayfanin ag isteklerini sahteler.
//   - kurallarYaniti: GET /api/kurallar'in dondurdugu profil.
//   - postGecikmeMs: POST /api/kurallar'in yanit vermeden once bekledigi sure.
//   - postDurum/postGovde: POST /api/kurallar'in durum kodu/govdesi.
export async function apiSahte(page, { kurallarYaniti = VARSAYILAN_PROFIL, postGecikmeMs = 0, postDurum = 200, postGovde = '' } = {}) {
  await page.route('**/api/sorgular', (route) => route.fulfill({ json: [] }))
  await page.route('**/api/katalog', (route) => route.fulfill({ json: VARSAYILAN_KATALOG }))
  await page.route('**/api/ulkeler', (route) => route.fulfill({ json: [] }))
  await page.route('**/api/gruplar', (route) => route.fulfill({ json: [] }))
  await page.route('**/api/zamanplanlari', (route) => route.fulfill({ json: [] }))
  await page.route('**/api/kurallar', async (route) => {
    if (route.request().method() !== 'POST') {
      await route.fulfill({ json: kurallarYaniti })
      return
    }
    if (postGecikmeMs > 0) await new Promise((r) => setTimeout(r, postGecikmeMs))
    await route.fulfill({ status: postDurum, body: postGovde })
  })
}
