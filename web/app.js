'use strict';

const $ = id => document.getElementById(id);
const tabs = [...document.querySelectorAll('[role=tab]')];
const stateLabels = {idle:'Idle', starting:'Starting', playing:'Playing', cancelling:'Stopping', restoring:'Restoring'};
const resultLabels = {completed:'Completed', failed:'Failed', cancelled:'Cancelled', expired:'Expired'};
let config = null, status = null, online = false;
let sounds = [], soundsKey = null, lastSoundsRefresh = 0, refreshingSounds = false, soundsAgain = false;
let polling = false, pollAgain = false, statusEpoch = 0;
let volumeDirty = false, volumeBusy = false, playbackBusy = false, historyBusy = false;
let historyKey = null;
const pending = new Set();

function selectTab(tab) {
  for (const item of tabs) {
    const active = item === tab;
    item.setAttribute('aria-selected', String(active));
    item.tabIndex = active ? 0 : -1;
    $(item.getAttribute('aria-controls')).hidden = !active;
  }
}
tabs.forEach((tab, i) => {
  tab.addEventListener('click', () => selectTab(tab));
  tab.addEventListener('keydown', event => {
    const next = {ArrowRight:(i+1)%tabs.length, ArrowLeft:(i+tabs.length-1)%tabs.length, Home:0, End:tabs.length-1}[event.key];
    if (next !== undefined) {
      event.preventDefault();
      selectTab(tabs[next]);
      tabs[next].focus();
    }
  });
});

async function request(path, options = {}) {
  // Bound reads so a hung proxy cannot permanently stop polling. Writes
  // may include media preparation and must not be automatically retried.
  const controller = new AbortController();
  const timer = options.method ? null : setTimeout(() => controller.abort(), 8000);
  try {
    let response;
    try {
      response = await fetch(path, {...options, signal:controller.signal});
    } catch (error) {
      throw new Error(error.name === 'AbortError' ? 'Request timed out. Try again.' : 'Connection failed. Check the service and try again.');
    }
    const body = await response.json().catch(() => null);
    if (!response.ok) throw new Error(body?.error || `Request failed (HTTP ${response.status}).`);
    if (body === null) throw new Error('Invalid response from the service.');
    return body;
  } finally {
    if (timer !== null) clearTimeout(timer);
  }
}
function setText(el, text) {
  text = String(text);
  if (el.textContent !== text) el.textContent = text;
}
function feedback(id, text, error = false) {
  const el = $(id);
  setText(el, text);
  el.classList.toggle('error', error);
}
function jsonOptions(options) {
  return {method:'POST', headers:{'Content-Type':'application/json'}, body:JSON.stringify(options)};
}
function invalidateStatus() {
  statusEpoch++;
  poll();
}
function updateControls() {
  $('cancel-playback').disabled = !online || playbackBusy || !status?.can_cancel;
  $('clear-queue').disabled = !online || playbackBusy || !status?.queue;
  $('clear-history').disabled = !online || historyBusy || !(status?.history.length || status?.last_error);
  $('volume').disabled = !online || volumeBusy;
  $('volume-form').querySelector('button').disabled = !online || volumeBusy || !volumeDirty;
  $('refresh-sounds').disabled = refreshingSounds;
  for (const button of document.querySelectorAll('[data-trigger]')) {
    button.disabled = !online || pending.has(button.dataset.trigger);
    setText(button, pending.has(button.dataset.trigger) ? 'Preparing…' : 'Play');
  }
  for (const type of ['url','upload']) {
    const button = $(type+'-form').querySelector('button');
    button.disabled = !online || pending.has(type);
    setText(button, pending.has(type) ? 'Preparing…' : type === 'url' ? 'Download & play' : 'Upload & play');
    $(type === 'url' ? 'audio-url' : 'audio-file').disabled = pending.has(type);
    $('save-'+type).disabled = !config?.scan_directory || pending.has(type);
  }
}
function applyConfig(settings) {
  config = settings;
  $('limits').textContent = `Up to ${settings.max_file_size_mb} MiB · ${settings.max_audio_duration_seconds} s audio`;
  $('version').textContent = `snapnotify ${settings.version}`;
  for (const id of ['save-url','save-upload']) {
    $(id).title = settings.scan_directory === false ? 'Enable directory scanning to save sounds.' : '';
  }
  updateControls();
  if (status) renderQueue(status);
}
async function loadConfig() {
  try { applyConfig(await request('/api/config')); }
  catch { /* Retry after the next successful status request. */ }
}

