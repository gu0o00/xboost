'use strict';

const $ = id => document.getElementById(id);
const metrics = [
  ['dns_queries_answered', 'DNS 映射应答'], ['dns_relayed', 'DNS 转发应答'],
  ['dns_srv_blocked', 'SRV 空应答'], ['dns_aaaa_filtered', 'AAAA 空应答'],
  ['dns_malformed', '异常 DNS 报文'], ['http_redirects', 'HTTP 302 跳转'],
  ['http_not_found', 'HTTP 404 响应'],
];
const number = new Intl.NumberFormat('zh-CN', { maximumFractionDigits: 2 });
const windowMs = 15 * 60 * 1000;
const statusInterval = 2000;
const statusMaxGap = statusInterval * 2;
let session = null;
let statusTimer;
let sampleClock = null;
let previous = null;
let processStart = null;
let samples = [];
let points = [];
let marker, crosshair;
let chartX = () => 0;

for (const [key, label] of metrics) $('metric').add(new Option(label, key));

function encodePassword(password) {
  const bytes = new TextEncoder().encode(password);
  return btoa(Array.from(bytes, byte => String.fromCharCode(byte)).join(''))
    .replaceAll('+', '-').replaceAll('/', '_').replace(/=+$/, '');
}

async function api(path, options = {}, current = session) {
  if (!current) throw new Error('not signed in');
  const response = await fetch('/api/v1/' + path, {
    ...options, credentials: 'omit', redirect: 'error', signal: AbortSignal.timeout(4500),
    headers: { ...options.headers, Authorization: 'Bearer ' + current.token },
  });
  if (current !== session) throw new Error('session ended');
  if (response.status === 401) signOut('密码错误或登录已失效。');
  return response;
}

function signOut(message = '') {
  session = null;
  clearTimeout(statusTimer);
  previous = null;
  processStart = null;
  sampleClock = null;
  samples = [];
  points = [];
  $('facts').replaceChildren();
  $('counters').replaceChildren();
  $('freshness').textContent = '';
  renderChart();
  $('workspace').hidden = true;
  $('logout').hidden = true;
  $('login-view').hidden = false;
  $('login-message').textContent = message;
  $('password').value = '';
  $('password').focus();
  resetLogs();
  resetSettings();
  showPage('overview');
}

$('logout').addEventListener('click', () => signOut());
$('login-form').addEventListener('submit', event => {
  event.preventDefault();
  if (session) return;
  const current = { token: encodePassword($('password').value) };
  $('password').value = '';
  $('login-submit').disabled = true;
  $('login-message').textContent = '正在登录…';
  session = current;
  pollStatus(current, true);
});

async function pollStatus(current, login = false) {
  const started = performance.now();
  try {
    const response = await api('status', {}, current);
    const sampledAt = Number(response.headers.get('X-Xboost-Sample-Time'));
    if (!response.ok || !Number.isSafeInteger(sampledAt) || sampledAt <= 0) throw new Error('status unavailable');
    const status = await response.json();
    if (session !== current) return;
    if (login) {
      $('login-view').hidden = true;
      $('logout').hidden = false;
      $('workspace').hidden = false;
      $('logout').focus();
    }
    updateStatus(status, sampledAt);
  } catch {
    if (session !== current) return;
    if (login) signOut('无法连接管理服务，请重试。');
    else markStatusStale();
  } finally {
    if (login) $('login-submit').disabled = false;
    if (session === current) {
      const elapsed = performance.now() - started;
      statusTimer = setTimeout(() => pollStatus(current), elapsed >= statusInterval ? statusInterval : statusInterval - elapsed);
    }
  }
}

function markStatusStale() {
  if (!previous) return;
  previous = null;
  $('freshness').textContent = '连接中断 · 显示上次数据';
  renderChart();
}

function checkStatusAge() {
  if (sampleClock && performance.now() - sampleClock.received > statusMaxGap) markStatusStale();
}
setInterval(checkStatusAge, 1000);
document.addEventListener('visibilitychange', checkStatusAge);

