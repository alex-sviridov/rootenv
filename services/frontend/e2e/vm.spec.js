import { execFileSync } from 'node:child_process'
import process from 'node:process'
import { test, expect } from '@playwright/test'

// Needs `make dev VM=1`. The machines are emulated there, so everything is slow.
test.skip(!process.env.VM, 'virtual machines are not enabled')

const terminal = (page) => page.locator('.xterm-rows:visible')
const consoleButton = (page, number) => page.getByRole('button', { name: 'tty', exact: true }).nth(number)
const sshButton = (page) => page.getByRole('button', { name: 'ssh', exact: true })

async function run(page, command) {
  await page.locator('.xterm:visible').click()
  await page.keyboard.type(`${command}\n`)
}

async function startLab(page, path) {
  await page.goto('/login')
  await page.getByRole('button', { name: 'Register' }).click()
  await page.getByLabel('Email').fill(`e2e-vm-${Date.now()}@test.local`)
  await page.getByLabel('Password', { exact: true }).fill('password123')
  await page.getByLabel('Confirm password').fill('password123')
  await page.getByRole('button', { name: 'Create account' }).click()
  await expect(page).toHaveURL('/')

  await page.goto(path)
  await page.getByRole('button', { name: 'Provision Lab' }).click()
}

// Also after a failure: the machines need too much memory to leave them behind.
test.afterEach(async ({ page }) => {
  await page.getByRole('button', { name: 'Decommission' }).click()
  await expect(page.getByRole('button', { name: 'Provision Lab' })).toBeVisible({ timeout: 60_000 })
})

test('a lab with two virtual machines', async ({ page, request }) => {
  test.setTimeout(15 * 60_000)
  await saveLab(request, twoMachinesLab)
  await startLab(page, '/labs/ex342/e2etwo')
  await expect(consoleButton(page, 1)).toBeVisible({ timeout: 5 * 60_000 })
  const passed = page.locator('.exercise-card.passed')

  await test.step('the prompt appears when the machine is set up', async () => {
    await consoleButton(page, 0).click()
    await expect(terminal(page)).toContainText('[root@server-0 ~]#', { timeout: 5 * 60_000 })
  })
  await run(page, "mkdir -p /srv/nfs; echo '/srv/nfs server-1(rw,sync,no_root_squash)' > /etc/exports; systemctl enable --now nfs-server")
  await expect(passed).toHaveCount(1, { timeout: 60_000 })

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

  await run(page, 'mkdir -p /mnt/nfs; mount -t nfs server-0:/srv/nfs /mnt/nfs')
  await expect(passed).toHaveCount(2, { timeout: 60_000 })
})

test('a lab about a service that does not start', async ({ page }) => {
  test.setTimeout(15 * 60_000)
  await startLab(page, '/labs/ex342/libfail')
  await consoleButton(page, 0).click({ timeout: 5 * 60_000 })
  await expect(terminal(page)).toContainText('[root@server-0 ~]#', { timeout: 5 * 60_000 })

  const openTask = (title) => page.getByRole('button', { name: title }).click()
  const passed = page.locator('.exercise-card.passed')

  await run(page, 'systemctl start greeter; sleep 2; journalctl --no-pager -u greeter -n 5')
  await expect(passed).toHaveCount(1, { timeout: 60_000 })
  await run(page, 'ldd /usr/local/bin/greeter')
  await expect(passed).toHaveCount(2, { timeout: 60_000 })

  await openTask('Show the Linker Where to Look')
  await run(page, 'echo /usr/local/lib > /etc/ld.so.conf.d/vendor.conf; ldconfig')
  await expect(passed).toHaveCount(1, { timeout: 60_000 })

  await openTask('Correct the Unit With a Drop-In')
  await run(page, 'systemctl restart greeter; sleep 2; journalctl --no-pager -u greeter -n 5')
  await expect(passed).toHaveCount(1, { timeout: 60_000 })
  await run(page, "mkdir /etc/systemd/system/greeter.service.d; printf '[Service]\\nExecStart=\\nExecStart=/usr/local/bin/greeter --config /etc/greeter/greeter.conf\\n' > /etc/systemd/system/greeter.service.d/fix.conf")
  await run(page, 'systemctl daemon-reload; systemctl restart greeter')
  await expect(passed).toHaveCount(2, { timeout: 60_000 })
})