function renderSounds() {
  const query = $('sound-search').value.trim().toLowerCase();
  const source = $('sound-source').value;
  const filtered = sounds.filter(sound =>
    (!source || sound.source === source) &&
    (!query || sound.id.toLowerCase().includes(query) || sound.filename.toLowerCase().includes(query)));
  const list = $('sound-list');
  list.replaceChildren();
  $('sound-count').textContent = soundsKey === null ? 'Library unavailable' :
    filtered.length === sounds.length ? `${sounds.length} sound${sounds.length === 1 ? '' : 's'}` : `${filtered.length} of ${sounds.length} sounds`;
  if (!filtered.length) {
    const message = document.createElement('p');
    message.className = 'empty';
    message.textContent = soundsKey === null ? 'Could not load sounds. Refresh to retry.' :
      sounds.length ? 'No matching sounds.' : 'No local sounds found. Use a URL or upload a file.';
    list.append(message);
  }
  for (const sound of filtered) {
    const row = document.createElement('div'); row.className = 'sound';
    const info = document.createElement('div'); info.className = 'sound-info';
    const name = document.createElement('strong'); name.textContent = sound.id;
    const file = document.createElement('small'); file.textContent = sound.filename;
    const sourceLabel = document.createElement('small');
    sourceLabel.textContent = sound.source === 'mapping' ? 'Configured' : sound.source === 'directory' ? 'Discovered' : '';
    info.append(name, file);
    if (sourceLabel.textContent) info.append(sourceLabel);
    const button = document.createElement('button');
    button.type = 'button'; button.dataset.trigger = 'sound:'+sound.id;
    button.setAttribute('aria-label', `Play ${sound.id}`);
    button.addEventListener('click', () => submit(button.dataset.trigger, 'sounds-feedback',
      () => request(`/play/${encodeURIComponent(sound.id)}`, jsonOptions(notificationOptions()))));
    row.append(info, button); list.append(row);
  }
  updateControls();
}
async function refreshSounds(force = false) {
  if (refreshingSounds) { if (force) soundsAgain = true; return; }
  refreshingSounds = true;
  lastSoundsRefresh = Date.now();
  updateControls();
  try {
    const result = await request('/api/sounds');
    const key = JSON.stringify(result);
    if (key !== soundsKey) {
      sounds = result; soundsKey = key; renderSounds();
    }
    feedback('sounds-load-error', '');
  } catch (error) {
    feedback('sounds-load-error', error.message, true);
    if (soundsKey === null) renderSounds();
  } finally {
    refreshingSounds = false;
    updateControls();
    if (soundsAgain) { soundsAgain = false; refreshSounds(); }
  }
}
$('sound-search').addEventListener('input', renderSounds);
$('sound-source').addEventListener('change', renderSounds);
$('refresh-sounds').addEventListener('click', () => refreshSounds(true));