function detailList(target, rows) {
  $(target).replaceChildren(...rows.map(([label, value]) => {
    const row = document.createElement('div');
    const name = document.createElement('dt');
    const field = document.createElement('dd');
    name.textContent = label;
    field.textContent = value;
    row.append(name, field);
    return row;
  }));
}

function updateStatus(status, time) {
  detailList('facts', [
    ['启动时间', new Date(status.start_time).toLocaleString()],
    ['DNS 服务', status.dns_enabled ? '已启用' : '未启用'],
    ['HTTP 跳转', status.http_enabled ? '已启用' : '未启用'],
    ['上游 DNS', status.upstream_dns || '—'], ['本机 IP', status.local_ip || '—'],
  ]);
  detailList('counters', metrics.map(([key, label]) => [label, number.format(status[key])]));
  $('freshness').textContent = '已更新 · ' + new Date(time).toLocaleTimeString();
  if (processStart !== status.start_time) {
    processStart = status.start_time;
    samples = [];
    previous = null;
  }
  const interval = previous ? time - previous.time : 0;
  const rates = {};
  for (const [key] of metrics) {
    const change = previous ? status[key] - previous.status[key] : -1;
    if (interval > 0 && interval <= statusMaxGap && change >= 0) rates[key] = change * 1000 / interval;
  }
  sampleClock = { time, received: performance.now() };
  samples.push({ time, rates });
  previous = { time, status };
  renderChart();
}

function svg(tag, attrs, text) {
  const el = document.createElementNS('http://www.w3.org/2000/svg', tag);
  for (const [key, value] of Object.entries(attrs)) el.setAttribute(key, value);
  if (text !== undefined) el.textContent = text;
  return el;
}

function renderChart() {
  const now = sampleClock ? sampleClock.time + performance.now() - sampleClock.received : Date.now();
  samples = samples.filter(sample => sample.time >= now - windowMs && sample.time <= now);
  const metric = $('metric').value;
  points = samples.filter(sample => sample.rates[metric] !== undefined);
  const empty = points.length === 0;
  $('trend-empty').hidden = !empty;
  $('plot').toggleAttribute('hidden', empty);
  $('chart-control').hidden = empty;
  $('trend-details').hidden = empty;
  const plot = $('plot');
  plot.replaceChildren();
  $('trend-rows').replaceChildren();
  $('chart-value').textContent = '';
  if (empty) return;
  const max = Math.max(1, ...points.map(sample => sample.rates[metric]));
  const minTime = now - windowMs;
  chartX = time => 52 + (time - minTime) / windowMs * 572;
  const chartY = value => 158 - value / max * 138;
  for (const value of [0, max / 2, max]) {
    const y = chartY(value);
    plot.append(svg('line', { x1: 52, y1: y, x2: 624, y2: y, class: 'gridline' }),
      svg('text', { x: 45, y: y + 4, 'text-anchor': 'end', class: 'axis-label' }, number.format(value)));
  }
  plot.append(svg('text', { x: 52, y: 182, class: 'axis-label' }, '15 分钟前'),
    svg('text', { x: 624, y: 182, 'text-anchor': 'end', class: 'axis-label' }, '现在'));
  let path = '', next = 'M';
  for (const sample of samples) {
    const value = sample.rates[metric];
    if (value === undefined) { next = 'M'; continue; }
    path += `${next}${chartX(sample.time)} ${chartY(value)} `;
    next = 'L';
  }
  plot.append(svg('path', { d: path, class: 'trace' }));
  for (const [i, sample] of samples.entries()) {
    if (sample.rates[metric] !== undefined && samples[i - 1]?.rates[metric] === undefined && samples[i + 1]?.rates[metric] === undefined)
      plot.append(svg('circle', { cx: chartX(sample.time), cy: chartY(sample.rates[metric]), r: 4, class: 'marker' }));
  }
  crosshair = svg('line', { y1: 20, y2: 158, class: 'crosshair' });
  marker = svg('circle', { r: 5, class: 'marker' });
  plot.append(crosshair, marker);
  const picker = $('chart-point');
  const followsLatest = picker.value === picker.max;
  picker.max = points.length - 1;
  if (followsLatest) picker.value = picker.max;
  inspectPoint(Number(picker.value), chartY);
  for (const point of points.slice().reverse()) {
    const row = $('trend-rows').insertRow();
    row.insertCell().textContent = new Date(point.time).toLocaleTimeString();
    row.insertCell().textContent = number.format(point.rates[metric]);
  }
}

