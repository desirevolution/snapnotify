// Optional browser smoke test. Install playwright and its Chromium browser,
// or provide a compatible executable via CHROMIUM_EXECUTABLE.
const {chromium} = require('playwright');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const root = path.join(__dirname, '..', 'web');

(async () => {
  const browser = await chromium.launch({
    ...(process.env.CHROMIUM_EXECUTABLE ? {executablePath:process.env.CHROMIUM_EXECUTABLE} : {}),
    args:['--no-sandbox']
  });
  const errors = [];
  try {
    for (const [width, height, colorScheme] of [[1200,900,'light'],[390,844,'dark'],[320,700,'light']]) {
      const page = await browser.newPage({viewport:{width,height},colorScheme});
      page.on('pageerror', error => errors.push(error.message));
      let queue = 7, current = {id:'active',label:'Doorbell',duration_seconds:2.4,volume:75};
      const sounds = [
        {id:'doorbell',filename:'doorbell.wav',source:'mapping'},
        {id:'washing_machine',filename:'Washing machine finished.mp3',source:'directory'},
        {id:'very_long_sound_name_to_test_wrapping_without_any_breaks_1234567890',filename:'<img src=x>.ogg',source:'directory'}
      ];
      await page.route('http://snapnotify.test/**', async route => {
        const pathname = new URL(route.request().url()).pathname;
        const json = body => route.fulfill({json:body});
        if (pathname === '/api/status') return json({
          state:current ? 'playing':'idle',current,queue,volume:60,can_cancel:!!current,mqtt:'connected',
          history:[
            {id:'1',label:'Doorbell',state:'completed',at:new Date().toISOString()},
            {id:'2',label:'Washer',state:'failed',error:'Audio file not found',at:'2026-10-29T12:00:00Z'},
            {id:'3',label:'Reminder',state:'expired',at:new Date().toISOString()}
          ],last_error:'Audio file not found'
        });
        if (pathname === '/api/config') return json({max_file_size_mb:20,max_audio_duration_seconds:120,queue_size:20,scan_directory:true,version:'test'});
        if (pathname === '/api/sounds') return json(sounds);
        if (pathname === '/api/playback/cancel') {current=null;return json({status:'cancelling'});}
        if (pathname === '/api/queue') {const removed=queue;queue=0;return json({status:'cleared',removed});}
        if (pathname.startsWith('/play/')) return json({status:'queued',job:{label:'doorbell'}});
        const asset = {'/':'index.html','/app.js':'app.js','/style.css':'style.css'}[pathname];
        if (asset) return route.fulfill({path:path.join(root,asset),contentType:{'index.html':'text/html','app.js':'application/javascript','style.css':'text/css'}[asset]});
        return route.fulfill({status:404});
      });
      await page.goto('http://snapnotify.test/');
      await page.getByText('Connected',{exact:true}).waitFor();
      await page.getByRole('button',{name:'Play doorbell',exact:true}).waitFor();
      await page.waitForFunction(()=>document.getElementById('queue-progress').max===20);
      async function noOverflow() {
        assert(await page.evaluate(()=>document.documentElement.scrollWidth <= innerWidth), `Horizontal overflow at ${width}px`);
      }
      await noOverflow();
      if (process.env.SCREENSHOT_DIR) {
        fs.mkdirSync(process.env.SCREENSHOT_DIR,{recursive:true});
        await page.screenshot({path:path.join(process.env.SCREENSHOT_DIR,`snapnotify-${width}-${colorScheme}.png`),fullPage:true});
      }
      await page.getByLabel('Find a sound').fill('washing');
      assert.equal(await page.locator('#sound-list .sound').count(),1);
      await page.getByLabel('Find a sound').fill('');
      await page.getByLabel('Source',{exact:true}).selectOption('mapping');
      assert.equal(await page.locator('#sound-list .sound').count(),1);
      await page.getByLabel('Source',{exact:true}).selectOption('');
      await page.locator('#notification-options summary').click();
      await page.getByLabel('Volume override (%)').fill('0');
      await page.getByLabel('Maximum wait (s)').fill('10');
      await noOverflow();
      await page.getByRole('button',{name:'Reset',exact:true}).click();
      assert.equal(await page.getByLabel('Volume override (%)').inputValue(),'');
      await page.getByRole('tab',{name:'URL',exact:true}).click();
      await noOverflow();
      await page.getByRole('tab',{name:'Upload',exact:true}).click();
      await noOverflow();
      await page.getByRole('tab',{name:'Local sounds',exact:true}).click();
      await page.getByRole('button',{name:'Stop',exact:true}).click();
      await page.waitForFunction(()=>document.getElementById('current').textContent==='No playback');
      await page.getByRole('button',{name:'Clear queue',exact:true}).click();
      await page.waitForFunction(()=>document.getElementById('queued').textContent==='0');
      await page.getByLabel('Show',{exact:true}).selectOption('failed');
      assert.equal(await page.locator('#history .history-row').count(),1);
      await noOverflow();
      await page.close();
    }
    assert.deepEqual(errors,[]);
    console.log('PASS: Chromium at 1200, 390 and 320 px, light/dark, no horizontal overflow, filters, options, tabs and playback controls');
  } finally {await browser.close();}
})().catch(error=>{console.error(error);process.exitCode=1;});
