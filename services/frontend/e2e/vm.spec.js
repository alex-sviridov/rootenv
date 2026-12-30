import process from 'node:process'
import { test, expect } from '@playwright/test'

// Needs `make dev VM=1`. The machines are emulated there, so everything is slow.
test.skip(!process.env.VM, 'virtual machines are not enabled')

const terminal = (page) => page.locator('.xterm-rows:visible')
const consoleButton = (page, number) => page.getByRole('button', { name: 'console', exact: true }).nth(number)

async function run(page, command) {
  await page.locator('.xterm:visible').click()
  await page.keyboard.type(`${command}\n`)
}

test('a lab with virtual machines', async ({ page }) => {
  test.setTimeout(15 * 60_000)

  await page.goto('/login')
  await page.getByRole('button', { name: 'Register' }).click()
  await page.getByLabel('Email').fill(`e2e-vm-${Date.now()}@test.local`)
  await page.getByLabel('Password', { exact: true }).fill('password123')
  await page.getByLabel('Confirm password').fill('password123')
  await page.getByRole('button', { name: 'Create account' }).click()
  await expect(page).toHaveURL('/')

  await page.goto('/labs/ex342/nfsdebug11')
  await page.getByRole('button', { name: 'Provision Lab' }).click()
  await expect(consoleButton(page, 1)).toBeVisible({ timeout: 5 * 60_000 })

  await test.step('the prompt appears when the machine is set up', async () => {
    await consoleButton(page, 0).click()
    await expect(terminal(page)).toContainText('[root@server-0 ~]#', { timeout: 5 * 60_000 })
  })

  const openTask = (title) => page.getByRole('button', { name: title }).click()
  const passed = page.locator('.exercise-card.passed')

  await run(page, 'systemctl enable --now nfs-server; rpcinfo -p')
  await expect(passed).toHaveCount(1, { timeout: 60_000 })

  await openTask('Inspect and Fix Exports')
  await run(page, "mkdir -p /srv/nfs; echo '/srv/nfs server-1(rw,sync,no_root_squash)' > /etc/exports; exportfs -ra; exportfs -v")
  await expect(passed).toHaveCount(1, { timeout: 60_000 })

  await openTask('Check Firewall Rules')
  await run(page, 'for s in nfs rpc-bind mountd; do firewall-cmd --permanent --add-service=$s; done; firewall-cmd --reload; firewall-cmd --list-services')
  await expect(passed).toHaveCount(1, { timeout: 60_000 })

  await openTask('Mount and Diagnose from Client')
  await consoleButton(page, 1).click()
  await expect(terminal(page)).toContainText('[root@server-1 ~]#', { timeout: 5 * 60_000 })

  await test.step('a console that is already open gets its tab back', async () => {
    const tabs = page.locator('button[draggable=true]')
    await consoleButton(page, 0).click()
    await expect(terminal(page)).toContainText('[root@server-0 ~]#')
    await consoleButton(page, 1).click()
    await expect(terminal(page)).toContainText('[root@server-1 ~]#')
    await expect(tabs).toHaveCount(2)
    await expect(page.getByRole('button', { name: 'exec', exact: true })).toHaveCount(0)
  })

  await run(page, 'mkdir -p /mnt/nfs; showmount -e server-0; mount -t nfs server-0:/srv/nfs /mnt/nfs; mount | grep nfs')
  await expect(passed).toHaveCount(1, { timeout: 60_000 })

  await page.getByRole('button', { name: 'Decommission' }).click()
  await expect(page.getByRole('button', { name: 'Provision Lab' })).toBeVisible({ timeout: 60_000 })
})
