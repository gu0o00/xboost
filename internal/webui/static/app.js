'use strict';

const $ = id => document.getElementById(id);
const darkMode = matchMedia('(prefers-color-scheme: dark)');
const syncTheme = () => { document.documentElement.dataset.bsTheme = darkMode.matches ? 'dark' : 'light'; };
syncTheme();
darkMode.addEventListener('change', syncTheme);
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
  resetSpeedtest(session);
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
  $('service-directory').replaceChildren();
  $('service-directory-message').textContent = '';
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
    name.className = 'small text-body-secondary';
    field.className = 'mb-0';
    if (target === 'counters') {
      name.classList.add('bg-body-tertiary', 'rounded-top', 'px-2', 'pt-2');
      field.classList.add('bg-body-tertiary', 'rounded-bottom', 'px-2', 'pb-2', 'fs-5', 'fw-semibold');
    } else {
      row.className = 'd-flex flex-wrap justify-content-between gap-2 py-2';
    }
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
    button.classList.toggle('active', active);
    if (active) button.setAttribute('aria-current', 'page');
    else button.removeAttribute('aria-current');
  }
  logGeneration++;
  queueLogs(0);
  showSpeedtestPage(name === 'speedtest');
  if (name === 'settings') {
    if (!settingsRevision) loadSettings();
    if (!$('service-directory').childElementCount) showServiceDirectory();
  }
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

function loadServiceCatalog(current) {
  current.serviceCatalog ??= (async () => {
    const response = await api('services', {}, current);
    if (!response.ok) throw new Error('service catalog unavailable');
    return response.json();
  })().catch(error => {
    current.serviceCatalog = null;
    throw error;
  });
  return current.serviceCatalog;
}

function serviceDomainDetails(service) {
  const details = document.createElement('details');
  details.className = 'service-guide';
  const summary = details.appendChild(document.createElement('summary'));
  summary.textContent = `${service.key} · ${service.label}`;
  const description = details.appendChild(document.createElement('p'));
  description.textContent = service.description;
  for (const [label, domains] of [
    ['下载映射域名', service.hosts],
    ['跳转别名（依配置）', service.redirect_hosts],
    ['屏蔽域名', service.blocked_hosts],
  ]) {
    if (!domains.length) continue;
    const heading = details.appendChild(document.createElement('h3'));
    heading.textContent = label;
    const list = details.appendChild(document.createElement('ul'));
    for (const domain of domains) {
      const item = list.appendChild(document.createElement('li'));
      item.textContent = domain;
    }
  }
  return details;
}

async function showServiceDirectory() {
  const current = session;
  if (!current) return;
  $('service-directory-message').textContent = '正在读取服务说明…';
  try {
    const catalog = await loadServiceCatalog(current);
    if (session !== current || $('service-directory').childElementCount) return;
    $('service-directory').replaceChildren(...catalog.services.map(serviceDomainDetails));
    $('service-directory-message').textContent = '';
  } catch {
    if (session === current) $('service-directory-message').textContent = '服务说明读取失败。';
  }
}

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

const speedtestRegions = {
  telecom: '电信', unicom: '联通', mobile: '移动', hk: '香港', tw: '台湾',
  jp: '日本', kr: '韩国', sg: '新加坡',
};
const speedtestStates = {
  running: '测速中', cancelling: '正在取消…', completed: '已完成', cancelled: '已取消', failed: '测速超时',
};
const speedtestErrors = {
  job_busy: '已有测速任务在运行，请等待或取消。', no_candidates: '此筛选条件下没有可测候选，请调整地区。',
  benchmark_unavailable: '此服务组暂无可用测试文件。', benchmark_failed: '无法读取测速候选，请检查服务器的 IP 库。',
  candidates_changed: '候选数量已变化，请重新核对后开始。',
  job_not_found: '该轮结果已被替换，请查看最近一轮。', job_not_running: '该轮测速已结束。',
  result_unusable: '该条结果不能应用。', config_conflict: '配置已变化，未应用。请重新选择结果并核对当前 IP。',
  config_unavailable: settingsUnavailable,
};

function speedtestView(current) {
  return current.speedtest ??= { job: null, catalog: null, ready: false, visit: 0 };
}

function speedtestActive(job) {
  return job?.state === 'running' || job?.state === 'cancelling';
}