function updateOptions() {
  const volume = $('job-volume').value, age = $('job-max-age').value;
  const labels = [];
  if (volume !== '') labels.push(`${volume}%`);
  if (Number(age) > 0) labels.push(`${age}s max`);
  $('options-summary').textContent = labels.join(' · ') || 'Default';
}
for (const id of ['job-volume','job-max-age']) $(id).addEventListener('input', updateOptions);
$('reset-options').addEventListener('click', () => {
  $('job-volume').value = ''; $('job-max-age').value = ''; updateOptions();
});
function notificationOptions() {
  const options = {};
  for (const [id, field, scale] of [['job-volume','volume',1],['job-max-age','maxAgeMs',1000]]) {
    const input = $(id);
    if (!input.checkValidity()) {
      $('notification-options').open = true;
      input.reportValidity();
      input.focus();
      throw new Error('Enter valid playback options.');
    }
    if (input.value !== '') options[field] = Number(input.value) * scale;
  }
  return options;
}
async function submit(key, feedbackID, action) {
  if (!online || pending.has(key)) return;
  pending.add(key); updateControls(); feedback(feedbackID, '');
  try {
    const result = await action();
    const saved = result.job.saved_sound;
    feedback(feedbackID, `Queued: ${result.job.label}.` + (saved ? ` Saved as ${saved.id}.` : ''));
    if (saved) refreshSounds(true);
    if (key === 'url' || key === 'upload') $('save-'+key).checked = false;
    invalidateStatus();
  } catch (error) { feedback(feedbackID, error.message, true); }
  finally { pending.delete(key); updateControls(); }
}
$('url-form').addEventListener('submit', event => {
  event.preventDefault();
  const url = $('audio-url').value.trim();
  if (!/^https?:\/\//i.test(url)) { feedback('url-feedback', 'Enter an HTTP or HTTPS URL.', true); return; }
  const save = $('save-url').checked;
  submit('url', 'url-feedback', () => request('/play-url', jsonOptions({url, save, ...notificationOptions()})));
});
function selectedFile() {
  const file = $('audio-file').files[0];
  $('file-label').textContent = file ? file.name : 'Choose a file or drop it here';
}
$('audio-file').addEventListener('change', selectedFile);
for (const name of ['dragenter','dragover']) $('drop').addEventListener(name, event => {
  event.preventDefault(); if (!pending.has('upload')) $('drop').classList.add('dragging');
});
for (const name of ['dragleave','drop']) $('drop').addEventListener(name, () => $('drop').classList.remove('dragging'));
$('drop').addEventListener('drop', event => {
  event.preventDefault();
  if (pending.has('upload')) return;
  if (event.dataTransfer.files.length !== 1) { feedback('upload-feedback','Drop one file at a time.',true); return; }
  $('audio-file').files = event.dataTransfer.files; selectedFile();
});
$('upload-form').addEventListener('submit', event => {
  event.preventDefault();
  const file = $('audio-file').files[0];
  if (!file) return;
  if (config && file.size > config.max_file_size_mb*1024*1024) { feedback('upload-feedback','The file exceeds the size limit.',true); return; }
  const data = new FormData(); data.append('file',file);
  if ($('save-upload').checked) data.append('save','true');
  submit('upload','upload-feedback',() => {
    for (const [key,value] of Object.entries(notificationOptions())) data.append(key,String(value));
    return request('/play-file',{method:'POST',body:data});
  });
});

$('volume').addEventListener('input', () => {
  volumeDirty = Number($('volume').value) !== status?.volume;
  $('volume-value').textContent = `${$('volume').value}%`;
  feedback('volume-feedback', ''); updateControls();
});
$('volume-form').addEventListener('submit', async event => {
  event.preventDefault();
  if (!online || volumeBusy || !volumeDirty) return;
  volumeBusy = true; updateControls();
  try {
    const result = await request('/api/volume',{method:'PUT',headers:{'Content-Type':'application/json'},body:JSON.stringify({volume:Number($('volume').value)})});
    volumeDirty = false;
    $('volume-value').textContent = `${result.volume}%`;
    feedback('volume-feedback',`${result.volume}% from the next notification.`);
    invalidateStatus();
  } catch (error) { feedback('volume-feedback',error.message,true); }
  finally { volumeBusy = false; updateControls(); }
});

async function playbackAction(action) {
  if (!online || playbackBusy) return;
  playbackBusy = true; updateControls();
  try {
    const result = await action();
    if (result.status === 'cleared') {
      status.queue = 0;
      feedback('playback-feedback',`Removed ${result.removed} queued notification(s).`);
    } else {
      status.can_cancel = false;
      feedback('playback-feedback','Stop requested. Restoring playback…');
    }
    invalidateStatus();
  } catch (error) { feedback('playback-feedback',error.message,true); poll(); }
  finally { playbackBusy = false; updateControls(); }
}
$('cancel-playback').addEventListener('click', () => {
  const id = status?.current?.id;
  if (id) playbackAction(() => request('/api/playback/cancel',jsonOptions({id})));
});
$('clear-queue').addEventListener('click', () => playbackAction(() => request('/api/queue',{method:'DELETE'})));

function renderHistory() {
  if (!status) return;
  const filter = $('history-filter').value;
  const history = status.history.filter(event => !filter || event.state === filter);
  const key = JSON.stringify([filter,history]);
  $('last-error').hidden = !status.last_error;
  setText($('last-error'), status.last_error ? `Last error: ${status.last_error}` : '');
  if (key === historyKey) return;
  historyKey = key;
  const list = $('history'); list.replaceChildren();
  if (!history.length) {
    const li = document.createElement('li'); li.className = 'empty';
    li.textContent = status.history.length ? 'No matching notifications.' : 'No notifications yet.';
    list.append(li); return;
  }
  for (const event of history) {
    const li = document.createElement('li'); li.classList.add('history-row');
    if (resultLabels[event.state]) li.classList.add(event.state);
    const result = document.createElement('span'); result.className = 'result'; result.setAttribute('aria-hidden','true');
    result.textContent = ({completed:'✓',failed:'!',cancelled:'■',expired:'–'})[event.state] || '–';
    const details = document.createElement('div'); details.className = 'details';
    const label = document.createElement('strong'); label.textContent = event.label;
    const state = document.createElement('small'); state.className = 'event-state'; state.textContent = resultLabels[event.state] || event.state;
    details.append(label,state);
    if (event.error) {
      const error = document.createElement('small'); error.className = 'event-error'; error.textContent = event.error; details.append(error);
    }
    const time = document.createElement('time'); time.dateTime = event.at;
    const date = new Date(event.at);
    time.title = date.toLocaleString();
    time.textContent = date.toLocaleTimeString([],{hour:'2-digit',minute:'2-digit'});
    if (date.toDateString() !== new Date().toDateString()) {
      const day = document.createElement('span'); day.textContent = date.toLocaleDateString([],{month:'short',day:'numeric'}); time.append(day);
    }
    li.append(result,details,time); list.append(li);
  }
}
$('history-filter').addEventListener('change', renderHistory);
$('clear-history').addEventListener('click', async () => {
  if (!online || historyBusy) return;
  historyBusy = true; updateControls();
  try {
    await request('/api/history',{method:'DELETE'});
    status.history = []; status.last_error = ''; renderHistory();
    feedback('history-feedback','History cleared.'); invalidateStatus();
  } catch (error) { feedback('history-feedback',error.message,true); }
  finally { historyBusy = false; updateControls(); }
});

function renderQueue(s) {
  const capacity = config?.queue_size;
  setText($('queued'), s.queue);
  $('queue-capacity').textContent = capacity ? ` / ${capacity}` : '';
  $('queue-progress').hidden = !capacity;
  if (capacity) { $('queue-progress').max = capacity; $('queue-progress').value = s.queue; }
  $('queue-note').textContent = capacity && s.queue >= capacity ? 'Queue full' : s.queue ? 'Waiting for playback' : 'Queue empty';
}
function renderStatus(s) {
  setText($('connection'), 'Connected'); $('connection').classList.remove('offline'); $('offline-banner').hidden = true;
  if (!volumeDirty && !volumeBusy) {
    $('volume').value = s.volume; $('volume-value').textContent = `${s.volume}%`;
  }
  setText($('state'), stateLabels[s.state] || s.state);
  $('current').textContent = s.current?.label || 'No playback';
  const meta = [];
  if (s.current?.duration_seconds != null) meta.push(`${Math.round(s.current.duration_seconds*10)/10}s audio`);
  if (s.current?.volume != null) meta.push(`${s.current.volume}% override`);
  $('current-meta').textContent = meta.join(' · ');
  $('pulse').classList.toggle('active', s.state !== 'idle');
  $('mqtt').textContent = `MQTT: ${s.mqtt}`;
  $('mqtt').classList.toggle('offline', !['connected','disabled','connecting'].includes(s.mqtt));
  renderQueue(s); renderHistory(); updateControls();
}
let configLoading = false;
async function poll() {
  if (polling) { pollAgain = true; return; }
  polling = true;
  const epoch = statusEpoch;
  try {
    const s = await request('/api/status');
    if (epoch !== statusEpoch) return;
    online = true; status = s;
    renderStatus(s);
    if (!config && !configLoading) {
      configLoading = true; loadConfig().finally(() => { configLoading = false; });
    }
    if (Date.now()-lastSoundsRefresh > 5000) refreshSounds();
  } catch {
    online = false;
    setText($('connection'), 'Unavailable'); $('connection').classList.add('offline');
    $('offline-banner').hidden = false; setText($('state'), 'Status unavailable');
    $('pulse').classList.remove('active'); updateControls();
  } finally {
    polling = false;
    if (pollAgain) { pollAgain = false; poll(); }
  }
}
poll();
setInterval(() => { if (!document.hidden && !polling) poll(); },1000);
document.addEventListener('visibilitychange', () => { if (!document.hidden) poll(); });