test('a lab about a machine in emergency mode', async ({ page }) => {
  test.setTimeout(20 * 60_000)
  await startLab(page, '/labs/ex342/bootfail')
  await consoleButton(page, 0).click({ timeout: 5 * 60_000 })
  await expect(terminal(page)).toContainText('[root@server-0 ~]#', { timeout: 5 * 60_000 })

  const openTask = (title) => page.getByRole('button', { name: title }).click()
  const passed = page.locator('.exercise-card.passed')

  await run(page, 'reboot')
  await expect(terminal(page)).toContainText('press Control-D to continue', { timeout: 10 * 60_000 })
  await run(page, 'redhat')
  await expect(passed).toHaveCount(1, { timeout: 60_000 })

  await openTask('Find the Reason')
  await run(page, 'journalctl -b -p warning --no-pager | tail -n 15')
  await expect(passed).toHaveCount(1, { timeout: 60_000 })

  await openTask('Correct /etc/fstab')
  await run(page, 'sed -i "s|^UUID=[^ ]* /data ext4|UUID=$(blkid -s UUID -o value /dev/vdb) /data xfs|" /etc/fstab')
  await run(page, 'systemctl daemon-reload; mount -a; systemctl default')
  await expect(passed).toHaveCount(2, { timeout: 5 * 60_000 })
})

test('a lab about logical volumes on extra disks', async ({ page }) => {
  test.setTimeout(20 * 60_000)
  await startLab(page, '/labs/ex200/lvm1')
  await sshButton(page).click({ timeout: 5 * 60_000 })
  await expect(terminal(page)).toContainText('[root@server-0 ~]#', { timeout: 10 * 60_000 })

  const openTask = (title) => page.getByRole('button', { name: title }).click()
  const passed = page.locator('.exercise-card.passed')

  await run(page, 'lsblk -dn -o NAME,SIZE,SERIAL')
  await expect(terminal(page)).toContainText(/vdb\s+2G extra-1\s*vdc\s+2G extra-2/)
  await expect(passed).toHaveCount(0)
  await run(page, 'pvcreate /dev/vdb')
  await expect(passed).toHaveCount(1, { timeout: 60_000 })

  await openTask('Create a Volume Group and a Logical Volume')
  await run(page, 'vgcreate vg_data /dev/vdb; lvcreate -n lv_web -L 1G vg_data')
  await expect(passed).toHaveCount(2, { timeout: 60_000 })

  await openTask('Mount It at Boot')
  await run(page, 'mkfs.xfs /dev/vg_data/lv_web; mkdir /srv/web')
  await run(page, 'echo "UUID=$(blkid -s UUID -o value /dev/vg_data/lv_web) /srv/web xfs defaults 0 0" >> /etc/fstab')
  await run(page, 'systemctl daemon-reload; mount -a')
  await expect(passed).toHaveCount(2, { timeout: 60_000 })

  await openTask('Grow the Volume')
  await run(page, 'pvcreate /dev/vdc; vgextend vg_data /dev/vdc; lvextend -r -L 3G vg_data/lv_web')
  await expect(passed).toHaveCount(2, { timeout: 60_000 })

  await openTask('Survive a Reboot')
  await expect(passed).toHaveCount(0)
  await run(page, 'reboot')
  await expect(passed).toHaveCount(1, { timeout: 10 * 60_000 })

  await openTask('Final check')
  await page.getByRole('button', { name: 'Finish and check' }).click()
  await page.getByRole('button', { name: 'Yes, finish' }).click()
  await expect(page.getByText('The lab is finished, its terminals are closed.')).toBeVisible()
  await expect(page.getByText('3 of 3 passed')).toBeVisible({ timeout: 3 * 60_000 })
})

