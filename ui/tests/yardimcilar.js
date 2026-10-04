// yardimcilar.js, Playwright testleri arasinda paylasilan kucuk eylemler.
export async function sekmeyiAc(page, sekmeAdi = 'DNS sorgu kuralları') {
  await page.goto('/')
  await page.getByRole('tab', { name: sekmeAdi }).click()
}

export async function kuraliAc(page, ad = 'test kurali') {
  await page.getByRole('button', { name: `${ad} koşullarını göster` }).click()
}
