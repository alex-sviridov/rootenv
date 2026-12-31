import { test, expect } from '@playwright/test'

const PASSWORD = 'password123'
const LAB = '/labs/deeplinux/deepssh'

const provision = (page) => page.getByRole('button', { name: 'Provision Lab' })
const decommission = (page) => page.getByRole('button', { name: 'Decommission' })
const terminal = (page) => page.locator('.xterm-rows')
const activeLab = (page) => page.getByRole('banner').getByRole('link', { name: 'SSH' })
const newEmail = () => `e2e-${Date.now()}-${Math.floor(Math.random() * 1e6)}@test.local`

async function register(page, email) {
  await page.goto('/login')
  await page.getByRole('button', { name: 'Register' }).click()
  await page.getByLabel('Email').fill(email)
  await page.getByLabel('Password', { exact: true }).fill(PASSWORD)
  await page.getByLabel('Confirm password').fill(PASSWORD)
  await page.getByRole('button', { name: 'Create account' }).click()
  await expect(page).toHaveURL('/')
}

async function startLab(page) {
  await provision(page).click()
  await expect(page.getByText('Running')).toBeVisible({ timeout: 60_000 })
}

async function openTerminal(page) {
  await page.getByRole('button', { name: 'exec', exact: true }).first().click()
  await expect(terminal(page)).toContainText('#')
  await page.locator('.xterm').click()
}

let pageErrors
test.beforeEach(({ page }) => {
  pageErrors = []
  page.on('pageerror', (error) => pageErrors.push(error.message))
})
test.afterEach(() => expect(pageErrors).toEqual([]))

test('a lab from start to finish', async ({ page }) => {
  await register(page, newEmail())
  await page.getByRole('link', { name: 'Deep Linux' }).click()
  await page.locator(`a[href="${LAB}"]`).click()
  // The page must recover when updates cannot be received at first.
  await page.route('**/api/realtime', (route) => route.abort(), { times: 1 })
  await startLab(page)

  // The panels scroll, the page does not: the terminal and the header stay in view.
  expect(await page.evaluate(() => document.documentElement.scrollHeight - window.innerHeight)).toBe(0)

  const exercise = page.locator('.exercise-card.passed')
  await expect(exercise).toHaveCount(0)
  await openTerminal(page)
  await page.keyboard.type('ssh -o StrictHostKeyChecking=accept-new root@bastion hostname; ssh root@bastion echo OK\n')
  await expect(exercise).toHaveCount(1)

  await test.step('leave the lab and come back through the menu', async () => {
    await page.getByRole('link', { name: 'Rootenv' }).click()
    await expect(page).toHaveURL('/')
    await page.getByRole('button', { name: 'Account menu' }).click()
    await activeLab(page).click()
    await expect(page).toHaveURL(LAB)
    await expect(exercise).toHaveCount(1)
  })

  await decommission(page).click()
  await expect(provision(page)).toBeVisible({ timeout: 30_000 })

  await test.step('a finished attempt cannot be started again', async () => {
    const headers = {
      Authorization: await page.evaluate(() => JSON.parse(localStorage.getItem('pocketbase_auth')).token),
    }
    const attempts = '/api/collections/attempts/records'
    // k3s refuses some connections for a moment while the pods of a lab come and go.
    await expect(async () => {
      const { items } = await (await page.request.get(attempts, { headers })).json()
      expect(items).toHaveLength(1)
      const response = await page.request.patch(`${attempts}/${items[0].id}`, {
        headers, data: { desired_state: 'provisioned' },
      })
      expect(response.status()).toBe(403)
    }).toPass({ timeout: 10_000 })
  })
})

test('an exercise that checks the server', async ({ page }) => {
  await register(page, newEmail())
  await page.goto('/labs/ex200/rhcsa1')
  await startLab(page)
  await page.getByRole('button', { name: 'Change File Ownership' }).click()
  const exercise = page.locator('.exercise-card.passed')
  await openTerminal(page)

  await page.keyboard.type('echo chown bob:wheel /tmp/labfile; touch /tmp/labfile\n')
  await expect(terminal(page)).toContainText('chown bob:wheel /tmp/labfile')
  await page.waitForTimeout(7000)
  await expect(exercise).toHaveCount(0)

  await page.keyboard.type('chown bob:wheel /tmp/labfile\n')
  await expect(exercise).toHaveCount(1)
  await decommission(page).click()
  await expect(provision(page)).toBeVisible({ timeout: 30_000 })
})

