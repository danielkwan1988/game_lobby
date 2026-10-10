import { test, expect, BASE, socialUsers } from './fixtures'
import { webkit, type Browser, type Page } from '@playwright/test'

async function session(browser: Browser, token: string) {
  const context = await browser.newContext()
  await context.addInitScript(token => { localStorage.setItem('lobby-token-v1', token); localStorage.setItem('lobby-locale-v1', 'zh') }, token)
  return { context, page: await context.newPage() }
}
async function api(path: string, token: string, body?: unknown, method = 'POST') {
  const response = await fetch(BASE + path, { method, headers: { Authorization: `Bearer ${token}`, 'Content-Type': 'application/json' }, body: body === undefined ? undefined : JSON.stringify(body) })
  const value = await response.json()
  expect(response.ok, JSON.stringify(value)).toBe(true)
  return value
}

test('avatars, actionable requests, private remarks, messaging, multi-friend invitations and removal', async ({ browser }) => {
  const [a, b, c] = socialUsers()
  const alice = await session(browser, a.token), bob = await session(browser, b.token), carol = await session(browser, c.token)
  const failures: string[] = []
  for (const { page } of [alice, bob, carol]) page.on('pageerror', e => failures.push(e.message))
  try {
    await alice.page.goto(BASE + '/mine')
    await alice.page.locator('[data-avatar-id="fox"]').click()
    await alice.page.getByRole('button', { name: '保存', exact: true }).first().click()
    await expect.poll(async () => (await api('/api/auth/me', a.token, undefined, 'GET')).avatar).toBe('/avatars/fox.png')
    await alice.page.reload()
    await expect(alice.page.locator('[data-avatar-id="fox"]')).toHaveAttribute('aria-pressed', 'true')
    await expect(alice.page.locator('.avatar-picker img').first()).toHaveJSProperty('naturalWidth', 192)
    await alice.page.goto(BASE + '/friends')
    await alice.page.getByRole('textbox').fill(b.username)
    await alice.page.locator('form').getByRole('button', { name: '搜索', exact: true }).click()
    await alice.page.locator('.social-row').filter({ hasText: b.username }).getByRole('button', { name: '添加好友' }).click()
    await bob.page.goto(BASE + '/messages')
    await bob.page.getByRole('button', { name: '同意', exact: true }).click()
    await expect(bob.page.locator('[data-message-type="friend_request"]')).toContainText('已同意')
    await api(`/api/friends/${c.id}`, a.token)
    await carol.page.goto(BASE + '/messages')
    await carol.page.getByRole('button', { name: '拒绝', exact: true }).click()
    await expect(carol.page.locator('[data-message-type="friend_request"]')).toContainText('已拒绝')
    await api(`/api/friends/${c.id}`, a.token)
    await carol.page.getByRole('button', { name: '刷新', exact: true }).click()
    await carol.page.getByRole('button', { name: '同意', exact: true }).click()
    await alice.page.getByRole('button', { name: '刷新', exact: true }).click()
    await alice.page.locator('article').filter({ hasText: b.username }).getByRole('button', { name: /发消息/ }).click()
    await alice.page.getByLabel('好友备注', { exact: true }).fill('桌游搭档')
    await alice.page.getByRole('button', { name: '保存', exact: true }).click()
    await alice.page.getByLabel('发消息', { exact: true }).fill('今晚来一局？')
    await alice.page.getByRole('button', { name: '发送', exact: true }).click()
    await alice.page.getByRole('button', { name: '关闭', exact: true }).click()
    await expect(alice.page.locator('article').filter({ hasText: b.username })).toContainText('桌游搭档')
    const reverse = await api('/api/friends', b.token, undefined, 'GET')
    expect(reverse.friends.find((f: { id: number }) => f.id === a.id).remark).toBe('')
    await bob.page.getByRole('button', { name: '刷新', exact: true }).click()
    await bob.page.locator('[data-message-type="friend_message"]').filter({ hasText: '今晚来一局？' }).getByRole('button', { name: '回复好友' }).click()
    await bob.page.getByLabel('发消息', { exact: true }).fill('好，邀请我吧')
    await bob.page.getByRole('button', { name: '发送', exact: true }).click()
    const room = await api('/api/rooms', a.token, { gameId: 'e2e-game', mode: 'party', password: 'invited-only' })
    await alice.page.goto(BASE + '/rooms/' + room.id)
    await alice.page.getByRole('button', { name: '邀请好友', exact: true }).click()
    await alice.page.getByRole('checkbox', { name: '桌游搭档', exact: true }).check()
    await alice.page.getByRole('checkbox', { name: 'Charlie', exact: true }).check()
    await alice.page.locator('.invite-dialog').getByRole('button', { name: /邀请好友 · 2/ }).click()
    for (const p of [bob.page, carol.page]) {
      await p.getByRole('button', { name: '刷新', exact: true }).click()
      await p.locator('[data-message-type="room_invitation"]').getByRole('button', { name: '加入游戏' }).click()
      await expect(p).toHaveURL(BASE + '/rooms/' + room.id)
    }
    await expect.poll(async () => (await api('/api/rooms/' + room.id, a.token, undefined, 'GET')).currentPlayers).toBe(3)
    await expect(alice.page.locator('.seat-chip img').first()).toHaveAttribute('src', '/avatars/fox.png')
    await alice.page.goto(BASE + '/friends')
    await alice.page.locator('article').filter({ hasText: b.username }).getByRole('button', { name: '删除好友' }).click()
    await alice.page.getByRole('button', { name: '确定', exact: true }).click()
    await expect(alice.page.locator('article').filter({ hasText: b.username })).toHaveCount(0)
    await bob.page.goto(BASE + '/messages')
    await bob.page.getByLabel('消息类型').selectOption('friend_removed')
    await expect(bob.page.locator('[data-message-type="friend_removed"]')).toContainText('已解除与你的好友关系')
    await expect(bob.page.locator('[data-message-type="friend_message"]')).toHaveCount(0)
    expect(failures).toEqual([])
  } finally { await Promise.all([alice.context.close(), bob.context.close(), carol.context.close()]) }
})