function resetSpeedtest(current) {
  clearTimeout(current?.speedtest?.timer);
  clearTimeout(current?.speedtest?.ipRefreshTimer);
  $('ip-refresh-panel').hidden = true;
  $('ip-refresh-progress').hidden = true;
  $('ip-refresh-status').textContent = '';
  $('speedtest-refresh').disabled = false;
  $('speedtest-confirm').close();
  $('speedtest-start-dialog').close();
  $('speedtest-start-summary').textContent = '';
  $('speedtest-form').reset();
  $('speedtest-confirm-value').textContent = '';
  $('speedtest-results').replaceChildren();
  $('speedtest-domains').replaceChildren();
  $('speedtest-service').replaceChildren();
  $('speedtest-region').replaceChildren(new Option('全部', ''));
  $('speedtest-carrier').replaceChildren(new Option('全部', ''));
  $('speedtest-preview').textContent = '';
  $('speedtest-state').textContent = '暂无测速结果。';
  $('speedtest-message').textContent = '';
  $('speedtest-source').textContent = '';
  $('speedtest-result-table').hidden = true;
  $('speedtest-progress').hidden = true;
  $('speedtest-counts').textContent = '';
  $('speedtest-running').hidden = true;
  $('speedtest-active').replaceChildren();
  renderSpeedtestControls({});
}

function selectedSpeedtestService(view) {
  return view.catalog?.services.find(service => service.key === $('speedtest-service').value);
}

function renderSpeedtestControls(view) {
  const active = speedtestActive(view.job);
  for (const id of ['service', 'carrier', 'region', 'concurrency', 'timeout']) {
    $('speedtest-' + id).disabled = !view.catalog || active || !!view.busy;
  }
  $('speedtest-start').disabled = !view.ready || !view.candidates?.count || active || !!view.busy;
  $('speedtest-cancel').disabled = view.job?.state !== 'running' || !!view.busy;
  for (const button of $('speedtest-results').querySelectorAll('button')) button.disabled = !!view.busy;
}

function renderSpeedtestSelection(view) {
  const selected = selectedSpeedtestService(view);
  if (!selected) return;
  $('speedtest-source').textContent = selected.profile
    ? `${selected.description} 测速配置：${selected.profile}`
    : `${selected.description} 暂无可用测试文件，仍可在配置页手动设置 IP。`;
  $('speedtest-domains').replaceChildren(serviceDomainDetails(selected));
  renderSpeedtestControls(view);
}

function selectedSpeedtestFilters() {
  return Object.fromEntries(['service', 'carrier', 'region'].map(key => [key, $('speedtest-' + key).value]));
}

async function previewSpeedtestCandidates(current) {
  const view = speedtestView(current);
  const request = {};
  view.previewRequest = request;
  view.candidates = null;
  const output = $('speedtest-preview');
  renderSpeedtestControls(view);
  if (!selectedSpeedtestService(view)?.profile) {
    output.textContent = '';
    return;
  }
  output.textContent = '正在计算候选数量…';
  try {
    const response = await api('speedtests/candidates?' + new URLSearchParams(selectedSpeedtestFilters()), {}, current);
    if (!response.ok) throw new Error('preview unavailable');
    const preview = await response.json();
    if (session !== current || view.previewRequest !== request) return;
    view.candidates = preview;
    output.textContent = preview.count
      ? `符合条件：${number.format(preview.count)} 个 IP · 最多读取 ${number.format(preview.max_body_bytes / (2 ** 20))} MiB 响应体`
      : '没有符合条件的 IP，请调整运营商或地区。';
    renderSpeedtestControls(view);
  } catch {
    if (session === current && view.previewRequest === request) output.textContent = '无法读取候选，请重试。';
  }
}

