import { test, expect, BASE, socialUsers, avatarAdmin } from './fixtures'
import type { Browser } from '@playwright/test'

async function session(browser: Browser, token: string) {
  const context = await browser.newContext()
  await context.addInitScript(token => { localStorage.setItem('lobby-token-v1', token); localStorage.setItem('lobby-locale-v1', 'zh') }, token)
  return { context, page: await context.newPage() }
}

test('super admin uploads an image-only public avatar which users and guests can select', async ({ browser, request }) => {
  const admin = avatarAdmin(), [user] = socialUsers()
  const manager = await session(browser, admin.token), player = await session(browser, user.token)
  const errors: string[] = []
  for (const { page } of [manager, player]) page.on('pageerror', e => errors.push(e.message))
  try {
    await player.page.goto(BASE + '/mine')
    await expect(player.page.locator('.avatar-picker [data-avatar-id="cat"]')).toBeVisible()
    expect(await player.page.locator('.avatar-picker > button[data-avatar-id]').evaluateAll(buttons => buttons.every(button => button.textContent?.trim() === ''))).toBe(true)
    await manager.page.goto(BASE + '/admin')
    await manager.page.getByRole('button', { name: '公共头像', exact: true }).click()
    await expect(manager.page.locator('.avatar-catalog [data-avatar-id="cat"]')).toBeVisible()
    const before = await manager.page.locator('.avatar-catalog [data-avatar-id]').count()
    const webp = await manager.page.evaluate(() => {
      const canvas = document.createElement('canvas'); canvas.width = 320; canvas.height = 160
      const ctx = canvas.getContext('2d')!
      ctx.fillStyle = '#93c5fd'; ctx.fillRect(0, 0, 320, 160)
      ctx.fillStyle = '#155e75'; ctx.beginPath(); ctx.arc(160, 80, 60, 0, Math.PI * 2); ctx.fill()
      return canvas.toDataURL('image/webp')
    })
    expect(webp).toMatch(/^data:image\/webp;base64,/)
    const image = { name: 'sample.webp', mimeType: 'image/webp', buffer: Buffer.from(webp.split(',')[1], 'base64') }
    const forbidden = await request.post(BASE + '/api/admin/avatars', { headers: { Authorization: `Bearer ${user.token}` }, multipart: { avatar: image } })
    expect(forbidden.status()).toBe(403)
    await manager.page.getByLabel('选择图片', { exact: true }).setInputFiles(image)
    const uploaded = manager.page.waitForResponse(response => response.url().endsWith('/api/admin/avatars') && response.request().method() === 'POST')
    await manager.page.getByRole('button', { name: '上传头像', exact: true }).click()
    const response = await uploaded
    expect(response.status()).toBe(201)
    const { avatar } = await response.json()
    await expect(manager.page.locator(`.avatar-catalog [data-avatar-id="${avatar.id}"] img`)).toHaveJSProperty('naturalWidth', 192)
    await expect(manager.page.locator('.avatar-catalog [data-avatar-id]')).toHaveCount(before + 1)
    const publicImage = await request.get(BASE + avatar.url)
    expect(publicImage.status()).toBe(200)
    expect(publicImage.headers()['content-type']).toBe('image/png')
    await player.page.getByRole('button', { name: '刷新头像', exact: true }).click()
    const choice = player.page.locator(`.avatar-picker [data-avatar-id="${avatar.id}"]`)
    await choice.click()
    await player.page.getByRole('button', { name: '保存', exact: true }).first().click()
    await expect.poll(async () => {
      const me = await request.get(BASE + '/api/auth/me', { headers: { Authorization: `Bearer ${user.token}` } })
      return (await me.json()).avatar
    }).toBe(avatar.url)
    await player.page.reload()
    await expect(player.page.locator(`.avatar-picker [data-avatar-id="${avatar.id}"]`)).toHaveAttribute('aria-pressed', 'true')
    const guestResponse = await request.post(BASE + '/api/auth/guest', { data: { nickname: 'Avatar Guest' } })
    const guest = await guestResponse.json()
    const guestUpdate = await request.put(BASE + '/api/auth/profile', { headers: { Authorization: `Bearer ${guest.token}` }, data: { avatarUrl: avatar.url } })
    expect(guestUpdate.ok()).toBe(true)
    expect((await guestUpdate.json()).avatar).toBe(avatar.url)
    const legacy = await (await request.get(BASE + '/avatars/catalog.json')).json()
    expect(legacy.some((entry: { id: string }) => entry.id === avatar.id)).toBe(true)
    expect(legacy.every((entry: object) => !('name' in entry) && !('nameEn' in entry))).toBe(true)
    await manager.page.reload()
    await manager.page.getByRole('button', { name: '公共头像', exact: true }).click()
    await expect(manager.page.locator(`.avatar-catalog [data-avatar-id="${avatar.id}"] img`)).toBeVisible()
    await manager.page.setViewportSize({ width: 390, height: 844 })
    expect(await manager.page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1)).toBe(true)
    expect(errors).toEqual([])
  } finally {
    await Promise.all([manager.context.close(), player.context.close()])
  }
})

