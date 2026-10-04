// api-sahte.js, panelin Playwright testleri icin TUM /api/* uclarini
// sahteler. Gercek bir CoreDNS/Redis'e hic ihtiyac yok: page.route()
// istegi TARAYICI icinde yakalar, vite dev sunucusunun /api proxy'sine
// (vite.config.js) hic ulasmaz.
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

function durumYanitiBagla(route, { durum, govde }) {
  if (durum !== 200) return route.fulfill({ status: durum, body: '' })
  return route.fulfill({ json: govde })
}

// apiSahte, sayfanin ag isteklerini sahteler.
//   - kurallarGetHandler verilirse GET /api/kurallar icin kurallarYaniti
//     YERINE o cagrilir (sira/durum kontrolu gereken testler icin).
//   - postGecikmeMs/postDurum/postGovde: POST /api/kurallar'in davranisi.
//   - gruplarYaniti/gruplarDurum, planlarYaniti/planlarDurum: GET
//     /api/gruplar, /api/zamanplanlari.
export async function apiSahte(page, {
  kurallarYaniti = VARSAYILAN_PROFIL,
  kurallarGetHandler,
  postGecikmeMs = 0, postDurum = 200, postGovde = '',
  gruplarYaniti = [], gruplarDurum = 200,
  planlarYaniti = [], planlarDurum = 200,
} = {}) {
  await page.route('**/api/sorgular', (route) => route.fulfill({ json: [] }))
  await page.route('**/api/katalog', (route) => route.fulfill({ json: VARSAYILAN_KATALOG }))
  await page.route('**/api/ulkeler', (route) => route.fulfill({ json: [] }))
  await page.route('**/api/gruplar', (route) => durumYanitiBagla(route, { durum: gruplarDurum, govde: gruplarYaniti }))
  await page.route('**/api/zamanplanlari', (route) => durumYanitiBagla(route, { durum: planlarDurum, govde: planlarYaniti }))
  await page.route('**/api/kurallar', async (route) => {
    if (route.request().method() === 'POST') {
      if (postGecikmeMs > 0) await new Promise((r) => setTimeout(r, postGecikmeMs))
      await route.fulfill({ status: postDurum, body: postGovde })
      return
    }
    if (kurallarGetHandler) {
      await kurallarGetHandler(route)
      return
    }
    await route.fulfill({ json: kurallarYaniti })
  })
}
