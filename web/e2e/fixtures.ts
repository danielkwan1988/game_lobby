// The fixture boots the real Go binary end-to-end: embedded SPA + REST + relay
// + SQLite. Nothing is mocked, which is what makes these slow but decisive.
import { test as base, expect, type Page } from '@playwright/test'
import { spawn, execFileSync, type ChildProcess } from 'node:child_process'
import { mkdtempSync, writeFileSync, rmSync, existsSync } from 'node:fs'
import { tmpdir } from 'node:os'
import path from 'node:path'
import { fileURLToPath } from 'node:url'

const PORT = 19100
export const BASE = `http://127.0.0.1:${PORT}`
const here = path.dirname(fileURLToPath(import.meta.url))
const repoRoot = path.resolve(here, '../..')

let server: ChildProcess | null = null
let workDir = ''
let databasePath = ''

async function start(): Promise<void> {
  workDir = mkdtempSync(path.join(tmpdir(), 'lobby-e2e-'))
  databasePath = path.join(workDir, 'lobby.db')

  // A separate process group lets stop() take down the `go run` wrapper AND
  // the compiled server it spawned; otherwise the child survives on the port
  // and the next run talks to a server whose database has been deleted.
  server = spawn('go', ['run', './cmd/server', '-config', 'missing.yaml', '-port', String(PORT)], {
    detached: true,
    cwd: repoRoot,
    env: {
      ...process.env,
      DATABASE_DRIVER: 'sqlite',
      DATABASE_DSN: databasePath,
      SECURITY_JWT_SECRET: 'e2e-jwt-secret',
      SECURITY_SUPER_ADMIN_EMAIL: 'boss@e2e.local',
      SECURITY_SUPER_ADMIN_PASSWORD: 'boss-password-1',
      STORAGE_LOCAL_PATH: path.join(workDir, 'storage'),
    },
    stdio: ['ignore', 'pipe', 'pipe'],
  })
  server.stdout?.on('data', (chunk) => process.stdout.write(`[server] ${chunk}`))
  server.stderr?.on('data', (chunk) => process.stderr.write(`[server!] ${chunk}`))

  const deadline = Date.now() + 60000
  while (Date.now() < deadline) {
    try {
      const response = await fetch(`${BASE}/health`)
      if (response.ok) {
        // Give the server a beat to finish its startup transaction before the
        // seeder opens the same database.
        await new Promise((resolve) => setTimeout(resolve, 800))
        break
      }
    } catch {
      await new Promise((resolve) => setTimeout(resolve, 400))
    }
  }

  seedDemoGame(repoRoot)
}

// A published game must exist before the lobby shows anything. Seeding runs
// against the same SQLite file the server opened, outside the HTTP surface.
function seedDemoGame(repoRoot: string): void {
  const args = ['run', './cmd/e2eseed', '-db', databasePath]
  // Ship the real Mirrorfall bundle when it is present so the browser suite
  // exercises the genuine game instead of a stub.
  const mirrorfall = path.join(here, 'mirrorfall.zip')
  if (existsSync(mirrorfall)) args.push('-package', mirrorfall)
  try {
    const output = execFileSync('go', args, { cwd: repoRoot, encoding: 'utf8', stdio: ['ignore', 'pipe', 'pipe'] })
    if (output) process.stdout.write(`[seed] ${output}`)
  } catch (error) {
    const failure = error as { stdout?: string; stderr?: string; message: string }
    throw new Error(`e2eseed failed: ${failure.stderr || failure.stdout || failure.message}`)
  }
}

async function stop(): Promise<void> {
  if (!server || server.pid === undefined) return
  try {
    process.kill(-server.pid, 'SIGTERM')
  } catch {
    // Already gone.
  }
  await new Promise((resolve) => setTimeout(resolve, 600))
  try {
    process.kill(-server.pid, 'SIGKILL')
  } catch {
    // Already gone.
  }
  server = null
  rmSync(workDir, { recursive: true, force: true })
  // Free the port for the next run before playwright starts a new server.
  await new Promise((resolve) => setTimeout(resolve, 400))
}

const test = base.extend<{ page: Page }>({})

// Playwright runs beforeAll/afterAll per test file, so two spec files would
// start two servers on one port. Guard with module-level state instead.
let started = false
let starting: Promise<void> | null = null
const originalStop = stop

async function ensureStarted(): Promise<void> {
  if (started) return
  if (!starting) {
    starting = (async () => {
      await start()
      started = true
    })()
  }
  await starting
}

test.beforeAll(async () => {
  await ensureStarted()
})

// Only tear down after the whole worker finishes, on the last file.
process.on('exit', () => {
  if (started) void originalStop()
})

export { test, expect }

export function socialUsers(): { id: number; username: string; nickname: string; token: string }[] {
  return JSON.parse(execFileSync('go', ['run', './internal/testsupport/cmd/socialseed', '-db', databasePath, '-secret', 'e2e-jwt-secret'], { cwd: repoRoot, encoding: 'utf8' }))
}

export function avatarAdmin(): { id: number; token: string } {
  return JSON.parse(execFileSync('go', ['run', './internal/testsupport/cmd/socialseed', '-db', databasePath, '-secret', 'e2e-jwt-secret', '-admin-email', 'boss@e2e.local'], { cwd: repoRoot, encoding: 'utf8' }))[0]
}