async function showSpeedtestPage(show) {
  const current = session;
  if (!current) return;
  const view = speedtestView(current);
  view.visit++;
  clearTimeout(view.timer);
  clearTimeout(view.ipRefreshTimer);
  if (!show) {
    view.ipRefreshRead = null;
    return;
  }
  readIPRefresh(current);
  refreshSpeedtest(current);
  if (view.catalog) {
    previewSpeedtestCandidates(current);
    return;
  }
  try {
    const catalog = await loadServiceCatalog(current);
    if (session !== current || view.catalog) return;
    view.catalog = catalog;
    $('speedtest-service').replaceChildren(...catalog.services.map(service => new Option(`${service.key} · ${service.label}`, service.key)));
    $('speedtest-region').replaceChildren(new Option('全部', ''), ...catalog.regions.map(key => new Option(speedtestRegions[key] || key, key)));
    $('speedtest-carrier').replaceChildren(new Option('全部', ''), ...catalog.carriers.map(key => new Option(speedtestRegions[key] || key, key)));
    renderSpeedtestSelection(view);
    if (page === 'speedtest') previewSpeedtestCandidates(current);
  } catch {
    if (session === current && page === 'speedtest') $('speedtest-message').textContent = '服务说明读取失败，请切换页面后重试。';
  }
}

async function refreshSpeedtest(current) {
  const view = speedtestView(current);
  if (session !== current || page !== 'speedtest' || view.reading || view.busy) return;
  clearTimeout(view.timer);
  const sinceRead = performance.now() - (view.lastRead ?? -Infinity);
  if (sinceRead < 1000) {
    view.timer = setTimeout(() => refreshSpeedtest(current), 1000 - sinceRead);
    return;
  }
  view.lastRead = performance.now();
  const visit = view.visit;
  view.reading = true;
  try {
    const cursor = view.job ? '?' + new URLSearchParams({job_id: view.job.id, after: view.job.next_cursor}) : '';
    const response = await api('speedtests/current' + cursor, {}, current);
    if (!response.ok) throw new Error('status unavailable');
    const { job } = await response.json();
    if (session !== current || visit !== view.visit) return;
    view.ready = true;
    updateSpeedtestJob(view, job);
  } catch {
    if (session === current && visit === view.visit) {
      view.ready = false;
      $('speedtest-state').textContent = '无法读取测速状态，显示上次结果。';
      renderSpeedtestControls(view);
    }
  } finally {
    view.reading = false;
    if (session === current && page === 'speedtest' && !view.busy) {
      view.timer = setTimeout(() => refreshSpeedtest(current), visit !== view.visit ? 0 : 1000);
    }
  }
}

function updateSpeedtestJob(view, job) {
  const previous = view.job;
  const reset = previous?.id !== job?.id || job?.next_cursor < previous?.next_cursor;
  if (!view.rows || reset) view.rows = new Map();
  view.job = job;
  const state = job
    ? `${job.service} · ${speedtestStates[job.state]} · 共 ${job.total} 个 IP · ${job.concurrency} 并发 · 单 IP ${job.timeout_seconds} 秒`
    : '暂无测速结果。';
  if ($('speedtest-state').textContent !== state) $('speedtest-state').textContent = state;
  const progress = $('speedtest-progress');
  progress.hidden = !job;
  progress.max = job?.total || 1;
  progress.value = job?.completed || 0;
  $('speedtest-counts').textContent = job
    ? `已完成 ${job.completed} / ${job.total} · 排队 ${job.queued} · 进行中 ${job.active.length} · 成功 ${job.succeeded} · 失败 ${job.failed}${job.untested ? ` · 未完成 ${job.untested}` : ''}`
    : '';
  $('speedtest-running').hidden = !job?.active.length;
  $('speedtest-active').replaceChildren(...(job?.active || []).map(probe => {
    const item = document.createElement('li');
    item.className = 'badge text-bg-secondary font-monospace';
    item.textContent = probe.ip;
    return item;
  }));

  const added = [];
  for (const result of job?.results || []) {
    if (view.rows.has(result.id)) continue;
    view.rows.set(result.id, result);
    added.push(result);
  }
  const rank = job?.state === 'completed' && (reset || previous?.state !== 'completed' || added.length > 0);
  const ordered = rank ? [...view.rows.values()].sort((a, b) => (
    Number(!!a.error) - Number(!!b.error) || b.speed_mibps - a.speed_mibps || a.id - b.id
  )) : added;
  const rows = document.createDocumentFragment();
  for (const result of ordered) rows.append(speedtestResultElement(job, result));
  if (reset || rank) $('speedtest-results').replaceChildren(rows);
  else $('speedtest-results').append(rows);
  $('speedtest-result-table').hidden = view.rows.size === 0;
  renderSpeedtestControls(view);
}

