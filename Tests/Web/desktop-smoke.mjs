// Smoke the real HTML and event loop, without accessing a user's vault or clipboard.
// ENVBOX_PLAYWRIGHT may point to a temporary installation of playwright-core.
import test from 'node:test';
import assert from 'node:assert/strict';
import { createRequire } from 'node:module';
import http from 'node:http';
import { readFile } from 'node:fs/promises';
import { DemoBackend } from '../../shared/ui/assets/mock.js';
const { chromium } = createRequire(import.meta.url)(process.env.ENVBOX_PLAYWRIGHT || 'playwright-core');

test('desktop settings, menu guards, deferred refresh and tray state', {timeout: 60000}, async (t) => {
  const server = http.createServer(async (req, res) => {
    const name = new URL(req.url, 'http://localhost').pathname.slice(1) || 'index.html';
    if (!/^[\w.-]+\.(html|css|js|svg)$/.test(name)) return res.writeHead(404).end();
    try {
      const mime = {html:'text/html', js:'text/javascript', css:'text/css', svg:'image/svg+xml'};
      const data = await readFile(new URL('../../shared/ui/assets/'+name, import.meta.url));
      res.writeHead(200, {'Content-Type':mime[name.split('.').pop()]}).end(data);
    } catch {res.writeHead(404).end();}
  });
  await new Promise(r => server.listen(0, '127.0.0.1', r));
  t.after(() => server.close());
  const browser = await chromium.launch({channel:'chrome', headless:true});
  t.after(() => browser.close());
  const page = await browser.newPage({viewport:{width:980,height:640}, colorScheme:'dark',reducedMotion:'reduce'});
  page.setDefaultTimeout(12000);
  const demo = new DemoBackend(), errors = [];
  const gates = new Map();
  function delayAction(name) {
    let started, finish;
    const ready = new Promise(r => {started = r;});
    const pending = new Promise(r => {finish = r;});
    gates.set(name,{started,pending});
    return {ready, async deliver() {
      const response = page.waitForResponse(r => r.url().endsWith('/api/dispatch') && r.request().postDataJSON().action === name);
      finish(); await (await response).finished(); await page.waitForLoadState('networkidle');
    }};
  }
  let hold, release, flags, copied, rejectNextSave = false, reveals = 0;
  page.on('pageerror', e => errors.push(e.message));
  await page.route('**/api/state', async route => {
    if (hold) { hold(); hold = null; await new Promise(r => {release=r;}); }
    await route.fulfill({json:{ok:true,state:await demo.state()}});
  });
  await page.route('**/api/dispatch', async route => {
    const {action,payload} = route.request().postDataJSON(), args = payload && JSON.parse(payload);
    const gate = gates.get(action);
    if (gate) {gates.delete(action); gate.started(); await gate.pending;}
    if (action==='menu-state') {flags=args; return route.fulfill({json:{ok:true}});}
    if (action==='reveal') reveals++;
    if (action==='save-profile' && rejectNextSave) {
      rejectNextSave = false;
      return route.fulfill({json:{ok:false,message:'测试：写入失败'}});
    }
    if (action==='copy') {copied=args.value; return route.fulfill({json:{ok:true}});}
    return route.fulfill({json:await demo.dispatch(action,args)});
  });
  const command = detail => page.evaluate(detail => window.dispatchEvent(new CustomEvent('envbox-command',{detail})), detail);
  const act = a => page.locator('[data-act="'+a+'"]');
  await page.goto('http://127.0.0.1:'+server.address().port+'/');
  await page.waitForFunction(() => window.__envboxReady);
  assert.equal(await page.locator('.tb-btn,.titlebar').count(),0);
  // A native refresh started *before* a sheet opens used to destroy its draft on completion.
  const requested=new Promise(r=>{hold=r;}); await command('refresh');await requested;
  await command('new-profile');await page.locator('#f-name').fill('UNSAVED-DRAFT');release();
  await page.getByText('已刷新系统环境',{exact:true}).waitFor();
  await page.keyboard.press('Control+Enter');await command('view:settings');
  assert.equal(await page.locator('#f-name').inputValue(),'UNSAVED-DRAFT');
  await page.keyboard.press('Escape');
  assert.equal(await page.locator('[data-sheet]').count(),0, 'Escape closes the draft');
  assert.equal(await page.locator('#root').evaluate(el=>el.inert),false);
  // A destructive dialog must respect the button with focus and modified/IME Enter.
  await page.locator('[data-act="select"]').first().press('Enter');await act('delete-profile').press('Enter');
  const cancel=act('dialog-cancel');assert.equal(await cancel.evaluate(el=>el===document.activeElement),true);
  await page.keyboard.press('Control+Enter');await cancel.waitFor();
  await cancel.dispatchEvent('keydown',{key:'Enter',isComposing:true});await cancel.waitFor();
  await page.keyboard.press('Enter');await cancel.waitFor({state:'detached'});
  assert.equal(demo.data.profiles.length,3);

  // Copy a name without revealing its secret, including in the read-only system view.
  for (const view of ['system','profile']) {
    if (view === 'system') await act('view:system').first().click();
    else await page.locator('[data-act="select"][data-id="p1"]').click();
    assert.equal(await act('copy-value').count(),0);
    if (view === 'system') assert.equal(await act('delete-variable').count(),0);
    const done = page.waitForResponse(r => r.url().endsWith('/api/dispatch') && r.request().postDataJSON().action === 'copy');
    await page.locator('[data-act="copy-key"][data-key="DATABASE_URL"]').click(); await done;
    assert.equal(copied,'DATABASE_URL'); assert.equal(reveals,0);
  }

  await act('dismiss-restart-hint').click(); await act('dismiss-restart-hint').waitFor({state:'detached'});
  await page.reload(); await page.locator('[data-act="select"][data-id="p1"]').click();
  assert.equal(await act('dismiss-restart-hint').count(),0);
  await act('view:settings').click(); await act('restore-restart-hint').click();
  await act('restore-restart-hint').waitFor({state:'detached'});
  await page.locator('[data-act="select"][data-id="p1"]').click(); await act('dismiss-restart-hint').waitFor();

  // An active edit must take effect on save; deleting must require explicit confirmation.
  await act('add-variable').click(); await page.locator('#f-key').fill('EXAMPLE_TOKEN');
  assert.equal(await page.locator('#f-secret').isChecked(),true);
  await page.locator('#f-key').fill('EXAMPLE_REGION');
  assert.equal(await page.locator('#f-secret').isChecked(),false);
  await page.locator('#f-value').fill('east'); await act('sheet-save').click();
  const remove = page.getByRole('button',{name:'删除 EXAMPLE_REGION',exact:true}); await remove.waitFor();
  assert.ok(demo.data.appliedKeys.includes('EXAMPLE_REGION'));
  await remove.click(); assert.equal(await act('dialog-cancel').evaluate(el=>el===document.activeElement),true);
  await page.keyboard.press('Escape'); assert.ok(demo.data.appliedKeys.includes('EXAMPLE_REGION'));
  await remove.click(); await act('dialog-confirm').click(); await remove.waitFor({state:'detached'});
  assert.equal(demo.data.appliedKeys.includes('EXAMPLE_REGION'),false);
  assert.ok(demo.data.system.some(v=>v.key==='EDITOR'),'leave unmanaged entries alone');

  rejectNextSave = true;
  const toggle = page.locator('[data-act="toggle"][data-vid="v1"]');
  await toggle.click(); await page.getByText('测试：写入失败',{exact:true}).waitFor();
  assert.equal(await toggle.getAttribute('aria-checked'),'true','a rejected toggle must not change the displayed value');

  const publishing = delayAction('save-profile');
  await toggle.click(); await publishing.ready;
  await page.locator('[data-act="select"][data-id="p2"]').click();
  assert.equal(await act('apply').isDisabled(),true,'applying another profile must be visibly unavailable during a write');
  await publishing.deliver();
  assert.equal(demo.data.activeId,'p1'); assert.equal(await act('apply').isEnabled(),true);
  await act('apply').click(); await page.getByRole('button',{name:'重新应用',exact:true}).waitFor();
  assert.equal(demo.data.activeId,'p2');
  await page.locator('[data-act="select"][data-id="p1"]').click();

  // Editing a secret may require a round trip. A newer draft owns the sheet.
  const revealing = delayAction('reveal');
  await page.locator('[data-act="edit"][data-vid="v2"]').press('Enter'); await revealing.ready;
  await command('new-profile'); await page.locator('#f-name').fill('MUST-STAY');
  await revealing.deliver(); assert.equal(await page.locator('#f-name').inputValue(),'MUST-STAY');
  // Saving FIRST may complete in the background after the user cancels and starts SECOND.
  const saving = delayAction('save-profile');
  await page.locator('#f-name').fill('FIRST'); await act('sheet-save').press('Enter'); await saving.ready;
  assert.equal(await page.locator('#f-name').isDisabled(),true);
  assert.equal(await act('sheet-save').isDisabled(),true);
  assert.equal(await act('close-sheet').isEnabled(),true);
  await page.keyboard.press('Escape'); await act('new-profile').press('Enter'); await page.locator('#f-name').fill('SECOND');
  assert.equal(await act('sheet-save').isDisabled(),true,'a second draft may be edited, but not submitted silently');
  await saving.deliver(); assert.ok(demo.data.profiles.some(p => p.name === 'FIRST'));
  assert.equal(await act('sheet-save').isEnabled(),true);
  assert.equal(await page.locator('#f-name').inputValue(),'SECOND'); await page.keyboard.press('Escape');
  await page.keyboard.press('Control+,');const picker=page.getByLabel('添加到 Agent');await picker.selectOption('cursor');
  await act('agent-install').press('Enter');await page.getByText('已安装',{exact:true}).last().waitFor();
  assert.equal(await act('agent-install').isDisabled(),true);await act('agent-prompt').press('Enter');
  await page.getByText('已复制安装提示词',{exact:true}).waitFor();
  for(const value of [demo.data.cliPath,demo.data.skillPath,'junction','末尾一个 LF','不覆盖']) assert.ok(copied.includes(value));
  assert.ok(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth && document.querySelector('#agent-settings').scrollWidth<=document.querySelector('#content').clientWidth));
  await page.setViewportSize({width:1180,height:760});await page.emulateMedia({colorScheme:'light'});
  // A state invalidation from the notification area updates both the OS menu and page buttons.
  demo.data.activeId='';demo.data.profiles=[];
  const menuPosted=page.waitForResponse(res=>res.url().endsWith('/api/dispatch') && res.request().postDataJSON().action==='menu-state');
  await page.evaluate(()=>window.dispatchEvent(new Event('envbox-state-changed')));await menuPosted;
  assert.equal(flags.canDeactivate,false);assert.equal(flags.canExport,false);assert.equal(await act('export').isDisabled(),true);
  await command('export');assert.equal(await page.locator('#f-passphrase').count(),0);assert.deepEqual(errors,[]);
});
