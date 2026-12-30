const fs=require('node:fs');
const assert=require('node:assert/strict');
const {JSDOM,VirtualConsole}=require('jsdom');
const root=require('node:path').join(__dirname, '..', 'web');
const calls=[],errors=[];
const vc=new VirtualConsole();vc.on('jsdomError', e=>errors.push(e.message));
const dom=new JSDOM(fs.readFileSync(root+'/index.html','utf8'),{runScripts:'outside-only',pretendToBeVisual:true,url:'http://localhost:8080',virtualConsole:vc});
const w=dom.window;
let volume=60;
const library=[{id:"doorbell",filename:"<img src=x>.mp3"}];
let history=[{id:'old',label:'Old event',state:'failed',error:'Old failure',at:'2026-10-29T12:00:00Z'}];
let lastError='Old failure';
let current=null,queue=0;
w.fetch=async (path,opts={})=>{
 calls.push({path,...opts});let body;
 if(path==='/api/sounds')body=library.slice();
 else if(path==='/api/config')body={max_file_size_mb:20,max_audio_duration_seconds:120,queue_size:20,volume,version:'test',scan_directory:true};
 else if(path==='/api/status')body={state:current?'playing':'idle',current,queue,can_cancel:!!current,volume,mqtt:'disabled',history,last_error:lastError};
 else if(path==='/api/playback/cancel'){assert.equal(JSON.parse(opts.body).id,current.id);current=null;body={status:'cancelling'};}
 else if(path==='/api/queue'&&opts.method==='DELETE'){body={status:'cleared',removed:queue};queue=0;}
 else if(path==='/api/history'&&opts.method==='DELETE'){history=[];lastError='';body={status:'cleared'};}
 else if(path==='/api/volume'){volume=JSON.parse(opts.body).volume;body={volume};}
 else if(path==='/play-url'||path==='/play-file'){const saving=path==='/play-url'?JSON.parse(opts.body).save:opts.body.get('save')==='true';const saved={id:path==='/play-url'?'remote-123':'uploaded-123',filename:'saved.wav',source:'directory'};if(saving)library.push(saved);body={status:'queued',job:{label:'import',...(saving?{saved_sound:saved}:{})}};}
 else body={status:'queued',job:{label:'doorbell'}};
 return {ok:true,json:async()=>body};
};
w.eval(fs.readFileSync(root+'/app.js','utf8'));
const pause=()=>new Promise(r=>setTimeout(r,20));
(async()=>{
 await pause();
 const $=id=>w.document.getElementById(id);
 assert.equal($('sound-list').querySelectorAll('button').length,1);
 assert.equal($('sound-list').querySelectorAll('img').length,0,'filename must be text');
 assert.equal($('save-url').checked,false);
 assert.equal($('save-upload').checked,false);
 $('job-volume').value='0';$('job-max-age').value='5';
 $('sound-list').querySelector('button').click();await pause();
 assert(calls.some(c=>c.path==='/play/doorbell'&&c.method==='POST'));
 assert(calls.some(c=>c.path==='/play/doorbell'&&JSON.parse(c.body).volume===0&&JSON.parse(c.body).maxAgeMs===5000));
 assert($('sounds-feedback').textContent.includes('Queued:'));
 $('tab-url').click();assert.equal($('url').hidden,false);assert.equal($('sounds').hidden,true);
 $('audio-url').value='https://example.org/gong.mp3';
 $('save-url').checked=true;
 $('url-form').requestSubmit($('url-form').querySelector('button'));await pause();
 assert(calls.some(c=>c.path==='/play-url'&&JSON.parse(c.body).url==='https://example.org/gong.mp3'&&JSON.parse(c.body).volume===0));
 $('tab-upload').click();
 Object.defineProperty($('audio-file'),'files',{value:[new w.File(['fake'], 'gong.wav', {type:'audio/wav'})],configurable:true});
 $('audio-file').dispatchEvent(new w.Event('change'));
 $('save-upload').checked=true;
 $('upload-form').dispatchEvent(new w.SubmitEvent('submit',{bubbles:true,cancelable:true,submitter:$('upload-form').querySelector('button')}));await pause();
 assert(calls.some(c=>c.path==='/play-file'&&c.body.get('file').name==='gong.wav'&&c.body.get('volume')==='0'&&c.body.get('maxAgeMs')==='5000'));
 assert($('upload-feedback').textContent.includes('Saved as uploaded-123'));
 assert.equal($('sound-list').querySelectorAll('button').length,3);
 assert.equal($('save-url').checked,false);
 assert.equal($('save-upload').checked,false);
 $('volume').value='65';$('volume').dispatchEvent(new w.Event('input'));
 $('volume-form').requestSubmit($('volume-form').querySelector('button'));await pause();
 assert.equal(volume,65);assert($('volume-feedback').textContent.includes('65%'));
 current={id:'active-job',label:'Playing',volume:0};queue=2;
 w.document.dispatchEvent(new w.Event('visibilitychange'));await pause();
 assert.equal($('cancel-playback').disabled,false);assert.equal($('clear-queue').disabled,false);
 $('cancel-playback').click();await pause();
 assert(calls.some(c=>c.path==='/api/playback/cancel'&&JSON.parse(c.body).id==='active-job'));
 $('clear-queue').click();await pause();
 assert(calls.some(c=>c.path==='/api/queue'&&c.method==='DELETE'));
 assert.equal($('queued').textContent,'0');
 assert.equal($('clear-history').disabled,false);
 $('clear-history').click();await pause();
 assert(calls.some(c=>c.path==='/api/history'&&c.method==='DELETE'));
 assert.equal($('history').querySelector('.empty').textContent,'No notifications yet.');
 assert.equal($('last-error').hidden,true);
 assert.equal($('clear-history').disabled,true);
 assert.equal(w.document.querySelectorAll('header p').length,0);
 assert.equal(errors.length,0,errors.join('\n'));
 console.log('PASS: sounds, URL, upload, volume, saved imports, refreshed library, clear history, playback controls, job options, tabs and escaped filenames (JSDOM)');
 dom.window.close();
})().catch(e=>{dom.window.close();console.error(e);process.exitCode=1;});
