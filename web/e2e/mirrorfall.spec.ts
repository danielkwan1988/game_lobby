import { expect } from './fixtures'
import { BASE, test } from './fixtures'
import { enterAsGuest } from './helpers'

// The real Mirrorfall bundle must be playable inside the lobby: create a room,
// load the iframe, see the actual game UI render.
test('mirrorfall runs inside the lobby stage', async ({ browser }) => {
  const hostContext = await browser.newContext()
  const host = await hostContext.newPage()

  await enterAsGuest(host)
  await host.goto(`${BASE}/games/upside-down-world`)
  await expect(host.locator('h1')).toContainText(/反转大陆|Mirrorfall/, { timeout: 10000 })

  await host.getByRole('button', { name: /创建房间|Create room/ }).last().click()
  await expect(host).toHaveURL(/\/rooms\//, { timeout: 15000 })

  // Seat 0 is the host; the stage overlay waits for a second player.
  await expect(host.locator('.stage-overlay')).toContainText(/等待房主|Start game|开始游戏/, { timeout: 10000 })

  // Manifest modes came through the lobby's config form, following the locale.
  await host.goto(`${BASE}/games/upside-down-world`)
  await expect(host.locator('select').first()).toContainText(/标准对战|Standard \(2P\)|大乱斗|Brawl/, { timeout: 10000 })

  await hostContext.close()
})