test('admin chooses a crop and deletes uploaded and built-in avatars', async ({ browser, request }) => {
  const admin = avatarAdmin(), [user] = socialUsers()
  const manager = await session(browser, admin.token)
  try {
    await manager.page.goto(BASE + '/admin')
    await manager.page.getByRole('button', { name: '公共头像', exact: true }).click()
    const original = await manager.page.evaluate(() => {
      const c = document.createElement('canvas'); c.width = 300; c.height = 100
      const ctx = c.getContext('2d')!
      for (const [i, color] of ['#ff0000', '#00ff00', '#0000ff'].entries()) { ctx.fillStyle = color; ctx.fillRect(i * 100, 0, 100, 100) }
      return c.toDataURL('image/png').split(',')[1]
    })
    await manager.page.getByLabel('选择图片', { exact: true }).setInputFiles({ name: 'crop.png', mimeType: 'image/png', buffer: Buffer.from(original, 'base64') })
    await expect(manager.page.locator('.crop-frame')).toBeVisible()
    await expect.poll(() => manager.page.locator('.crop-preview').evaluate((c: HTMLCanvasElement) => Array.from(c.getContext('2d')!.getImageData(96,96,1,1).data))).toEqual([0,255,0,255])
    const area = manager.page.locator('.crop-area'), box = await area.boundingBox()
    await area.click({ position: { x: box!.width / 6, y: box!.height / 2 } })
    await expect.poll(() => manager.page.locator('.crop-preview').evaluate((c: HTMLCanvasElement) => Array.from(c.getContext('2d')!.getImageData(96,96,1,1).data))).toEqual([255,0,0,255])
    await manager.page.getByLabel('裁剪缩放', { exact: true }).focus()
    await manager.page.getByLabel('裁剪缩放', { exact: true }).press('End')
    await expect(manager.page.getByLabel('裁剪缩放', { exact: true })).toHaveValue('8')
    const upload = manager.page.waitForResponse(r => r.url().endsWith('/api/admin/avatars') && r.request().method() === 'POST')
    await manager.page.getByRole('button', { name: '上传头像', exact: true }).click()
    const response = await upload
    expect(response.status()).toBe(201)
    const { avatar } = await response.json()
    const pixel = await manager.page.evaluate(async url => {
      const img = new Image(); img.src = url; await img.decode()
      const c = document.createElement('canvas'); c.width = c.height = 192
      const ctx = c.getContext('2d')!; ctx.drawImage(img,0,0)
      return Array.from(ctx.getImageData(96,96,1,1).data)
    }, avatar.url)
    expect(pixel).toEqual([255,0,0,255])
    for (const entry of [avatar, { id: 'cat', url: '/avatars/cat.png' }]) {
      const selected = await request.put(BASE + '/api/auth/profile', { headers: { Authorization: `Bearer ${user.token}` }, data: { avatarUrl: entry.url } })
      expect(selected.ok()).toBe(true)
      await manager.page.locator(`.avatar-catalog [data-avatar-id="${entry.id}"]`).getByRole('button').click()
      await manager.page.getByRole('button', { name: '确定', exact: true }).click()
      await expect(manager.page.locator(`.avatar-catalog [data-avatar-id="${entry.id}"]`)).toHaveCount(0)
      const me = await request.get(BASE + '/api/auth/me', { headers: { Authorization: `Bearer ${user.token}` } })
      expect((await me.json()).avatar).toBe('/avatars/default.png')
      const stale = await request.put(BASE + '/api/auth/profile', { headers: { Authorization: `Bearer ${user.token}` }, data: { avatarUrl: entry.url } })
      expect(stale.status()).toBe(409)
      const old = await request.get(BASE + entry.url), fallback = await request.get(BASE + '/avatars/default.png')
      expect(old.ok()).toBe(true)
      expect(await old.body()).toEqual(await fallback.body())
    }
    await manager.page.reload()
    await manager.page.getByRole('button', { name: '公共头像', exact: true }).click()
    await expect(manager.page.locator('.avatar-catalog [data-avatar-id="dog"]')).toBeVisible()
    await expect(manager.page.locator('.avatar-catalog [data-avatar-id="cat"]')).toHaveCount(0)
  } finally { await manager.context.close() }
})