test('a machine over SSH', async ({ page }) => {
  test.setTimeout(20 * 60_000)
  await startLab(page, '/labs/ex342/libfail')

  await test.step('waits for the machine and does not run what was typed meanwhile', async () => {
    await sshButton(page).click({ timeout: 5 * 60_000 })
    await expect(terminal(page)).toContainText('Waiting for the machine', { timeout: 60_000 })
    await run(page, 'touch /root/typed-too-early')
    await expect(terminal(page)).toContainText('[root@server-0 ~]#', { timeout: 10 * 60_000 })
    await run(page, 'clear; ls /root/typed-too-early; echo TERM=$TERM')
    await expect(terminal(page)).toContainText('No such file')
    await expect(terminal(page)).toContainText('TERM=xterm-256color')
  })

  // stty prints "rows columns"
  const size = async () => {
    await run(page, 'clear; echo size=$(stty size | tr " " x).')
    await expect(terminal(page)).toContainText(/size=\d+x\d+\./)
    const [, rows, columns] = (await terminal(page).textContent()).match(/size=(\d+)x(\d+)\./)
    return { rows: Number(rows), columns: Number(columns) }
  }

  await test.step('the terminal has the size of the panel', async () => {
    const before = await size()
    expect(before.rows).toBe(await terminal(page).locator('> div').count())
    await page.setViewportSize({ width: 1700, height: 1000 })
    await expect.poll(async () => (await size()).columns).toBeGreaterThan(before.columns)
  })

  await test.step('a second tab is a second shell', async () => {
    await sshButton(page).click()
    await expect(terminal(page)).toContainText('[root@server-0 ~]#', { timeout: 60_000 })
    await expect(page.locator('button[draggable=true]')).toHaveCount(2)
  })

  await test.step('comes back after a reboot', async () => {
    await run(page, 'reboot')
    await expect(terminal(page)).toContainText('Waiting for the machine', { timeout: 2 * 60_000 })
    await run(page, '') // dropped
    await expect(terminal(page)).toContainText(/Waiting for the machine[^]*\[root@server-0 ~\]#/, { timeout: 10 * 60_000 })
    await run(page, 'clear; uptime -p')
    await expect(terminal(page)).toContainText('up ')
  })

  await test.step('exit ends the session', async () => {
    await run(page, 'exit')
    await expect(terminal(page)).toContainText('Disconnected (code 1000)')
  })
})

// The only lab with two machines is made for this test.
const twoMachinesLab = {
  id: 'ex342_e2etwo',
  title: 'Two machines',
  type: 'lab',
  parent: 'ex342',
  slug: 'e2etwo',
  content: [{
    title: 'Task',
    content: '```exercise\nid: 1.1\ndescription: Export /srv/nfs\n```\n\n```exercise\nid: 1.2\ndescription: Mount it\n```',
  }],
  exercises: [
    { id: '1.1', type: 'check', asset: 'server-0', template: 'grep /srv/nfs /var/lib/nfs/etab' },
    { id: '1.2', type: 'check', asset: 'server-1', template: 'findmnt --source server-0:/srv/nfs --mountpoint /mnt/nfs' },
  ],
  environment: {
    duration: 30,
    assets: ['server-0', 'server-1'].map((name) => ({
      name, type: 'vm', image: 'centos-stream9', cpu: '1', memory: '1536Mi', disk: '5Gi', protocols: ['ssh', 'console'],
    })),
  },
}

// No lab of ours has an ordinary user yet, so this test brings its own.
const userLab = {
  id: 'ex342_e2euser',
  title: 'An ordinary user',
  type: 'lab',
  parent: 'ex342',
  slug: 'e2euser',
  content: [{ title: 'Task', content: '```exercise\nid: 1.1\ndescription: Create ~/done\n```' }],
  exercises: [{
    id: '1.1', type: 'check', asset: 'server-0', path: '/home/student/done',
    template: '[ "$(id -un):$(stat -c %U /home/student/done)" = root:student ]',
  }],
  environment: {
    duration: 30,
    assets: [
      {
        name: 'server-0', type: 'vm', image: 'centos-stream9', cpu: '1', memory: '1536Mi', disk: '5Gi',
        user: 'student', protocols: ['ssh', 'console'],
        setup: 'echo "student ALL=(ALL) NOPASSWD: ALL" > /etc/sudoers.d/student',
      },
      { name: 'client', image: 'ubuntu-sshd', cpu: '100m', memory: '128Mi', disk: '1Gi', protocols: ['exec'] },
    ],
  },
}

async function saveLab(request, lab) {
  const password = execFileSync('kubectl', ['--context', 'k3d-rootenv', '-n', 'rootenv-infra', 'get', 'secret',
    'rootenv-credentials', '-o', 'go-template={{index .data "admin-password" | base64decode}}']).toString()
  const login = await request.post('/api/collections/_superusers/auth-with-password', {
    data: { identity: 'admin@rootenv.local', password },
  })
  const headers = { Authorization: (await login.json()).token }
  // A lab with attempts cannot be deleted, so the one from the last run is used again.
  const labs = '/api/collections/labs/records'
  const updated = await request.patch(`${labs}/${lab.id}`, { headers, data: lab })
  if (updated.ok()) return
  const created = await request.post(labs, { headers, data: lab })
  expect(created.ok(), await created.text()).toBe(true)
}

test('an ordinary user over SSH', async ({ page, request }) => {
  test.setTimeout(15 * 60_000)
  await saveLab(request, userLab)
  await startLab(page, '/labs/ex342/e2euser')
  await sshButton(page).click({ timeout: 5 * 60_000 })
  await expect(terminal(page)).toContainText('[student@server-0 ~]$', { timeout: 10 * 60_000 })
  await run(page, 'clear; cat /var/lib/rootenv/setup.sh; sudo id -un')
  await expect(terminal(page)).toContainText(/Permission denied\s*root/)

  await test.step('a check runs as root', async () => {
    const passed = page.locator('.exercise-card.passed')
    await expect(passed).toHaveCount(0)
    await run(page, 'touch ~/done')
    await expect(passed).toHaveCount(1, { timeout: 30_000 })
  })

  await test.step('the console belongs to the same user', async () => {
    await consoleButton(page, 0).click()
    await expect(terminal(page)).toContainText('[student@server-0 ~]$', { timeout: 60_000 })
  })

  await test.step('servers of a lab reach each other', async () => {
    await page.getByRole('button', { name: 'exec', exact: true }).click()
    await run(page, "clear; bash -c 'head -c 7 < /dev/tcp/server-0/22'")
    await expect(terminal(page)).toContainText('SSH-2.0')
    await run(page, 'stty size')
    await expect(terminal(page)).toContainText(/[1-9]\d+ [1-9]\d+/)
  })
})
