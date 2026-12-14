import { test, expect } from '@playwright/test'
import { randomBytes } from 'node:crypto'
import { execFile } from 'node:child_process'
import { once } from 'node:events'
import { createServer } from 'node:net'
import { resolve } from 'node:path'

test('initialize a private instance, create terminals and preview an offline event', async ({ page }, testInfo) => {
  const portProbe = createServer()
  portProbe.listen(0, '127.0.0.1')
  await once(portProbe, 'listening')
  const addr = '127.0.0.1:' + portProbe.address().port
  portProbe.close()
  await once(portProbe, 'close')
  const binary = resolve(process.env.FRT_BIN || '../../dist/frt-simulator' + (process.platform === 'win32' ? '.exe' : ''))
  const sim = execFile(binary, ['-addr', addr, '-data', testInfo.outputPath('data')], {windowsHide: true})
  const errors = []
  const base = 'http://' + addr
  page.on('pageerror', e => errors.push(e.message))
  page.on('response', r => { if (!r.ok() && r.status() >= 400) errors.push(r.url() + ' ' + r.status()) })
  const button = name => page.getByRole('button', {name})
  const nav = id => page.locator('nav a[href="#' + id + '"]').click()
  const checkVersion = async () => {
    const link = page.locator('a.sidebar-foot:visible')
    await expect(link).toBeInViewport({ratio: 1})
    await expect(link).toHaveText(process.env.FRT_VERSION || /\S+/)
    await expect(link).toHaveAttribute('href', 'https://github.com/ravenmk2/frt-simulator')
    await expect(link).toHaveAttribute('target', '_blank')
    await expect(link.locator('svg.lucide-git-commit-horizontal')).toBeVisible()
    const columns = item => item.evaluate(a => {
      const label = document.createRange()
      label.selectNodeContents(a.lastChild)
      return [a.querySelector('svg').getBoundingClientRect().left, label.getBoundingClientRect().left]
    })
    expect(await columns(link)).toEqual(await columns(page.locator('nav:visible a').first()))
  }
  const shot = name => page.screenshot({path:testInfo.outputPath(name + '.png'), animations:'disabled'})
  try {
    await expect.poll(async () => (await fetch(base + '/healthz').catch(() => null))?.status).toBe(200)
    await page.goto(base)
    await expect(page.getByText('创建管理员')).toBeVisible()
    await shot('setup')
    await page.getByPlaceholder('请输入用户名').fill('ui-test')
    await page.locator('input[type=password]').fill(randomBytes(16).toString('hex'))
    await button(/创建并登录/).click()
    await expect(page.locator('nav')).toBeVisible()
    await expect(page.getByText('实时连接', {exact:true})).toBeVisible()
    await nav('devices')
    await button(/创建设备/).click()
    await page.getByPlaceholder('例如 FRT-0001').fill('E2E-001')
    await page.getByLabel('创建数量').fill('3')
    await button(/保\s*存/).click()
    await expect(page.getByText('E2E-003', {exact:true}).first()).toBeVisible()
    await shot('devices')
    await nav('people')
    await button(/添加人员/).click()
    await page.getByLabel(/人员编号 · customId/).fill('e2e-person')
    await page.getByLabel('姓名', {exact:true}).fill('测试用户')
    await button(/保\s*存/).click()
    await expect(page.getByText('e2e-person', {exact:true})).toBeVisible()
    await page.locator('tbody').getByRole('button',{name:/^识\s*别$/}).click()
    await page.getByRole('switch', {name:'离线生成待补报记录'}).click()
    await button(/预览上报报文/).click()
    await expect(page.locator('pre')).toContainText('RecPush')
    await shot('preview')
    await page.keyboard.press('Escape')
    await button(/生成识别记录/).click()
    await expect(page.getByText('模拟单次识别')).toBeHidden()
    await nav('records')
    await expect(page.getByText('e2e-person', {exact:true})).toBeVisible()
    for(const id of ['messages','library','tasks','storage','users','audit','overview']){
      await nav(id)
      await expect(page.locator('nav [aria-current=page]')).toHaveAttribute('href','#'+id)
      await expect(page.locator('h1').first()).toBeVisible()
    }
    await checkVersion()
    await shot('dashboard')
    await page.setViewportSize({width:390,height:844})
    await expect.poll(() => page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(390)
    await shot('mobile')
    await button('打开导航').click()
    await checkVersion()
    await shot('mobile-menu')
    expect(errors).toEqual([])
  } catch (error) {
    console.error(errors)
    throw error
  } finally {
    if (sim.exitCode === null && !sim.killed) {
      const exit = once(sim,'exit')
      sim.kill()
      await exit
    }
  }
})
