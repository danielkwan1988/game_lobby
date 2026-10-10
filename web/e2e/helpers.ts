import type { Page } from '@playwright/test'
import { BASE } from './fixtures'

/**
 * The picture captcha is a security boundary, so the suite never backdoors it.
 * Registration/login flows are covered exhaustively by the Go HTTP tests where
 * the captcha store is directly reachable. In the browser we exercise the
 * guest path plus everything that does not require solving a captcha.
 */

export async function enterAsGuest(page: Page): Promise<void> {
  await page.goto(`${BASE}/sign-in`)
  // Wait for the SPA to finish mounting: clicking a button whose Vue handlers
  // have not hydrated yet silently does nothing.
  await page.getByRole('heading', { name: /登录|Sign in/ }).waitFor({ timeout: 15000 })
  const guest = page.waitForResponse(
    (candidate) => candidate.url().includes('/api/auth/guest'),
    { timeout: 15000 },
  )
  await page.getByRole('button', { name: /以游客身份游玩|Continue as guest/ }).click()
  const response = await guest
  if (!response.ok()) throw new Error(`guest login failed: ${response.status()}`)
  // Vue Router finishes the client-side redirect a tick later.
  await page.waitForURL(`${BASE}/`, { timeout: 15000 })
  await page.waitForTimeout(300)
}

export async function openGame(page: Page, gameId: string): Promise<void> {
  await page.goto(`${BASE}/games/${gameId}`)
  await page.waitForSelector('h1', { timeout: 10000 })
}

export async function createRoom(page: Page): Promise<string> {
  const response = page.waitForResponse(
    (candidate) => candidate.url().endsWith('/api/rooms') && candidate.request().method() === 'POST',
    { timeout: 15000 },
  )
  await page.getByRole('button', { name: /创建房间|Create room/ }).last().click()
  await response
  await page.waitForURL(/\/rooms\//, { timeout: 15000 })
  return page.url().split('/rooms/')[1] || ''
}