function inspectPoint(index, getY) {
  const point = points[index];
  if (!point) return;
  const value = point.rates[$('metric').value];
  const height = Math.max(1, ...points.map(p => p.rates[$('metric').value]));
  const x = chartX(point.time);
  const y = getY ? getY(value) : 158 - value / height * 138;
  for (const side of ['x1', 'x2']) crosshair.setAttribute(side, x);
  marker.setAttribute('cx', x);
  marker.setAttribute('cy', y);
  $('chart-point').value = index;
  $('chart-value').textContent = `${new Date(point.time).toLocaleTimeString()} · ${number.format(value)} 次/秒`;
}

$('metric').addEventListener('change', renderChart);
$('chart-point').addEventListener('input', event => inspectPoint(Number(event.target.value)));
$('plot').addEventListener('pointermove', event => {
  if (!points.length) return;
  const matrix = $('plot').getScreenCTM();
  if (!matrix) return;
  const x = new DOMPoint(event.clientX, event.clientY).matrixTransform(matrix.inverse()).x;
  let closest = 0;
  for (const [i, point] of points.entries()) {
    if (Math.abs(chartX(point.time) - x) < Math.abs(chartX(points[closest].time) - x)) closest = i;
  }
  inspectPoint(closest);
});

let page = 'overview';
let logEpoch = '';
let logCursor = 0;
let logEntries = [];
let logPaused = false;
let logTimer;
let logInFlight = false;
let logGeneration = 0;

function showPage(name) {
  page = name;
  for (const button of document.querySelectorAll('[data-page]')) {
    const active = button.dataset.page === name;
    $(button.dataset.page).hidden = !active;
    if (active) button.setAttribute('aria-current', 'page');
    else button.removeAttribute('aria-current');
  }
  logGeneration++;
  queueLogs(0);
  if (name === 'settings' && !settingsRevision) loadSettings();
}
for (const button of document.querySelectorAll('[data-page]'))
  button.addEventListener('click', () => showPage(button.dataset.page));

function resetLogs() {
  logEpoch = '';
  logCursor = 0;
  logEntries = [];
  logPaused = false;
  $('log-gap').hidden = true;
  $('log-level').value = '';
  $('log-search').value = '';
  $('log-pause').textContent = '暂停更新';
  $('log-state').textContent = '等待日志';
  renderLogs();
}

function queueLogs(delay) {
  clearTimeout(logTimer);
  if (session && page === 'logs' && !logPaused && !logInFlight) logTimer = setTimeout(pollLogs, delay);
}

async function pollLogs() {
  const current = session;
  const generation = logGeneration;
  const started = Date.now();
  const isCurrent = () => current === session && generation === logGeneration;
  logInFlight = true;
  try {
    const query = logEpoch ? '?' + new URLSearchParams({ epoch: logEpoch, after: logCursor }) : '';
    const response = await api('logs' + query, {}, current);
    if (!response.ok) throw new Error('logs unavailable');
    const result = await response.json();
    if (!isCurrent()) return;
    if (result.gap) {
      logEntries = [];
      $('log-gap').hidden = false;
    }
    logEpoch = result.epoch;
    logCursor = result.next;
    logEntries = logEntries.concat(result.entries).slice(-1000);
    $('log-state').textContent = '自动更新 · 保留 ' + logEntries.length + ' 条';
    renderLogs();
  } catch {
    if (isCurrent()) $('log-state').textContent = '连接中断 · 显示上次日志';
  } finally {
    logInFlight = false;
    queueLogs(isCurrent() ? Math.max(0, 1000 - (Date.now() - started)) : 0);
  }
}