function speedtestResultElement(job, result) {
  const row = document.createElement('tr');
  const display = value => value == null ? '—' : number.format(value);
  const outcome = result.error === 'timeout' ? '超时' : result.error ? '下载失败' : '成功';
  for (const value of [result.ip, result.location || '—', result.error ? '—' : display(result.speed_mibps),
    display(result.rtt_ms), display(result.ttl), display(result.bytes), outcome]) {
    row.insertCell().textContent = value;
  }
  const action = row.insertCell();
  if (job.state === 'completed' && !result.error) {
    const button = action.appendChild(document.createElement('button'));
    button.type = 'button';
    button.className = 'btn btn-outline-primary btn-sm';
    button.textContent = '应用';
    button.setAttribute('aria-label', `应用 ${result.ip} 到 ${job.service}`);
    button.addEventListener('click', () => previewSpeedtestApply(job, result));
  } else {
    action.textContent = '—';
  }
  return row;
}

async function speedtestAction(action) {
  if (!session) return;
  const current = session;
  const view = speedtestView(current);
  if (view.busy) return;
  view.busy = true;
  view.visit++;
  clearTimeout(view.timer);
  renderSpeedtestControls(view);
  $('speedtest-message').textContent = '';
  try {
    await action(current, view);
  } catch {
    if (session === current) $('speedtest-message').textContent = '请求失败，请重新读取以确认当前状态。';
  } finally {
    if (session === current) {
      view.busy = false;
      renderSpeedtestControls(view);
      refreshSpeedtest(current);
    }
  }
}

async function reportSpeedtestError(response, current) {
  const { error } = await response.json();
  if (session === current) $('speedtest-message').textContent = speedtestErrors[error] || '测速请求失败。';
  return error;
}

function markSettingsOutdated() {
  if (!settingsRevision) return;
  settingsConflict = true;
  $('settings-message').textContent = '配置已变化。当前输入已保留；重新读取会替换表单内容。';
  settingsControls();
}

function previewSpeedtestApply(job, result) {
  speedtestAction(async (current, view) => {
    const visit = view.visit;
    const response = await api('settings', {}, current);
    if (!response.ok) { await reportSpeedtestError(response, current); return; }
    const mapping = await response.json();
    if (session !== current || page !== 'speedtest' || visit !== view.visit || view.job?.id !== job.id) return;
    view.confirm = { job, result, revision: response.headers.get('ETag') };
    $('speedtest-confirm-value').textContent = `${job.service}：${mapping.service_ips[job.service] || '未设置显式 IP'} → ${result.ip}`;
    $('speedtest-confirm').showModal();
  });
}

for (const filter of ['service', 'carrier', 'region']) {
  $('speedtest-' + filter).addEventListener('change', () => {
    if (!session) return;
    if (filter === 'service') renderSpeedtestSelection(speedtestView(session));
    previewSpeedtestCandidates(session);
  });
}
function renderIPRefresh(status) {
  const progress = $('ip-refresh-progress');
  progress.hidden = !status.running && status.total === 0;
  progress.max = status.total || 1;
  if (status.running && !status.total) progress.removeAttribute('value');
  else progress.value = status.processed ?? 0;
  $('speedtest-refresh').disabled = status.running;
  $('ip-refresh-panel').hidden = !status.running && !status.total && !status.error;
  const state = status.running ? '正在更新' : status.error ? '更新失败' : status.failed ? '更新完成（部分失败）' : '更新完成';
  const counts = status.total ? ` · 已处理 ${status.processed} / ${status.total} · 成功 ${status.updated} · 失败 ${status.failed}` : '';
  const issue = status.error && !status.total ? '，请检查 IP 库目录权限或网络连接' : status.failed ? '；失败的列表保留原版本' : '';
  $('ip-refresh-status').textContent = state + counts + (status.file ? ` · 正在处理 ${status.file}` : '') + issue;
}