test('WebKit phone tablet and desktop render without overflow with older browser APIs missing', async () => {
  const [user] = socialUsers()
  const browser = await webkit.launch()
  try {
    for (const size of [{ width: 390, height: 844 }, { width: 768, height: 1024 }, { width: 1440, height: 900 }]) {
      const context = await browser.newContext({ viewport: size, isMobile: size.width < 1000, hasTouch: size.width < 1000 })
      await context.addInitScript(token => {
        localStorage.setItem('lobby-token-v1', token); localStorage.setItem('lobby-locale-v1', 'zh')
        Object.defineProperty(Array.prototype, 'at', { value: undefined, configurable: true, writable: true })
        Object.defineProperty(globalThis, 'structuredClone', { value: undefined, configurable: true, writable: true })
        Object.defineProperty(crypto, 'randomUUID', { value: undefined, configurable: true })
      }, user.token)
      const page = await context.newPage(), errors: string[] = []
      page.on('pageerror', e => errors.push(e.message))
      for (const path of ['/', '/mine', '/friends', '/messages']) {
        const response = await page.goto(BASE + path)
        expect(response!.headers()['cache-control']).toBe('no-cache')
        await expect(page.locator('.app-header')).toBeVisible()
        await expect(page.locator('#boot-status')).toHaveCount(0)
        await expect(page.locator('.app-main h1').first()).toBeVisible()
        const bounds = await page.evaluate(() => ({ width: innerWidth, scroll: document.documentElement.scrollWidth }))
        expect(bounds.scroll, `${size.width}px ${path}`).toBeLessThanOrEqual(bounds.width + 1)
      }
      expect(errors).toEqual([])
      await context.close()
    }
  } finally { await browser.close() }
})