test('the final check of a lab', async ({ page, context }) => {
  await register(page, newEmail())
  await page.goto('/labs/ex200/rhcsa1')
  const finalCheck = page.getByRole('button', { name: /^Final check/ })
  await finalCheck.click()
  await expect(page.getByRole('button', { name: 'Finish and check' })).toBeDisabled()
  await startLab(page)
  await openTerminal(page)
  await page.keyboard.type('touch /tmp/labfile; chown bob:wheel /tmp/labfile; chmod 750 /tmp/labfile; mkdir -m 1775 /tmp/shared; echo do""ne\n')
  await expect(terminal(page)).toContainText('done')

  const otherWindow = await context.newPage()
  await otherWindow.goto('/labs/ex200/rhcsa1')
  await openTerminal(otherWindow)

  await page.getByRole('button', { name: 'Finish and check' }).click()
  await expect(page.getByText('/tmp/umasktest has mode 640')).toHaveCount(0)
  await page.getByRole('button', { name: 'Yes, finish' }).click()

  for (const window of [page, otherWindow]) {
    await expect(window.getByText('The lab is finished, its terminals are closed.')).toBeVisible()
    await expect(window.getByRole('button', { name: 'exec', exact: true })).toHaveCount(0)
  }
  const showsResult = async () => {
    await expect(page.getByText('2 of 3 passed')).toBeVisible({ timeout: 30_000 })
    await expect(page.getByRole('listitem').filter({ hasText: '/tmp/umasktest' })).toContainText('Failed')
  }
  await showsResult()

  await test.step('the result stays after the lab', async () => {
    await decommission(page).click()
    await expect(provision(page)).toBeVisible({ timeout: 30_000 })
    await page.reload()
    await finalCheck.click()
    await showsResult()
  })
})

test('signing out leaves nothing behind', async ({ page, context }) => {
  const email = newEmail()
  await register(page, email)
  await page.goto(LAB)
  await startLab(page)
  await openTerminal(page)

  await page.getByRole('button', { name: 'Account menu' }).click()
  await page.getByRole('button', { name: 'Sign out' }).click()
  await expect(page).toHaveURL('/login')
  expect((await context.cookies()).filter((cookie) => cookie.name === 'pb_auth')).toEqual([])

  await register(page, newEmail())
  await page.getByRole('button', { name: 'Account menu' }).click()
  await expect(page.getByRole('button', { name: 'Sign out' })).toBeVisible()
  await expect(activeLab(page)).toBeHidden()
  await page.getByRole('button', { name: 'Sign out' }).click()
  await expect(page).toHaveURL('/login')

  await test.step('the first user finds the running lab after signing in', async () => {
    await page.getByLabel('Email').fill(email)
    await page.getByLabel('Password').fill(PASSWORD)
    await page.locator('form').getByRole('button', { name: 'Sign in' }).click()
    await page.getByRole('button', { name: 'Account menu' }).click()
    await activeLab(page).click()
    await decommission(page).click()
    await expect(provision(page)).toBeVisible({ timeout: 30_000 })
  })
})

test('an expired session does not get in the way', async ({ page }) => {
  const email = newEmail()
  await register(page, email)
  await page.evaluate(() => {
    const session = JSON.parse(localStorage.getItem('pocketbase_auth'))
    session.token = `x.${btoa(JSON.stringify({ exp: 1 }))}.x`
    localStorage.setItem('pocketbase_auth', JSON.stringify(session))
  })

  await page.goto('/')
  await expect(page.getByRole('link', { name: 'Deep Linux' })).toBeVisible()
  await page.goto('/login')
  await page.getByLabel('Email').fill(email)
  await page.getByLabel('Password').fill(PASSWORD)
  await page.locator('form').getByRole('button', { name: 'Sign in' }).click()
  await expect(page.getByRole('button', { name: 'Account menu' })).toBeVisible()
})

test('the width of the console is kept', async ({ page }) => {
  await register(page, newEmail())
  await page.goto(LAB)
  const divider = page.getByRole('separator')
  const start = await divider.boundingBox()

  await page.mouse.move(start.x + 2, 300)
  await page.mouse.down()
  await page.mouse.move(start.x - 150, 300)
  await page.mouse.up()
  const moved = await divider.boundingBox()
  expect(moved.x).toBeLessThan(start.x - 100)

  await page.reload()
  await expect.poll(async () => (await divider.boundingBox())?.x).toBeCloseTo(moved.x, -1)
})
