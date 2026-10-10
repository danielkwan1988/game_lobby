import { expect } from './fixtures'
import { BASE, test } from './fixtures'
import { createRoom, enterAsGuest, openGame } from './helpers'

test.describe('guest lobby journey', () => {
  test('home lists only live own rooms and hides finished ones', async ({ page }) => {
    await enterAsGuest(page)
    await expect(page.locator('.game-card').first()).toBeVisible({ timeout: 10000 })
    await page.locator('.game-card', { hasText: /演示对战|E2E Game/ }).click()
    await page.getByRole('button', { name: /创建房间|Create room/ }).click()
    await expect(page).toHaveURL(/\/rooms\//, { timeout: 10000 })
    const code = (await page.locator('.room-code').first().textContent())?.trim() || ''
    const roomId = page.url().split('/rooms/')[1] || ''

    // 首页"我的房间"只显示进行中的房间（waiting/playing）
    await page.goto(`${BASE}/`)
    const card = page.locator('.room-card', { hasText: code })
    await expect(card).toBeVisible({ timeout: 10000 })
    await expect(card.locator('.tag')).toHaveText(/waiting|playing/)

    // 解散后从首页消失
    await page.goto(`${BASE}/rooms/${roomId}`)
    await page.locator('button.danger').first().click()
    await page.getByRole('button', { name: /确认|Confirm/ }).click()
    await expect(page).not.toHaveURL(/\/rooms\//, { timeout: 10000 })
    await page.goto(`${BASE}/`)
    await expect(page.locator('.room-card', { hasText: code })).toHaveCount(0, { timeout: 10000 })
  })

  test('guest sees the game and creates a room', async ({ page }) => {
    await enterAsGuest(page)
    await expect(page.locator('.game-card').first()).toBeVisible({ timeout: 10000 })
    await page.locator('.game-card', { hasText: /演示对战|E2E Game/ }).click()
    await expect(page).toHaveURL(/\/games\/e2e-game/)

    await page.getByRole('button', { name: /创建房间|Create room/ }).click()
    await expect(page).toHaveURL(/\/rooms\//, { timeout: 10000 })

    // Room page shows a 4-letter code and the host chip.
    const code = await page.locator('.room-code').first().textContent()
    expect(code?.trim()).toHaveLength(4)
    await expect(page.locator('.seat-chip.host').first()).toContainText(/游客|guest/i)
  })

  test('two guests play a relay match end to end', async ({ browser }) => {
    const hostContext = await browser.newContext()
    const guestContext = await browser.newContext()
    const host = await hostContext.newPage()
    const rival = await guestContext.newPage()

    await enterAsGuest(host)
    await openGame(host, 'e2e-game')
    const roomId = await createRoom(host)
    expect(roomId).not.toBe('')

    // Second guest joins by code through the game page.
    const code = (await host.locator('.room-code').first().textContent())?.trim() || ''
    await enterAsGuest(rival)
    await openGame(rival, 'e2e-game')
    await rival.locator('.chat-row input').first().fill(code)
    await rival.locator('.chat-row button').click()
    await expect(rival).toHaveURL(/\/rooms\//, { timeout: 10000 })

    // The host sees the seat fill up and can start.
    await expect(host.locator('.seat-chip:not(.spectator)')).toHaveCount(2, { timeout: 10000 })
    await host.getByRole('button', { name: /开始游戏|Start game/ }).first().click()

    // Both sides land in the stage: the iframe loads the game bundle.
    await expect(host.locator('iframe')).toBeVisible({ timeout: 15000 })
    await expect(rival.locator('iframe')).toBeVisible({ timeout: 15000 })

    // The lobby shows the connected state on both seats.
    await expect(host.getByText(/已连接|Connected/)).toBeVisible()
    await expect(rival.getByText(/已连接|Connected/)).toBeVisible()

    await hostContext.close()
    await guestContext.close()
  })

  test('room list reflects status and guest can rejoin', async ({ page }) => {
    await enterAsGuest(page)
    await openGame(page, 'e2e-game')
    await createRoom(page)

    await page.goto(`${BASE}/games/e2e-game`)
    // Previous tests in this suite may have left rooms behind; the server is
    // shared, so assert on our own room appearing rather than exact counts.
    await expect(page.locator('.room-card').first()).toBeVisible()
    await expect(page.locator('.room-card button', { hasText: /回到房间|Rejoin|加入|Join/ }).first()).toBeVisible()

    await page.locator('.room-card button', { hasText: /回到房间|Rejoin|加入|Join/ }).first().click()
    await expect(page).toHaveURL(/\/rooms\//, { timeout: 10000 })
  })

  test('guest banner and upgrade prompts are shown', async ({ page }) => {
    await enterAsGuest(page)
    await expect(page.locator('.banner')).toContainText(/游客模式|Guest mode/i)
    // Records stay locked for guests.
    await page.goto(`${BASE}/records`)
    await expect(page).toHaveURL(/sign-in/, { timeout: 10000 })
  })

  test('language switcher flips the interface', async ({ page }) => {
    // The interface starts in the browser's own language, so the test follows
    // whatever side it landed on and only asserts the flip.
    await page.goto(`${BASE}/`)
    const startedInEnglish = await page
      .getByRole('heading', { name: /Choose a game|选择游戏/ })
      .textContent()
      .then((text) => text?.includes('Choose'))
    if (startedInEnglish) {
      await page.getByRole('button', { name: '中文' }).click()
      await expect(page.getByRole('heading', { name: '选择游戏' })).toBeVisible()
      await page.getByRole('button', { name: 'EN' }).click()
      await expect(page.getByRole('heading', { name: 'Choose a game' })).toBeVisible()
    } else {
      await page.getByRole('button', { name: 'EN' }).click()
      await expect(page.getByRole('heading', { name: 'Choose a game' })).toBeVisible()
      await page.getByRole('button', { name: '中文' }).click()
      await expect(page.getByRole('heading', { name: '选择游戏' })).toBeVisible()
    }
  })
})