function renderLogs() {
  const level = $('log-level').value;
  const search = $('log-search').value.toLowerCase();
  const rows = document.createDocumentFragment();
  for (const entry of logEntries.slice().reverse()) {
    if (level && level !== entry.level) continue;
    const attributes = JSON.stringify(entry.attrs ?? {});
    if (!(entry.msg + ' ' + attributes).toLowerCase().includes(search)) continue;
    const row = rows.appendChild(document.createElement('tr'));
    row.insertCell().textContent = new Date(entry.time).toLocaleTimeString();
    row.insertCell().textContent = entry.level;
    const content = row.insertCell();
    content.textContent = entry.msg;
    if (attributes !== '{}') {
      const details = content.appendChild(document.createElement('code'));
      details.textContent = attributes;
    }
  }
  $('log-rows').replaceChildren(rows);
}

$('log-level').addEventListener('change', renderLogs);
$('log-search').addEventListener('input', renderLogs);
$('log-pause').addEventListener('click', () => {
  logPaused = !logPaused;
  logGeneration++;
  $('log-pause').textContent = logPaused ? '恢复更新' : '暂停更新';
  $('log-state').textContent = logPaused ? '已暂停' : '正在恢复…';
  queueLogs(0);
});

let settingsRevision = '';
let settingsBusy = false;
let settingsConflict = false;
const serviceInputs = [...document.querySelectorAll('[data-service]')];
const settingsUnavailable = '配置不可用。请检查配置文件和目录权限、Host.json 及服务日志。';

function settingsControls() {
  $('settings-fields').disabled = settingsBusy || !settingsRevision;
  $('settings-reload').disabled = settingsBusy;
  $('settings-save').disabled = settingsBusy || !settingsRevision || settingsConflict;
}

function resetSettings() {
  settingsRevision = '';
  settingsBusy = false;
  settingsConflict = false;
  $('settings-form').reset();
  $('settings-message').textContent = '';
  settingsControls();
}

async function loadSettings() {
  if (!session || settingsBusy) return;
  const current = session;
  settingsBusy = true;
  settingsControls();
  $('settings-message').textContent = '正在读取配置…';
  try {
    const response = await api('settings', {}, current);
    if (!response.ok) throw new Error('settings unavailable');
    const config = await response.json();
    if (session !== current) return;
    for (const input of serviceInputs) input.value = config.service_ips[input.dataset.service];
    $('akamai-ip').value = config.akamai_cdn_ip;
    $('srv-block').checked = config.srv_block;
    $('aaaa-filter').checked = config.ipv6_domain_filter;
    settingsRevision = response.headers.get('ETag');
    settingsConflict = false;
    $('settings-message').textContent = '';
  } catch {
    if (session === current) $('settings-message').textContent = settingsUnavailable;
  } finally {
    if (session === current) {
      settingsBusy = false;
      settingsControls();
    }
  }
}

$('settings-reload').addEventListener('click', loadSettings);
$('settings-form').addEventListener('submit', async event => {
  event.preventDefault();
  if (!session || !settingsRevision || settingsBusy || settingsConflict) return;
  const current = session;
  const body = JSON.stringify({
    service_ips: Object.fromEntries(serviceInputs.map(input => [input.dataset.service, input.value.trim()])),
    akamai_cdn_ip: $('akamai-ip').value.trim(),
    srv_block: $('srv-block').checked,
    ipv6_domain_filter: $('aaaa-filter').checked,
  });
  settingsBusy = true;
  settingsControls();
  $('settings-message').textContent = '正在保存…';
  try {
    const response = await api('settings', {
      method: 'PUT', body, headers: { 'Content-Type': 'application/json', 'If-Match': settingsRevision },
    }, current);
    if (session !== current) return;
    let message;
    switch (response.status) {
      case 204:
        settingsRevision = response.headers.get('ETag');
        message = '已保存并热生效。';
        break;
      case 409:
        settingsConflict = true;
        message = '配置已被修改，未保存。当前输入已保留；重新读取会替换表单内容。';
        break;
      case 400:
        message = '配置未保存。请输入有效 IP 地址，或留空以清除覆盖。';
        break;
      case 503:
        message = settingsUnavailable;
        break;
      default:
        message = '保存请求失败，请重新读取以确认当前配置。';
    }
    $('settings-message').textContent = message;
  } catch {
    if (session === current) $('settings-message').textContent = '连接中断，请重新读取以确认是否保存。';
  } finally {
    if (session === current) {
      settingsBusy = false;
      settingsControls();
    }
  }
});