async function readIPRefresh(current) {
  const view = speedtestView(current);
  if (view.ipRefreshStarting || page !== 'speedtest') return;
  clearTimeout(view.ipRefreshTimer);
  const request = {};
  view.ipRefreshRead = request;
  const visible = () => session === current && page === 'speedtest' && view.ipRefreshRead === request;
  try {
    const response = await api('ip-refresh', {}, current);
    if (!response.ok) throw new Error('refresh status unavailable');
    const status = await response.json();
    if (!visible()) return;
    const finished = view.ipRefreshing && !status.running;
    view.ipRefreshing = status.running;
    renderIPRefresh(status);
    if (finished && view.catalog) previewSpeedtestCandidates(current);
  } catch {
    if (!visible()) return;
    $('ip-refresh-panel').hidden = false;
    $('ip-refresh-status').textContent = '暂时无法读取更新进度。';
  } finally {
    if (visible() && view.ipRefreshing) view.ipRefreshTimer = setTimeout(() => readIPRefresh(current), 1000);
  }
}

$('speedtest-refresh').addEventListener('click', async () => {
  const current = session;
  if (!current) return;
  const view = speedtestView(current);
  if (view.ipRefreshStarting || view.ipRefreshing) return;
  view.ipRefreshStarting = true;
  view.ipRefreshRead = null;
  clearTimeout(view.ipRefreshTimer);
  renderIPRefresh({running: true, total: 0});
  try {
    const response = await api('ip-refresh', {method: 'POST'}, current);
    if (response.status !== 202 && response.status !== 409) throw new Error('refresh start rejected');
    if (session === current) view.ipRefreshing = true;
  } catch {
    if (session === current) {
      renderIPRefresh({running: false, total: 0, error: 'refresh_failed'});
      $('ip-refresh-status').textContent = '未能确认更新已开始，请重试。';
    }
  } finally {
    view.ipRefreshStarting = false;
    if (session === current && view.ipRefreshing) readIPRefresh(current);
  }
});
$('speedtest-form').addEventListener('submit', event => {
  event.preventDefault();
  if (!session || $('speedtest-start').disabled) return;
  const view = speedtestView(session);
  const pending = {
    ...selectedSpeedtestFilters(), expected_count: view.candidates.count,
    concurrency: $('speedtest-concurrency').valueAsNumber, timeout_seconds: $('speedtest-timeout').valueAsNumber,
  };
  view.pendingStart = pending;
  $('speedtest-start-summary').textContent = `${pending.service} · ${pending.expected_count} 个 IP · ${pending.concurrency} 并发 · 单 IP ${pending.timeout_seconds} 秒 · 最多读取 ${number.format(view.candidates.max_body_bytes / (2 ** 20))} MiB 响应体`;
  $('speedtest-start-dialog').showModal();
});
$('speedtest-start-back').addEventListener('click', () => $('speedtest-start-dialog').close());
$('speedtest-start-confirm').addEventListener('click', () => {
  if (!session || !$('speedtest-start-dialog').open) return;
  const body = JSON.stringify(speedtestView(session).pendingStart);
  $('speedtest-start-dialog').close();
  speedtestAction(async (current, view) => {
    const response = await api('speedtests', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body }, current);
    if (!response.ok) {
      const error = await reportSpeedtestError(response, current);
      if (session === current && (error === 'candidates_changed' || error === 'no_candidates')) previewSpeedtestCandidates(current);
      return;
    }
    const { job } = await response.json();
    if (session === current) updateSpeedtestJob(view, job);
  });
});
$('speedtest-cancel').addEventListener('click', () => {
  speedtestAction(async (current, view) => {
    const response = await api('speedtests/' + encodeURIComponent(view.job.id), { method: 'DELETE' }, current);
    if (!response.ok) await reportSpeedtestError(response, current);
  });
});
$('speedtest-confirm-cancel').addEventListener('click', () => $('speedtest-confirm').close());
$('speedtest-confirm-apply').addEventListener('click', () => {
  const { job, result, revision } = speedtestView(session).confirm;
  $('speedtest-confirm').close();
  speedtestAction(async current => {
    const response = await api('speedtests/' + encodeURIComponent(job.id) + '/apply', {
      method: 'POST', headers: { 'Content-Type': 'application/json', 'If-Match': revision },
      body: JSON.stringify({ result_id: result.id }),
    }, current);
    if (response.status === 204) {
      $('speedtest-message').textContent = `已应用 ${result.ip} 到 ${job.service}，配置已热生效。`;
      markSettingsOutdated();
    } else if (await reportSpeedtestError(response, current) === 'config_conflict' && session === current) {
      markSettingsOutdated();
    }
  });
});
