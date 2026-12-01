const state = {
  token: localStorage.getItem('pa_token') || '',
  employee: JSON.parse(localStorage.getItem('pa_employee') || 'null'),
  allowedTabs: JSON.parse(localStorage.getItem('pa_allowed_tabs') || 'null'),
  defaultTab: localStorage.getItem('pa_default_tab') || '',
  settings: {
    arena_name: 'PlayArena Center',
    arena_address: '',
    arena_phone: '',
    arena_email: '',
    currency_code: 'INR',
    currency_symbol: '₹',
    walkin_pool_price_cents: 29900,
    walkin_kids_price_cents: 24900,
    walkin_both_price_cents: 44900,
    customer_email_enabled: true,
  },
  plansCache: [],
  zonesCache: [],
  membershipsCache: [],
  customersCache: [],
  employeesCache: [],
  auditCache: [],
  walkinCache: [],
  foodItemsCache: [],
  foodOrdersCache: [],
  foodMenuCat: '',
  wiFoodCat: '',
  wiFoodCart: {},
  cafeCart: {},
  partyFoodCart: {},
  partyAvailCache: null,
  partyBookingsCache: [],
  financeCache: null,
  financePeriod: 'daily',
  docs: { cust_photo: '', cust_aadhaar: '', emp_photo: '', emp_aadhaar: '' },
  captureTarget: '',
  captureStream: null,
  currentTab: 'dashboard',
  camStream: null,
  camTimer: null,
  lastScannedToken: '',
  lastScannedAt: 0,
};

function esc(val) {
  return String(val == null ? '' : val)
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;')
    .replace(/'/g, '&#39;');
}

function fmtMoney(cents) {
  const amount = Number(cents || 0) / 100;
  const code = state.settings.currency_code || 'INR';
  const sym = state.settings.currency_symbol || '₹';
  const locale = code === 'INR' ? 'en-IN' : 'en-US';
  const hasFraction = Math.round(Number(cents || 0)) % 100 !== 0;
  return sym + amount.toLocaleString(locale, {
    minimumFractionDigits: hasFraction ? 2 : 0,
    maximumFractionDigits: 2,
  });
}

function syncCurrencyLabels() {
  const sym = state.settings.currency_symbol || '₹';
  document.querySelectorAll('.currency-sym-label').forEach(el => { el.textContent = sym; });
  const brandEl = document.getElementById('sidebar-brand');
  const name = state.settings.arena_name || 'PlayArena';
  if (brandEl) brandEl.textContent = name;
  document.title = name + ' — Management Portal';
}

function facilityLabel(id) {
  if (id === 'both' || id === 'all') return 'All Facilities Combo';
  if (id === 'cafe') return '🍿 Food & Snacks Cafe';
  const parts = String(id || '').split(',').map(s => s.trim()).filter(Boolean);
  if (!parts.length) return '';
  return parts.map(part => {
    const z = (state.zonesCache || []).find(item => item.id === part);
    return z ? z.name : part.replace(/_/g, ' ');
  }).join(' + ');
}

function syncFacilitySelects(zones) {
  state.zonesCache = zones || [];
  const list = state.zonesCache;
  const openList = list.filter(z => z.status === 'open');
  const scannerList = list.filter(z => z.status !== 'closed' || (z.current_occupancy || 0) > 0);

  const fillSelect = (id, optsList, includeCombo, emptyLabel) => {
    const el = document.getElementById(id);
    if (!el) return;
    const prev = el.value;
    const opts = optsList.map(z => {
      const suffix = z.status !== 'open' ? ` (${z.status})` : '';
      return `<option value="${esc(z.id)}">${esc(z.name)}${esc(suffix)}</option>`;
    }).join('');
    const combo = includeCombo && optsList.length > 1
      ? '<option value="both">🌟 All Facilities Combo (Both)</option>'
      : '';
    if (!opts && !combo) {
      el.innerHTML = `<option value="" disabled selected>${esc(emptyLabel || 'No facilities available')}</option>`;
      return;
    }
    el.innerHTML = opts + combo;
    if (prev && Array.from(el.options).some(o => o.value === prev)) {
      el.value = prev;
    }
  };
  fillSelect('scan-zone', scannerList, false, 'No open gates available');
  fillSelect('wi-zone', openList, openList.length === list.length && list.length > 1, 'No open facilities available');
  fillSelect('mlog-zone', list, false, 'No facilities');
  fillSelect('mtask-zone', list, false, 'No facilities');

  const renderFacilityCheckboxes = (containerId, cbClass, onChangeAttr, emptyMsg) => {
    const box = document.getElementById(containerId);
    if (!box) return;
    const prevChecked = new Set(Array.from(box.querySelectorAll(`.${cbClass}:checked`)).map(cb => cb.value));
    const available = openList;
    box.innerHTML = available.length ? available.map((z, idx) => {
      const checked = prevChecked.size ? prevChecked.has(z.id) : idx === 0;
      return `
        <label style="display:inline-flex; align-items:center; gap:6px; margin:0; font-size:12px; font-weight:600; cursor:pointer; background:#fff; border:1px solid var(--border); border-radius:6px; padding:5px 9px;">
          <input type="checkbox" class="${cbClass}" value="${esc(z.id)}" ${checked ? 'checked' : ''} ${onChangeAttr ? `onchange="${onChangeAttr}"` : ''} style="width:auto;" />
          <span>${esc(z.name)}</span>
        </label>
      `;
    }).join('') : `<span style="font-size:12px; color:var(--muted);">${esc(emptyMsg)}</span>`;
  };
  renderFacilityCheckboxes('plan-zones-box', 'plan-zone-cb', '', 'No open facilities available to link.');
  renderFacilityCheckboxes('party-zones-box', 'party-zone-cb', 'checkPartyAvailabilityUI()', 'No open facilities available for parties.');
  renderFacilityCheckboxes('ppkg-zones-box', 'ppkg-zone-cb', '', 'No open facilities available.');
  if (typeof updateWalkInBillPreview === 'function') updateWalkInBillPreview();
}

async function loadZonesAndSyncSelects() {
  try {
    const zones = await api('/api/v1/zones');
    syncFacilitySelects(zones);
  } catch (_) {}
}

async function loadSettings() {
  try {
    const s = await api('/api/v1/settings');
    state.settings = s;
    syncCurrencyLabels();
  } catch (_) {}
}

function fmtTime(iso) {
  if (!iso) return '-';
  const d = new Date(iso);
  if (isNaN(d.getTime())) return iso;
  return d.toLocaleString([], { month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit' });
}

function fmtDate(iso) {
  if (!iso) return '-';
  const d = new Date(iso);
  if (isNaN(d.getTime())) return iso;
  return d.toLocaleDateString();
}

function showToast(msg) {
  const el = document.getElementById('toast');
  el.textContent = msg;
  el.classList.remove('hidden');
  clearTimeout(showToast._t);
  showToast._t = setTimeout(() => el.classList.add('hidden'), 3200);
}

function beep(success) {
  try {
    const Ctx = window.AudioContext || window.webkitAudioContext;
    if (!Ctx) return;
    const ctx = new Ctx();
    const osc = ctx.createOscillator();
    const gain = ctx.createGain();
    osc.connect(gain);
    gain.connect(ctx.destination);
    osc.type = success ? 'sine' : 'sawtooth';
    osc.frequency.value = success ? 880 : 220;
    gain.gain.value = 0.12;
    osc.start();
    setTimeout(() => { osc.stop(); ctx.close(); }, success ? 140 : 260);
  } catch (_) {}
}

async function api(path, opts = {}) {
  const headers = { 'Content-Type': 'application/json', ...(opts.headers || {}) };
  if (state.token) headers['Authorization'] = 'Bearer ' + state.token;
  const res = await fetch(path, { ...opts, headers });
  const data = await res.json().catch(() => ({}));
  if (res.status === 401) {
    logout();
    throw new Error(data.error || 'Session expired');
  }
  if (!res.ok) throw new Error(data.error || 'Request failed');
  return data;
}

function fillDemo(user, pass) {
  document.getElementById('login-username').value = user;
  document.getElementById('login-password').value = pass;
}

const ROLE_ACCESS = {
  admin: {
    tabs: ['dashboard', 'scanner', 'walkin', 'parties', 'food', 'customers', 'memberships', 'maintenance', 'finance', 'audit', 'admin'],
    defaultTab: 'dashboard',
  },
  front_desk: {
    tabs: ['dashboard', 'scanner', 'walkin', 'parties', 'food', 'customers', 'memberships'],
    defaultTab: 'dashboard',
  },
  maintenance: {
    tabs: ['dashboard', 'maintenance'],
    defaultTab: 'maintenance',
  },
  lifeguard: {
    tabs: ['dashboard', 'scanner'],
    defaultTab: 'scanner',
  },
  play_attendant: {
    tabs: ['dashboard', 'scanner'],
    defaultTab: 'scanner',
  },
};

function getRoleAccess() {
  const role = state.employee?.role || '';
  if (Array.isArray(state.allowedTabs) && state.allowedTabs.length) {
    return { tabs: state.allowedTabs, defaultTab: state.defaultTab || state.allowedTabs[0] };
  }
  return ROLE_ACCESS[role] || { tabs: ['dashboard'], defaultTab: 'dashboard' };
}

function canAccessTab(tab) {
  return getRoleAccess().tabs.includes(tab);
}

function applyRoleBasedUI() {
  const access = getRoleAccess();
  document.querySelectorAll('.nav-btn[data-tab]').forEach(btn => {
    const allowed = access.tabs.includes(btn.dataset.tab);
    btn.classList.toggle('hidden', !allowed);
  });
  const globalAudit = document.getElementById('global-audit-form');
  if (globalAudit) globalAudit.classList.toggle('hidden', !access.tabs.includes('audit'));
  const scannerLink = document.getElementById('topbar-scanner-link');
  if (scannerLink) scannerLink.classList.toggle('hidden', !access.tabs.includes('scanner'));
  const mobileLink = document.getElementById('topbar-mobile-link');
  if (mobileLink) mobileLink.classList.toggle('hidden', !access.tabs.includes('customers') && !access.tabs.includes('admin'));
}

function logout() {
  stopDesktopCamera();
  state.token = '';
  state.employee = null;
  state.allowedTabs = null;
  state.defaultTab = '';
  localStorage.removeItem('pa_token');
  localStorage.removeItem('pa_employee');
  localStorage.removeItem('pa_allowed_tabs');
  localStorage.removeItem('pa_default_tab');
  document.querySelectorAll('.tab-section').forEach(s => s.classList.add('hidden'));
  document.getElementById('app-view').classList.add('hidden');
  document.getElementById('login-view').classList.remove('hidden');
}

async function enterApp() {
  document.getElementById('login-view').classList.add('hidden');
  document.getElementById('app-view').classList.remove('hidden');
  document.getElementById('staff-name').textContent = state.employee.full_name;
  document.getElementById('staff-role').textContent = state.employee.role.replace('_', ' ');
  applyRoleBasedUI();
  await Promise.all([loadSettings(), loadZonesAndSyncSelects()]);
  switchTab(getRoleAccess().defaultTab);
}

const TAB_TITLES = {
  dashboard: 'Live Operations Dashboard',
  scanner: 'QR Gate Access Scanner',
  walkin: 'Walk-In Guest Entry & Billing',
  parties: 'Birthday Party Club Bookings',
  food: 'Popcorn, Snacks & Cool Drinks Menu',
  customers: 'Customer & Child Registration',
  memberships: 'Memberships & QR Passes',
  maintenance: 'Employee Maintenance Services',
  finance: 'Financial Audit (Daily / Weekly / Monthly / Yearly)',
  audit: 'Audit History & Instant Search',
  admin: 'Zones, Staff & Mobile Portal',
};

function switchTab(tab) {
  const access = getRoleAccess();
  if (!access.tabs.includes(tab)) {
    showToast(`Access restricted for ${(state.employee?.role || 'your').replace('_', ' ')} role`);
    tab = access.defaultTab;
  }
  if (tab !== 'scanner') stopDesktopCamera();
  state.currentTab = tab;
  document.querySelectorAll('.tab-section').forEach(s => s.classList.add('hidden'));
  document.getElementById('tab-' + tab).classList.remove('hidden');
  document.querySelectorAll('.nav-btn').forEach(b => b.classList.toggle('active', b.dataset.tab === tab));
  document.getElementById('page-title').textContent = TAB_TITLES[tab] || 'PlayArena';
  refreshCurrentTab();
  if (tab === 'scanner') {
    setTimeout(() => document.getElementById('scan-token-input')?.focus(), 100);
  }
}

function refreshCurrentTab() {
  switch (state.currentTab) {
    case 'dashboard': return loadDashboard();
    case 'scanner': return loadScannerRecent();
    case 'walkin': return loadWalkInsTab();
    case 'parties': return loadPartiesTab();
    case 'food': return loadFoodTab();
    case 'customers': return loadCustomers();
    case 'memberships': return loadMembershipsTab();
    case 'maintenance': return loadMaintenanceTab();
    case 'finance': return loadFinanceTab(state.financePeriod || 'daily');
    case 'audit': return loadAuditTab();
    case 'admin': return loadAdminTab();
  }
}

// --- DASHBOARD ---
async function loadDashboard() {
  try {
    const d = await api('/api/v1/dashboard');
    const poolSafety = d.latest_pool_log
      ? `<span class="badge ${d.latest_pool_log.safety_status === 'ok' ? 'badge-ok' : d.latest_pool_log.safety_status === 'attention' ? 'badge-warn' : 'badge-danger'}">${esc(d.latest_pool_log.safety_status)}</span>
         <div style="font-size:12px; color:var(--muted); margin-top:4px;">Cl: ${d.latest_pool_log.chlorine_ppm ?? '-'} ppm · pH: ${d.latest_pool_log.ph_level ?? '-'} · ${d.latest_pool_log.water_temp_c ?? '-'}°C</div>`
      : '<span class="badge badge-muted">No check yet</span>';

    document.getElementById('dash-kpis').innerHTML = `
      <div class="card"><div class="stat-label">Registered Members</div><div class="stat-value">${d.total_customers}</div></div>
      <div class="card"><div class="stat-label">Active Memberships</div><div class="stat-value">${d.active_memberships}</div></div>
      <div class="card"><div class="stat-label">Today's Check-Ins</div><div class="stat-value">${d.today_check_ins}</div></div>
      <div class="card"><div class="stat-label">Pool Water Safety</div><div style="margin-top:6px;">${poolSafety}</div></div>
    `;

    document.getElementById('dash-zones').innerHTML = (d.zones || []).map(z => {
      const pct = z.max_capacity > 0 ? Math.min(100, Math.round((z.current_occupancy / z.max_capacity) * 100)) : 0;
      const color = z.id === 'swimming_pool' ? 'var(--pool)' : 'var(--kids)';
      const badge = z.status === 'open' ? 'badge-ok' : z.status === 'maintenance' ? 'badge-warn' : 'badge-danger';
      return `
        <div class="card">
          <div class="card-title">
            <span>${z.id === 'swimming_pool' ? '🏊' : '🧸'} ${esc(z.name)}</span>
            <span class="badge ${badge}">${esc(z.status)}</span>
          </div>
          <div style="display:flex; justify-content:space-between; align-items:baseline;">
            <strong style="font-size:22px;">${z.current_occupancy} / ${z.max_capacity}</strong>
            <span style="font-size:12px; color:var(--muted);">${pct}% occupied · Ages ${z.min_age}-${z.max_age}</span>
          </div>
          <div class="progress-track"><div class="progress-fill" style="width:${pct}%; background:${color};"></div></div>
          <div style="font-size:12px; color:var(--muted);">${esc(z.description)}</div>
        </div>
      `;
    }).join('');

    const occ = d.active_occupants || [];
    const canGate = canAccessTab('scanner');
    document.getElementById('occ-count-badge').textContent = occ.length + ' inside';
    document.getElementById('dash-occupants-body').innerHTML = occ.length ? occ.map(o => `
      <tr>
        <td>
          <strong>${esc(o.customer_name)}</strong> ${o.is_minor ? '<span class="badge badge-info">Child</span>' : ''}
          ${o.medical_notes ? `<div style="font-size:11px; color:var(--danger);">⚠ ${esc(o.medical_notes)}</div>` : ''}
        </td>
        <td>${esc(o.zone_name)}</td>
        <td>${fmtTime(o.checked_in_at)}</td>
        <td>${canGate ? `<button class="btn btn-outline btn-sm" onclick="forceCheckOut('${esc(o.customer_id)}','${esc(o.zone_id)}')">Check Out</button>` : '<span class="badge badge-muted">View only</span>'}</td>
      </tr>
    `).join('') : '<tr><td colspan="4" style="color:var(--muted);">No guests currently checked in.</td></tr>';

    const logs = d.recent_access_logs || [];
    document.getElementById('dash-logs-body').innerHTML = logs.length ? logs.map(l => `
      <tr>
        <td>${fmtTime(l.created_at)}</td>
        <td><strong>${esc(l.customer_name)}</strong><div style="font-size:11px; color:var(--muted);">${esc(l.qr_token)}</div></td>
        <td>${esc(l.zone_name)}</td>
        <td>
          <span class="badge ${l.status === 'granted' ? 'badge-ok' : 'badge-danger'}">${esc(l.action)}</span>
          <div style="font-size:11px; color:var(--muted);">${esc(l.reason)}</div>
        </td>
      </tr>
    `).join('') : '<tr><td colspan="4" style="color:var(--muted);">No gate activity yet.</td></tr>';
  } catch (err) {
    showToast(err.message);
  }
}

async function forceCheckOut(customerId, zoneId) {
  try {
    await api('/api/v1/access/checkout', { method: 'POST', body: JSON.stringify({ customer_id: customerId, zone_id: zoneId }) });
    showToast('Checked out successfully');
    loadDashboard();
  } catch (err) { showToast(err.message); }
}

// --- QR SCANNER ---
async function submitScan(qrToken, mode) {
  const zone_id = document.getElementById('scan-zone').value;
  const action = document.getElementById('scan-action').value;
  try {
    const res = await api('/api/v1/access/scan', {
      method: 'POST',
      body: JSON.stringify({ qr_token: qrToken, zone_id, action, scanner_mode: mode }),
    });
    beep(res.allowed);
    renderScanResult(res);
    loadScannerRecent();
  } catch (err) {
    beep(false);
    showToast(err.message);
  }
}

function quickTestScan(token) {
  document.getElementById('scan-token-input').value = token;
  submitScan(token, 'usb_scanner');
}

function renderScanResult(res) {
  const box = document.getElementById('scan-result-panel');
  box.className = 'scan-result-box ' + (res.allowed ? 'granted' : 'denied');
  const cust = res.customer;
  const mem = res.membership;
  const medicalBanner = cust && cust.medical_notes
    ? `<div style="background:#fef3c7; color:#92400e; padding:8px 10px; border-radius:8px; font-size:13px; font-weight:700; margin-top:10px;">⚠ Medical / Allergy Note: ${esc(cust.medical_notes)}</div>`
    : '';
  const visitsInfo = mem
    ? (mem.remaining_visits < 0 ? 'Unlimited Visits' : `${mem.remaining_visits} visits remaining`)
    : '-';

  const photoEl = cust && cust.photo_data
    ? `<img src="${esc(cust.photo_data)}" alt="Member" style="width:64px; height:64px; border-radius:10px; object-fit:cover; border:2px solid #fff; box-shadow:0 2px 6px rgba(0,0,0,0.12);" />`
    : '';
  const aadhaarBadge = cust && (cust.aadhaar_copy_data || cust.aadhaar_number)
    ? `<span class="badge badge-ok">🪪 Aadhaar On File</span>`
    : `<span class="badge badge-warn">No Aadhaar Copy</span>`;

  box.innerHTML = `
    <div style="display:flex; justify-content:space-between; align-items:center;">
      <span class="badge ${res.allowed ? 'badge-ok' : 'badge-danger'}" style="font-size:13px; padding:5px 12px;">
        ${res.allowed ? '✅ ACCESS GRANTED' : '⛔ ACCESS DENIED'} (${esc(res.action_taken)})
      </span>
      <span style="font-size:13px; font-weight:700;">${esc(res.zone_name)}: ${res.current_occupancy} / ${res.MaxCapacity || res.max_capacity}</span>
    </div>
    <div style="display:flex; gap:12px; align-items:center; margin-top:12px;">
      ${photoEl}
      <div>
        <h2 style="margin:0 0 4px; font-size:20px;">${esc(res.message)}</h2>
        ${cust ? `<div style="font-size:14px;"><strong>Member:</strong> ${esc(cust.full_name)} (${esc(cust.phone)}) ${cust.is_minor ? '<span class="badge badge-info">Minor</span>' : ''} ${aadhaarBadge}</div>` : ''}
        ${mem ? `<div style="font-size:13px; color:#334155; margin-top:4px;"><strong>Plan:</strong> ${esc(mem.plan_name)} · <strong>${esc(visitsInfo)}</strong> · Valid until ${fmtDate(mem.end_date)}</div>` : ''}
      </div>
    </div>
    ${medicalBanner}
  `;
}

async function loadScannerRecent() {
  try {
    const logs = await api('/api/v1/access/logs?limit=10');
    document.getElementById('scanner-recent-body').innerHTML = logs.map(l => `
      <tr>
        <td>${fmtTime(l.created_at)}</td>
        <td>${esc(l.customer_name)}</td>
        <td>${esc(l.zone_name)}</td>
        <td><span class="badge ${l.status === 'granted' ? 'badge-ok' : 'badge-danger'}">${esc(l.action)}</span></td>
        <td>${esc(l.reason)}</td>
      </tr>
    `).join('') || '<tr><td colspan="5" style="color:var(--muted);">No scans recorded yet.</td></tr>';
  } catch (err) { showToast(err.message); }
}

async function startDesktopCamera() {
  if (!navigator.mediaDevices || !navigator.mediaDevices.getUserMedia) {
    showToast('Camera API unavailable in this browser context. Use HTTPS or localhost.');
    return;
  }
  try {
    const stream = await navigator.mediaDevices.getUserMedia({ video: { facingMode: 'environment' } });
    state.camStream = stream;
    const video = document.getElementById('desktop-video');
    const canvas = document.getElementById('desktop-canvas');
    const ctx = canvas.getContext('2d');
    video.srcObject = stream;
    await video.play();
    video.classList.remove('hidden');
    document.getElementById('cam-placeholder').classList.add('hidden');
    document.getElementById('btn-start-cam').classList.add('hidden');
    document.getElementById('btn-stop-cam').classList.remove('hidden');

    const detector = ('BarcodeDetector' in window) ? new window.BarcodeDetector({ formats: ['qr_code'] }) : null;
    state.camTimer = setInterval(async () => {
      if (!state.camStream || video.readyState < 2) return;
      let rawCode = '';
      try {
        if (detector) {
          const codes = await detector.detect(video);
          if (codes.length > 0) rawCode = codes[0].rawValue;
        } else if (window.jsQR) {
          canvas.width = video.videoWidth;
          canvas.height = video.videoHeight;
          ctx.drawImage(video, 0, 0, canvas.width, canvas.height);
          const img = ctx.getImageData(0, 0, canvas.width, canvas.height);
          const qr = window.jsQR(img.data, img.width, img.height, { inversionAttempts: 'dontInvert' });
          if (qr && qr.data) rawCode = qr.data;
        }
      } catch (_) {}
      if (rawCode) {
        const now = Date.now();
        if (rawCode === state.lastScannedToken && now - state.lastScannedAt < 3000) return;
        state.lastScannedToken = rawCode;
        state.lastScannedAt = now;
        submitScan(rawCode, 'webcam');
      }
    }, 200);
  } catch (err) {
    showToast('Could not open camera: ' + err.message);
  }
}

function stopDesktopCamera() {
  if (state.camTimer) { clearInterval(state.camTimer); state.camTimer = null; }
  if (state.camStream) {
    state.camStream.getTracks().forEach(t => t.stop());
    state.camStream = null;
  }
  const video = document.getElementById('desktop-video');
  if (video) video.classList.add('hidden');
  document.getElementById('cam-placeholder')?.classList.remove('hidden');
  document.getElementById('btn-start-cam')?.classList.remove('hidden');
  document.getElementById('btn-stop-cam')?.classList.add('hidden');
}

// --- PHOTO & AADHAAR SAFETY DOCUMENT HELPERS ---
const DOC_PREVIEW_IDS = {
  cust_photo: 'cust-photo-preview',
  cust_aadhaar: 'cust-aadhaar-preview',
  emp_photo: 'emp-photo-preview',
  emp_aadhaar: 'emp-aadhaar-preview',
};

function setDocPreview(slot, dataUrl) {
  state.docs[slot] = dataUrl || '';
  const el = document.getElementById(DOC_PREVIEW_IDS[slot]);
  if (!el) return;
  if (!dataUrl) {
    const isPhoto = slot.endsWith('_photo');
    el.innerHTML = `<div style="font-size:22px;">${isPhoto ? '👤' : '🪪'}</div><div>${isPhoto ? 'Photo Placeholder' : 'Aadhaar Card Placeholder'}</div>`;
    return;
  }
  if (dataUrl.startsWith('data:application/pdf')) {
    el.innerHTML = `<div style="font-size:22px;">📄</div><div style="font-weight:700; color:var(--primary);">PDF Attached</div>`;
  } else {
    el.innerHTML = `<img src="${esc(dataUrl)}" alt="Document Preview" />`;
  }
}

function clearDocSlot(slot) {
  setDocPreview(slot, '');
}

function compressImageDataUrl(dataUrl, maxDim = 680) {
  return new Promise((resolve) => {
    const img = new Image();
    img.onload = () => {
      let w = img.width;
      let h = img.height;
      if (w > maxDim || h > maxDim) {
        if (w >= h) { h = Math.round((h * maxDim) / w); w = maxDim; }
        else { w = Math.round((w * maxDim) / h); h = maxDim; }
      }
      const c = document.createElement('canvas');
      c.width = w;
      c.height = h;
      c.getContext('2d').drawImage(img, 0, 0, w, h);
      resolve(c.toDataURL('image/jpeg', 0.78));
    };
    img.onerror = () => resolve(dataUrl);
    img.src = dataUrl;
  });
}

function handleDocFile(input, slot) {
  const file = input.files && input.files[0];
  if (!file) return;
  if (file.size > 3 * 1024 * 1024) {
    showToast('File too large (max 3 MB)');
    input.value = '';
    return;
  }
  const reader = new FileReader();
  reader.onload = async () => {
    let result = reader.result;
    if (typeof result === 'string' && result.startsWith('data:image/')) {
      result = await compressImageDataUrl(result);
    }
    setDocPreview(slot, result);
    input.value = '';
  };
  reader.readAsDataURL(file);
}

async function openCaptureModal(slot, title) {
  if (!navigator.mediaDevices || !navigator.mediaDevices.getUserMedia) {
    showToast('Camera unavailable in this browser context. Please use Upload.');
    return;
  }
  state.captureTarget = slot;
  document.getElementById('capture-modal-title').textContent = title || 'Capture Photo';
  document.getElementById('capture-modal').classList.remove('hidden');
  try {
    const stream = await navigator.mediaDevices.getUserMedia({ video: { facingMode: slot.endsWith('_aadhaar') ? 'environment' : 'user' } });
    state.captureStream = stream;
    const video = document.getElementById('capture-video');
    video.srcObject = stream;
    await video.play();
  } catch (err) {
    closeCaptureModal();
    showToast('Could not access camera: ' + err.message);
  }
}

function takeSnapshot() {
  const video = document.getElementById('capture-video');
  if (!video || !video.videoWidth) return;
  const canvas = document.getElementById('capture-canvas');
  const maxDim = 680;
  let w = video.videoWidth;
  let h = video.videoHeight;
  if (w > maxDim || h > maxDim) {
    if (w >= h) { h = Math.round((h * maxDim) / w); w = maxDim; }
    else { w = Math.round((w * maxDim) / h); h = maxDim; }
  }
  canvas.width = w;
  canvas.height = h;
  canvas.getContext('2d').drawImage(video, 0, 0, w, h);
  const dataUrl = canvas.toDataURL('image/jpeg', 0.8);
  setDocPreview(state.captureTarget, dataUrl);
  closeCaptureModal();
  showToast('Captured and attached!');
}

function closeCaptureModal() {
  if (state.captureStream) {
    state.captureStream.getTracks().forEach(t => t.stop());
    state.captureStream = null;
  }
  document.getElementById('capture-modal').classList.add('hidden');
}

function viewSafetyDocs(kind, id) {
  const item = kind === 'employee'
    ? (state.employeesCache || []).find(e => e.id === id)
    : (state.customersCache || []).find(c => c.id === id);
  if (!item) return;
  document.getElementById('doc-modal-title').textContent = `Safety ID — ${item.full_name}`;
  const photoHTML = item.photo_data
    ? `<img src="${esc(item.photo_data)}" style="max-width:100%; max-height:220px; border-radius:10px; border:1px solid var(--border);" />`
    : `<div class="muted" style="color:var(--muted);">No photo uploaded yet.</div>`;
  let aadhaarHTML = `<div style="color:var(--muted);">No Aadhaar card copy uploaded yet.</div>`;
  if (item.aadhaar_copy_data) {
    if (item.aadhaar_copy_data.startsWith('data:application/pdf')) {
      aadhaarHTML = `<a class="btn btn-primary btn-sm" download="aadhaar_${esc(item.id)}.pdf" href="${esc(item.aadhaar_copy_data)}">Download Aadhaar PDF</a>`;
    } else {
      aadhaarHTML = `<img src="${esc(item.aadhaar_copy_data)}" style="max-width:100%; max-height:240px; border-radius:10px; border:1px solid var(--border);" />`;
    }
  }
  document.getElementById('doc-modal-body').innerHTML = `
    <div style="margin-bottom:12px;">
      <strong>Aadhaar Number:</strong> ${item.aadhaar_number ? `<code>${esc(item.aadhaar_number)}</code>` : '<span style="color:var(--muted);">Not entered</span>'}
    </div>
    <div class="grid grid-2">
      <div><label>Photo</label>${photoHTML}</div>
      <div><label>Aadhaar Card Copy</label>${aadhaarHTML}</div>
    </div>
  `;
  document.getElementById('doc-modal').classList.remove('hidden');
  if (typeof syncModalPrintState === 'function') syncModalPrintState();
}

function closeDocModal() {
  document.getElementById('doc-modal').classList.add('hidden');
  if (typeof syncModalPrintState === 'function') syncModalPrintState();
}

// --- CUSTOMERS ---
function resetCustomerForm() {
  document.getElementById('cust-edit-id').value = '';
  document.getElementById('customer-form').reset();
  document.getElementById('cust-waiver').checked = true;
  document.getElementById('cust-form-title').textContent = '📝 Register Member / Child';
  document.getElementById('cust-submit-btn').textContent = 'Register Member';
  document.getElementById('cust-cancel-btn').classList.add('hidden');
  setDocPreview('cust_photo', '');
  setDocPreview('cust_aadhaar', '');
}

function editCustomer(id) {
  const c = (state.customersCache || []).find(item => item.id === id);
  if (!c) return;
  document.getElementById('cust-edit-id').value = c.id;
  document.getElementById('cust-name').value = c.full_name || '';
  document.getElementById('cust-phone').value = c.phone || '';
  document.getElementById('cust-email').value = c.email || '';
  document.getElementById('cust-dob').value = c.date_of_birth || '';
  document.getElementById('cust-emg-name').value = c.emergency_contact_name || '';
  document.getElementById('cust-emg-phone').value = c.emergency_contact_phone || '';
  document.getElementById('cust-guardian').value = c.guardian_id || '';
  document.getElementById('cust-minor').checked = !!c.is_minor;
  document.getElementById('cust-aadhaar-num').value = c.aadhaar_number || '';
  document.getElementById('cust-medical').value = c.medical_notes || '';
  document.getElementById('cust-waiver').checked = !!c.waiver_signed;
  setDocPreview('cust_photo', c.photo_data || '');
  setDocPreview('cust_aadhaar', c.aadhaar_copy_data || '');
  document.getElementById('cust-form-title').textContent = '✏️ Edit Member Details';
  document.getElementById('cust-submit-btn').textContent = 'Save Member Changes';
  document.getElementById('cust-cancel-btn').classList.remove('hidden');
  document.getElementById('cust-name').focus();
}

async function loadCustomers() {
  try {
    const q = document.getElementById('cust-search')?.value || '';
    const list = await api('/api/v1/customers?q=' + encodeURIComponent(q));
    state.customersCache = list;
    const adults = list.filter(c => !c.is_minor);
    const guardianSel = document.getElementById('cust-guardian');
    if (guardianSel) {
      const prev = guardianSel.value;
      guardianSel.innerHTML = '<option value="">-- Adult / Independent Member --</option>' +
        adults.map(a => `<option value="${esc(a.id)}">${esc(a.full_name)} (${esc(a.phone)})</option>`).join('');
      guardianSel.value = prev;
    }

    document.getElementById('customers-body').innerHTML = list.map(c => {
      const avatar = c.photo_data
        ? `<img src="${esc(c.photo_data)}" class="avatar-thumb" alt="Photo" />`
        : `<span style="display:inline-flex;width:34px;height:34px;border-radius:50%;background:#e2e8f0;align-items:center;justify-content:center;font-size:14px;">👤</span>`;
      const hasAadhaar = !!(c.aadhaar_copy_data || c.aadhaar_number);
      return `
        <tr>
          <td>
            <div style="display:flex; align-items:center; gap:8px;">
              ${avatar}
              <div>
                <strong>${esc(c.full_name)}</strong>
                ${c.medical_notes ? `<div style="font-size:11px; color:var(--danger);">⚠ ${esc(c.medical_notes)}</div>` : ''}
              </div>
            </div>
          </td>
          <td>${esc(c.phone)}</td>
          <td>
            ${c.is_minor
              ? `<span class="badge badge-info">Child</span> <span style="font-size:11px; color:var(--muted);">${esc(c.guardian_name || 'Linked')}</span>`
              : '<span class="badge badge-muted">Adult</span>'}
            <div style="margin-top:3px;">
              <span class="badge ${hasAadhaar ? 'badge-ok' : 'badge-warn'}">${hasAadhaar ? '🪪 Aadhaar' : 'No ID'}</span>
            </div>
          </td>
          <td><span class="badge ${c.waiver_signed ? 'badge-ok' : 'badge-danger'}">${c.waiver_signed ? 'Signed' : 'Missing'}</span></td>
          <td style="white-space:nowrap;">
            <button class="btn btn-outline btn-sm" onclick="editCustomer('${esc(c.id)}')">Edit</button>
            <button class="btn btn-outline btn-sm" onclick="viewSafetyDocs('customer','${esc(c.id)}')">ID/Photo</button>
            <button class="btn btn-outline btn-sm" onclick="sendReceiptEmail('/api/v1/customers/${esc(c.id)}/email', '${esc(c.email || '')}')">📧 Email</button>
            ${canAccessTab('audit') ? `<button class="btn btn-outline btn-sm" onclick="auditFor('${esc(c.full_name)}')">History</button>` : ''}
            <button class="btn btn-primary btn-sm" onclick="jumpToMembership('${esc(c.id)}')">+ Pass</button>
            <button class="btn btn-danger btn-sm" onclick="deleteCustomer('${esc(c.id)}', '${esc(c.full_name)}')">Delete</button>
          </td>
        </tr>
      `;
    }).join('') || '<tr><td colspan="5" style="color:var(--muted);">No members found.</td></tr>';
  } catch (err) { showToast(err.message); }
}

async function deleteCustomer(id, name) {
  if (!confirm(`Delete member "${name || id}"? Any associated memberships for this member will also be removed.`)) return;
  try {
    await api('/api/v1/customers/' + encodeURIComponent(id), { method: 'DELETE' });
    showToast(`Member deleted: ${name || id}`);
    loadCustomers();
  } catch (err) { showToast(err.message); }
}

async function jumpToMembership(customerId) {
  switchTab('memberships');
  await loadMembershipsTab();
  document.getElementById('mem-customer').value = customerId;
}

// --- MEMBERSHIPS & QR PASSES ---
function formatPaymentMode(pm) {
  switch (String(pm || '').toLowerCase()) {
    case 'cash': return 'Cash';
    case 'upi': return 'UPI / QR Pay';
    case 'card': return 'Card';
    case 'bank_transfer': return 'Bank Transfer';
    case 'online': return 'Online';
    default: return String(pm || 'Cash').toUpperCase();
  }
}

function toggleMembershipCashBox() {
  const pm = document.getElementById('mem-payment')?.value;
  document.getElementById('mem-cash-wrap')?.classList.toggle('hidden', pm !== 'cash');
  updateMembershipPricePreview();
}

function updateMembershipPricePreview() {
  const planId = document.getElementById('mem-plan')?.value;
  const plan = (state.plansCache || []).find(p => p.id === planId);
  const pct = Math.min(100, Math.max(0, parseFloat(document.getElementById('mem-discount-pct')?.value || '0') || 0));
  const br = document.getElementById('mem-price-breakdown');
  const tot = document.getElementById('mem-price-total');
  const chgEl = document.getElementById('mem-cash-change');
  if (!plan || !br || !tot) {
    if (br) br.textContent = 'No active plans available for open facilities';
    if (tot) tot.textContent = fmtMoney(0);
    if (chgEl) chgEl.textContent = fmtMoney(0);
    return;
  }
  const discCents = Math.round(plan.price_cents * pct / 100);
  const finalCents = Math.max(0, plan.price_cents - discCents);
  br.textContent = pct > 0
    ? `${plan.name}: ${fmtMoney(plan.price_cents)} − ${pct}% (${fmtMoney(discCents)})`
    : `${plan.name} (${plan.duration_days} days)`;
  tot.textContent = fmtMoney(finalCents);

  if (chgEl && document.getElementById('mem-payment')?.value === 'cash') {
    const rawGiven = document.getElementById('mem-cash-given')?.value || '';
    if (rawGiven === '') {
      chgEl.style.color = '#15803d';
      chgEl.textContent = fmtMoney(0);
    } else {
      const givenCents = Math.round((parseFloat(rawGiven) || 0) * 100);
      if (givenCents < finalCents) {
        chgEl.style.color = 'var(--danger)';
        chgEl.textContent = `Short by ${fmtMoney(finalCents - givenCents)}`;
      } else {
        chgEl.style.color = '#15803d';
        chgEl.textContent = fmtMoney(givenCents - finalCents);
      }
    }
  }
}

async function loadMembershipsTab() {
  try {
    await loadZonesAndSyncSelects();
    const [customers, plans, memberships] = await Promise.all([
      api('/api/v1/customers'),
      api('/api/v1/plans'),
      api('/api/v1/memberships'),
    ]);
    state.plansCache = plans;
    state.membershipsCache = memberships;
    document.getElementById('mem-customer').innerHTML = customers.map(c =>
      `<option value="${esc(c.id)}">${esc(c.full_name)} (${esc(c.phone)})${c.is_minor ? ' [Child]' : ''}</option>`
    ).join('');
    document.getElementById('mem-plan').innerHTML = plans.length
      ? plans.map(p => `<option value="${esc(p.id)}">${esc(p.name)} — ${esc(facilityLabel(p.zone_access))} (${p.duration_days}d) — ${fmtMoney(p.price_cents)}</option>`).join('')
      : '<option value="" disabled selected>No active plans for open facilities</option>';
    updateMembershipPricePreview();

    document.getElementById('plans-body').innerHTML = plans.length ? plans.map(p => `
      <tr>
        <td><strong>${esc(p.name)}</strong><div style="font-size:11px; color:var(--muted);">${esc(p.description)}</div></td>
        <td><span class="badge badge-info">${esc(facilityLabel(p.zone_access))}</span></td>
        <td>${p.duration_days}d · ${p.plan_type === 'unlimited' ? 'Unlimited' : p.total_visits + ' visits'}</td>
        <td><strong>${fmtMoney(p.price_cents)}</strong></td>
      </tr>
    `).join('') : '<tr><td colspan="4" style="color:var(--muted);">No active plans linked to open facilities.</td></tr>';

    document.getElementById('memberships-body').innerHTML = memberships.map(m => {
      const isDisabled = m.status === 'disabled';
      const badge = m.status === 'active' ? 'badge-ok' : m.status === 'frozen' ? 'badge-warn' : 'badge-danger';
      return `
        <tr>
          <td><strong>${esc(m.customer_name)}</strong><div style="font-size:11px; color:var(--muted);">${esc(m.customer_phone)}</div></td>
          <td>${esc(m.plan_name)}<div style="font-size:11px; color:var(--muted);">${esc(facilityLabel(m.zone_access))}${isDisabled ? ' · Facility closed/removed' : ''}</div></td>
          <td><code>${esc(m.qr_token)}</code></td>
          <td>${fmtDate(m.end_date)}</td>
          <td>${m.remaining_visits < 0 ? 'Unlimited' : m.remaining_visits}</td>
          <td><span class="badge ${badge}">${esc(m.status)}</span></td>
          <td style="white-space:nowrap;">
            <button class="btn btn-primary btn-sm" onclick="openQRModal('${esc(m.qr_token)}','${esc(m.customer_name)}','${esc(m.plan_name)}')">QR Pass</button>
            <button class="btn btn-outline btn-sm" onclick="printMembershipBill('${esc(m.id)}')">🧾 Bill</button>
            ${isDisabled ? '' : `<button class="btn btn-outline btn-sm" onclick="renewMembership('${esc(m.id)}','${esc(m.plan_id)}')">Renew</button>`}
            <button class="btn btn-danger btn-sm" onclick="deleteMembership('${esc(m.id)}', '${esc(m.customer_name)}')">Delete</button>
          </td>
        </tr>
      `;
    }).join('');
  } catch (err) { showToast(err.message); }
}

async function deleteMembership(id, customerName) {
  if (!confirm(`Delete membership pass for "${customerName || id}"?`)) return;
  try {
    await api('/api/v1/memberships/' + encodeURIComponent(id), { method: 'DELETE' });
    showToast('Membership deleted');
    loadMembershipsTab();
  } catch (err) { showToast(err.message); }
}

function applySMTPPreset(host, port) {
  const hostEl = document.getElementById('set-smtp-host');
  const portEl = document.getElementById('set-smtp-port');
  if (hostEl) hostEl.value = host;
  if (portEl) portEl.value = String(port || 587);
  const fromEl = document.getElementById('set-smtp-from');
  const userEl = document.getElementById('set-smtp-user');
  const centerEmail = document.getElementById('set-arena-email')?.value.trim() || '';
  if (fromEl && !fromEl.value.trim() && centerEmail) fromEl.value = centerEmail;
  if (userEl && !userEl.value.trim() && centerEmail) userEl.value = centerEmail;
  showToast(`Applied ${host}:${port} preset — enter SMTP Username & Password/App Password, then click Send Test Email.`);
}

async function sendTestCustomerEmail() {
  const noteEl = document.getElementById('audit-email-status-note');
  let target = (
    document.getElementById('set-audit-email-to')?.value ||
    document.getElementById('set-arena-email')?.value ||
    ''
  ).trim();
  if (!target) {
    target = (prompt('Enter destination email address to send the test email to:') || '').trim();
    if (!target) return;
  }
  const payload = {
    email: target,
    smtp_host: document.getElementById('set-smtp-host')?.value.trim() || '',
    smtp_port: parseInt(document.getElementById('set-smtp-port')?.value || '587', 10) || 587,
    smtp_from: document.getElementById('set-smtp-from')?.value.trim() || '',
    smtp_username: document.getElementById('set-smtp-user')?.value.trim() || '',
    smtp_password: document.getElementById('set-smtp-pass')?.value || '',
  };
  if (noteEl) {
    noteEl.style.color = 'var(--muted)';
    noteEl.textContent = `Sending test email to ${target} via ${payload.smtp_host || '(saved host)'}:${payload.smtp_port}...`;
  }
  try {
    const res = await api('/api/v1/settings/test-email', {
      method: 'POST',
      body: JSON.stringify(payload),
    });
    if (noteEl) {
      noteEl.style.color = '#15803d';
      noteEl.textContent = `✅ ${res.status || ('Sent test email to ' + target)}`;
    }
    showToast(res.status || `Test email sent to ${target}`);
  } catch (err) {
    if (noteEl) {
      noteEl.style.color = 'var(--danger)';
      noteEl.textContent = `❌ Test email failed: ${err.message}`;
    }
    showToast(`Email failed: ${err.message}`);
  }
}

async function sendReceiptEmail(endpoint, defaultEmail) {
  let target = (defaultEmail || '').trim();
  if (!target) {
    target = (prompt('Enter recipient email address:') || '').trim();
    if (!target) return;
  }
  try {
    const res = await api(endpoint, { method: 'POST', body: JSON.stringify({ email: target }) });
    showToast(res.status || `Email sent to ${res.email || target}`);
  } catch (err) { showToast(`Email failed: ${err.message}`); }
}

function syncModalPrintState() {
  const docOpen = !document.getElementById('doc-modal')?.classList.contains('hidden');
  const qrOpen = !document.getElementById('qr-modal')?.classList.contains('hidden');
  document.body.classList.toggle('modal-open', docOpen || qrOpen);
}

async function printCurrentDocument() {
  syncModalPrintState();
  const visibleImgs = Array.from(document.querySelectorAll('.modal-backdrop:not(.hidden) img')).filter(img => img.getAttribute('src') && !img.complete);
  if (visibleImgs.length) {
    await Promise.race([
      Promise.all(visibleImgs.map(img => new Promise(res => {
        img.addEventListener('load', res, { once: true });
        img.addEventListener('error', res, { once: true });
      }))),
      new Promise(res => setTimeout(res, 1500)),
    ]);
  }
  window.print();
}

window.addEventListener('beforeprint', syncModalPrintState);
window.addEventListener('afterprint', syncModalPrintState);

function renderPrintableReceipt({ title, subtitle, billNumber, dateStr, lines, totalLabel, totalCents, qrToken, emailEndpoint, defaultEmail, emailStatus }) {
  const s = state.settings || {};
  const addrLine = s.arena_address ? `<div style="font-size:12px; color:#475569;">${esc(s.arena_address)}</div>` : '';
  const contactParts = [
    s.arena_phone ? `Tel: ${esc(s.arena_phone)}` : '',
    s.arena_email ? `Email: ${esc(s.arena_email)}` : '',
  ].filter(Boolean);
  const phoneLine = contactParts.length ? `<div style="font-size:12px; color:#475569;">${contactParts.join(' · ')}</div>` : '';
  const qrImg = qrToken ? `<div style="text-align:center; margin-top:10px;"><img src="/api/v1/passes/qr.png?token=${encodeURIComponent(qrToken)}" width="110" height="110" alt="QR" /></div>` : '';
  const emailBtn = emailEndpoint
    ? `<button type="button" class="btn btn-success btn-sm" onclick="sendReceiptEmail('${esc(emailEndpoint)}', '${esc(defaultEmail || '')}')">📧 Email Invoice</button>`
    : '';
  let emailBanner = '';
  if (emailStatus) {
    const isSent = String(emailStatus).startsWith('Sent');
    const bg = isSent ? '#f0fdf4' : '#fffbeb';
    const bd = isSent ? '#86efac' : '#fde68a';
    const fg = isSent ? '#166534' : '#92400e';
    const hint = !isSent && String(emailStatus).includes('SMTP not configured')
      ? ' — configure SMTP in Admin → Email Delivery'
      : '';
    emailBanner = `<div class="no-print" style="margin-top:10px; padding:8px 10px; border-radius:8px; border:1px solid ${bd}; background:${bg}; color:${fg}; font-size:12px;">${isSent ? '✅' : '⚠️'} Email: ${esc(emailStatus)}${esc(hint)}</div>`;
  }
  document.getElementById('doc-modal-title').textContent = title;
  document.getElementById('doc-modal-body').innerHTML = `
    <div id="printable-bill-area" style="border:1px solid var(--border); border-radius:10px; padding:18px; background:#fff;">
      <div style="text-align:center; border-bottom:1px dashed #cbd5e1; padding-bottom:10px; margin-bottom:10px;">
        <div style="font-size:19px; font-weight:800;">${esc(s.arena_name || 'PlayArena Center')}</div>
        ${addrLine}
        ${phoneLine}
        <div style="font-size:12px; color:var(--muted); margin-top:4px;">${esc(subtitle)} · ${esc(dateStr)}</div>
        <div style="font-family:monospace; font-weight:800; font-size:14px; margin-top:4px;">${esc(billNumber)}</div>
      </div>
      <div style="font-size:13px; display:grid; gap:6px;">
        ${lines.map(l => `<div>${l}</div>`).join('')}
        <div style="border-top:1px dashed #cbd5e1; padding-top:8px; margin-top:6px; display:flex; justify-content:space-between; font-size:16px;">
          <strong>${esc(totalLabel || 'TOTAL PAID')}</strong>
          <strong>${fmtMoney(totalCents)}</strong>
        </div>
      </div>
      ${qrImg}
    </div>
    ${emailBanner}
    <div class="no-print" style="margin-top:12px; display:flex; justify-content:flex-end; gap:8px;">
      ${emailBtn}
      <button type="button" class="btn btn-primary btn-sm" onclick="printCurrentDocument()">🖨️ Print Bill</button>
    </div>
  `;
  document.getElementById('doc-modal').classList.remove('hidden');
  syncModalPrintState();
}

function printMembershipBill(id, emailStatusOverride) {
  const m = (state.membershipsCache || []).find(item => item.id === id);
  if (!m) return;
  const lines = [
    `<strong>Member:</strong> ${esc(m.customer_name)} (${esc(m.customer_phone)})`,
    `<strong>Membership Plan:</strong> ${esc(m.plan_name)}`,
    `<strong>Facility Access:</strong> ${esc(facilityLabel(m.zone_access))}`,
    `<strong>Valid Period:</strong> ${fmtDate(m.start_date)} to ${fmtDate(m.end_date)}`,
    `<strong>Visits:</strong> ${m.remaining_visits < 0 ? 'Unlimited' : m.remaining_visits}`,
    `<strong>Mode of Payment:</strong> ${esc(formatPaymentMode(m.payment_method))}`,
  ];
  if (m.payment_method === 'cash' || m.cash_tendered_cents > 0) {
    const tend = m.cash_tendered_cents > 0 ? m.cash_tendered_cents : m.amount_paid_cents;
    lines.push(`<strong>Cash Given:</strong> ${fmtMoney(tend)} · <strong>Change Returned:</strong> ${fmtMoney(m.cash_change_cents || 0)}`);
  }
  if (m.discount_percent > 0) {
    lines.push(`<span style="color:#059669;"><strong>Discount Applied:</strong> ${m.discount_percent}%</span>`);
  }
  renderPrintableReceipt({
    title: `Membership Bill — ${m.qr_token}`,
    subtitle: 'Membership Tax Invoice / Receipt',
    billNumber: m.qr_token,
    dateStr: fmtTime(m.created_at),
    lines,
    totalLabel: 'TOTAL PAID',
    totalCents: m.amount_paid_cents,
    qrToken: m.qr_token,
    emailEndpoint: `/api/v1/memberships/${encodeURIComponent(m.id)}/email`,
    defaultEmail: m.customer_email || '',
    emailStatus: emailStatusOverride || m.email_status || '',
  });
}

function openQRModal(token, name, plan) {
  document.getElementById('qr-modal-name').textContent = name;
  document.getElementById('qr-modal-plan').textContent = plan;
  document.getElementById('qr-modal-token').textContent = token;
  document.getElementById('qr-modal-img').src = '/api/v1/passes/qr.png?token=' + encodeURIComponent(token);
  document.getElementById('qr-modal-mobile-link').href = '/mobile?qr=' + encodeURIComponent(token);
  document.getElementById('qr-modal').classList.remove('hidden');
  if (typeof syncModalPrintState === 'function') syncModalPrintState();
}

function closeQRModal() {
  document.getElementById('qr-modal').classList.add('hidden');
  if (typeof syncModalPrintState === 'function') syncModalPrintState();
}

async function renewMembership(id, planId) {
  try {
    const plan = (state.plansCache || []).find(p => p.id === planId);
    const days = plan ? (plan.duration_days || 30) : 30;
    const addVisits = plan && plan.plan_type !== 'unlimited' ? (plan.total_visits || 1) : 0;
    const amountCents = plan ? plan.price_cents : 0;
    const newEnd = new Date(Date.now() + days * 86400 * 1000).toISOString();
    await api(`/api/v1/memberships/${encodeURIComponent(id)}/renew`, {
      method: 'POST',
      body: JSON.stringify({ new_end_date: newEnd, add_visits: addVisits, amount_cents: amountCents, payment_method: 'upi' }),
    });
    showToast(`Membership renewed (+${days} days)`);
    loadMembershipsTab();
  } catch (err) { showToast(err.message); }
}

// --- MAINTENANCE ---
function toggleWaterFields() {
  const zone = document.getElementById('mlog-zone').value;
  const type = document.getElementById('mlog-type').value;
  const show = zone === 'swimming_pool' && type === 'pool_water_check';
  document.getElementById('water-chem-fields').classList.toggle('hidden', !show);
}

async function loadMaintenanceTab() {
  try {
    toggleWaterFields();
    const [tasks, logs, employees] = await Promise.all([
      api('/api/v1/maintenance/tasks'),
      api('/api/v1/maintenance/logs?limit=25'),
      api('/api/v1/employees'),
    ]);

    const openTasks = tasks.filter(t => t.status !== 'completed');
    document.getElementById('mlog-task').innerHTML = '<option value="">-- Ad-hoc Log --</option>' +
      openTasks.map(t => `<option value="${esc(t.id)}">[${esc(t.zone_name)}] ${esc(t.title)}</option>`).join('');
    document.getElementById('mtask-emp').innerHTML = '<option value="">-- Unassigned --</option>' +
      employees.map(e => `<option value="${esc(e.id)}">${esc(e.full_name)} (${esc(e.role)})</option>`).join('');

    document.getElementById('maint-tasks-body').innerHTML = tasks.map(t => {
      const pBadge = t.priority === 'critical' || t.priority === 'high' ? 'badge-danger' : t.priority === 'medium' ? 'badge-warn' : 'badge-muted';
      const sBadge = t.status === 'completed' ? 'badge-ok' : t.status === 'in_progress' ? 'badge-info' : 'badge-warn';
      return `
        <tr>
          <td><strong>${esc(t.title)}</strong><div style="font-size:11px; color:var(--muted);">${esc(t.description)}</div></td>
          <td>${esc(t.zone_name)}</td>
          <td>${esc(t.assigned_name)}</td>
          <td><span class="badge ${pBadge}">${esc(t.priority)}</span></td>
          <td><span class="badge ${sBadge}">${esc(t.status)}</span></td>
          <td>
            ${t.status !== 'completed' ? `<button class="btn btn-success btn-sm" onclick="setTaskStatus('${esc(t.id)}','completed')">Done</button>` : '✓'}
          </td>
        </tr>
      `;
    }).join('') || '<tr><td colspan="6" style="color:var(--muted);">No tasks yet.</td></tr>';

    document.getElementById('maint-logs-body').innerHTML = logs.map(l => {
      const badge = l.safety_status === 'ok' ? 'badge-ok' : l.safety_status === 'attention' ? 'badge-warn' : 'badge-danger';
      const chem = (l.chlorine_ppm != null || l.ph_level != null)
        ? `<div style="font-size:11px; color:#0369a1; font-weight:600;">Cl: ${l.chlorine_ppm ?? '-'} ppm · pH: ${l.ph_level ?? '-'} · Temp: ${l.water_temp_c ?? '-'}°C</div>`
        : '';
      return `
        <tr>
          <td>${fmtTime(l.created_at)}</td>
          <td>${esc(l.zone_name)}</td>
          <td><strong>${esc(l.log_type.replace(/_/g, ' '))}</strong>${chem}<div style="font-size:11px; color:var(--muted);">${esc(l.notes)}</div></td>
          <td>${esc(l.employee_name)}</td>
          <td><span class="badge ${badge}">${esc(l.safety_status)}</span></td>
        </tr>
      `;
    }).join('') || '<tr><td colspan="5" style="color:var(--muted);">No maintenance logs yet.</td></tr>';
  } catch (err) { showToast(err.message); }
}

async function setTaskStatus(id, status) {
  try {
    await api(`/api/v1/maintenance/tasks/${encodeURIComponent(id)}`, { method: 'PATCH', body: JSON.stringify({ status }) });
    showToast('Task updated');
    loadMaintenanceTab();
  } catch (err) { showToast(err.message); }
}

// --- WALK-IN GUESTS & BILLING ---
function initWalkInKidsInputs() {
  const container = document.getElementById('wi-kids-list');
  if (!container) return;
  if (container.children.length === 0) {
    addWalkInKidInput(true);
  }
  updateWalkInBillPreview();
}

function addWalkInKidInput(isFirst = false) {
  const container = document.getElementById('wi-kids-list');
  if (!container) return;
  const idx = container.children.length + 1;
  const row = document.createElement('div');
  row.style.cssText = 'display:flex; gap:6px; align-items:center;';
  row.innerHTML = `
    <input class="wi-kid-name" ${isFirst ? 'required' : ''} placeholder="Kid ${idx} Name${isFirst ? ' *' : ''}" oninput="syncWalkInKidsCount()" />
    ${isFirst ? '' : '<button type="button" class="btn btn-outline btn-sm" onclick="this.parentElement.remove(); syncWalkInKidsCount();">✕</button>'}
  `;
  container.appendChild(row);
  syncWalkInKidsCount();
}

function syncWalkInKidsCount() {
  const names = Array.from(document.querySelectorAll('.wi-kid-name')).map(el => el.value.trim()).filter(Boolean);
  const countEl = document.getElementById('wi-kids-count');
  if (countEl) {
    const minCount = Math.max(1, names.length);
    if (parseInt(countEl.value, 10) < minCount || document.activeElement?.classList?.contains('wi-kid-name')) {
      countEl.value = minCount;
    }
  }
  updateWalkInBillPreview();
}

function getWalkInUnitCents(zone) {
  if (zone === 'both' || zone === 'all') return state.settings.walkin_both_price_cents || 44900;
  const z = (state.zonesCache || []).find(item => item.id === zone);
  if (z && z.walkin_price_cents > 0) return z.walkin_price_cents;
  if (zone === 'swimming_pool') return state.settings.walkin_pool_price_cents || 29900;
  if (zone === 'kids_play') return state.settings.walkin_kids_price_cents || 24900;
  return 29900;
}

const FOOD_CAT_LABELS = {
  popcorn: '🍿 Popcorn',
  snacks: '🍟 Snacks',
  cool_drinks: '🥤 Cool Drinks',
  combo: '🎁 Combo',
  other: '🍽️ Other',
};

function foodCatLabel(cat) {
  return FOOD_CAT_LABELS[cat] || '🍽️ Other';
}

function summarizeFoodCart(cartMap) {
  const items = [];
  let totalCents = 0;
  let totalQty = 0;
  for (const [id, rawQty] of Object.entries(cartMap || {})) {
    const qty = parseInt(rawQty, 10) || 0;
    if (qty <= 0) continue;
    const item = (state.foodItemsCache || []).find(f => f.id === id);
    if (!item) continue;
    const lineTotal = item.price_cents * qty;
    totalCents += lineTotal;
    totalQty += qty;
    items.push({
      food_item_id: item.id,
      name: item.name,
      category: item.category,
      qty,
      unit_price_cents: item.price_cents,
      line_total_cents: lineTotal,
    });
  }
  return { items, totalCents, totalQty };
}

function updateCashChangeLabel(pmId, givenId, outId, totalCents) {
  const chgEl = document.getElementById(outId);
  if (!chgEl || document.getElementById(pmId)?.value !== 'cash') return;
  const rawGiven = document.getElementById(givenId)?.value || '';
  if (rawGiven === '') {
    chgEl.style.color = '#15803d';
    chgEl.textContent = fmtMoney(0);
    return;
  }
  const givenCents = Math.round((parseFloat(rawGiven) || 0) * 100);
  if (givenCents < totalCents) {
    chgEl.style.color = 'var(--danger)';
    chgEl.textContent = `Short by ${fmtMoney(totalCents - givenCents)}`;
  } else {
    chgEl.style.color = '#15803d';
    chgEl.textContent = fmtMoney(givenCents - totalCents);
  }
}

async function loadFoodItemsForUI(includeUnavailable = false) {
  try {
    const items = await api('/api/v1/food/items' + (includeUnavailable ? '?include_unavailable=true' : ''));
    state.foodItemsCache = items || [];
    return state.foodItemsCache;
  } catch (_) {
    return state.foodItemsCache || [];
  }
}

function filterWalkInFoodCat(cat) {
  state.wiFoodCat = cat || '';
  document.querySelectorAll('.wi-fcat-btn').forEach(b => {
    const active = (b.dataset.cat || '') === state.wiFoodCat;
    b.classList.toggle('btn-primary', active);
    b.classList.toggle('btn-outline', !active);
  });
  renderWalkInFoodPicker();
}

function renderMenuPickerGrid(boxId, items, cartMap, adjustFnName, emptyMsg) {
  const box = document.getElementById(boxId);
  if (!box) return;
  if (!items.length) {
    box.innerHTML = `<div style="font-size:12px; color:var(--muted); grid-column:1/-1;">${esc(emptyMsg)}</div>`;
    return;
  }
  box.innerHTML = items.map(it => {
    const qty = cartMap[it.id] || 0;
    const activeBorder = qty > 0 ? 'border-color:var(--primary); background:#eff6ff;' : 'background:#fff;';
    return `
      <div style="border:1px solid var(--border); ${activeBorder} border-radius:8px; padding:7px 9px; display:flex; justify-content:space-between; align-items:center; gap:6px;">
        <div style="min-width:0;">
          <div style="font-size:12px; font-weight:700; white-space:nowrap; overflow:hidden; text-overflow:ellipsis;" title="${esc(it.name)}">${esc(it.name)}</div>
          <div style="font-size:11px; color:var(--muted);">${esc(foodCatLabel(it.category))} · <strong>${fmtMoney(it.price_cents)}</strong></div>
        </div>
        <div style="display:flex; align-items:center; gap:4px; flex-shrink:0;">
          <button type="button" class="btn btn-outline btn-sm" style="padding:2px 7px;" onclick="${adjustFnName}('${esc(it.id)}', -1)">−</button>
          <span style="min-width:18px; text-align:center; font-size:12px; font-weight:700;">${qty}</span>
          <button type="button" class="btn btn-primary btn-sm" style="padding:2px 7px;" onclick="${adjustFnName}('${esc(it.id)}', 1)">+</button>
        </div>
      </div>
    `;
  }).join('');
}

function renderWalkInFoodPicker() {
  const cat = state.wiFoodCat || '';
  const items = (state.foodItemsCache || []).filter(it => it.available && (!cat || it.category === cat));
  renderMenuPickerGrid('wi-food-picker', items, state.wiFoodCart, 'adjustWalkInFoodQty', 'No items available in this category. Add menu items in Food & Snacks tab.');
}

function adjustWalkInFoodQty(itemId, delta) {
  const next = Math.max(0, (state.wiFoodCart[itemId] || 0) + delta);
  if (next === 0) delete state.wiFoodCart[itemId];
  else state.wiFoodCart[itemId] = next;
  renderWalkInFoodPicker();
  updateWalkInBillPreview();
}

function toggleWalkInCashBox() {
  const pm = document.getElementById('wi-payment')?.value;
  document.getElementById('wi-cash-wrap')?.classList.toggle('hidden', pm !== 'cash');
  updateWalkInBillPreview();
}

function updateWalkInBillPreview() {
  const zone = document.getElementById('wi-zone')?.value || '';
  const kidsCount = Math.max(1, parseInt(document.getElementById('wi-kids-count')?.value || '1', 10));
  const adultsCount = Math.max(0, parseInt(document.getElementById('wi-adults-count')?.value || '0', 10));
  const discountPct = Math.min(100, Math.max(0, parseFloat(document.getElementById('wi-discount')?.value || '0') || 0));
  const br = document.getElementById('wi-bill-breakdown');
  const tot = document.getElementById('wi-bill-total');
  const foodBadge = document.getElementById('wi-food-total-badge');
  const chgEl = document.getElementById('wi-cash-change');
  const foodSummary = summarizeFoodCart(state.wiFoodCart);
  if (foodBadge) {
    foodBadge.textContent = foodSummary.totalQty > 0
      ? `Food (${foodSummary.totalQty} items): ${fmtMoney(foodSummary.totalCents)}`
      : `Food: ${fmtMoney(0)}`;
  }
  if (!zone) {
    if (br) br.textContent = 'No open facilities available for walk-in entry.';
    if (tot) tot.textContent = fmtMoney(0);
    if (chgEl) chgEl.textContent = fmtMoney(0);
    return;
  }
  const unitCents = getWalkInUnitCents(zone);
  const guests = kidsCount + adultsCount;
  const subtotal = unitCents * guests;
  const discCents = Math.round(subtotal * discountPct / 100);
  const entryNet = Math.max(0, subtotal - discCents);
  const totalCents = entryNet + foodSummary.totalCents;

  let text = `${guests} guest(s) (${kidsCount} kids${adultsCount ? ` + ${adultsCount} adults` : ''}) × ${fmtMoney(unitCents)}${discountPct > 0 ? ` − ${discountPct}% (${fmtMoney(discCents)})` : ''}`;
  if (foodSummary.totalQty > 0) {
    text += ` + Food (${foodSummary.totalQty} items: ${fmtMoney(foodSummary.totalCents)})`;
  }
  if (br) br.textContent = text;
  if (tot) tot.textContent = fmtMoney(totalCents);
  updateCashChangeLabel('wi-payment', 'wi-cash-given', 'wi-cash-change', totalCents);
}

function localYYYYMMDD(d = new Date()) {
  const y = d.getFullYear();
  const m = String(d.getMonth() + 1).padStart(2, '0');
  const day = String(d.getDate()).padStart(2, '0');
  return `${y}-${m}-${day}`;
}

async function loadWalkInsTab() {
  try {
    const todayStr = localYYYYMMDD();
    const [, , , availToday] = await Promise.all([
      loadSettings(),
      loadZonesAndSyncSelects(),
      loadFoodItemsForUI(false),
      api('/api/v1/parties/availability?date=' + encodeURIComponent(todayStr)).catch(() => null),
    ]);
    const banner = document.getElementById('wi-party-block-banner');
    const submitBtn = document.getElementById('wi-submit-btn');
    if (availToday && availToday.walkin_blocked_today && (availToday.existing_bookings || []).length) {
      const b = availToday.existing_bookings[0];
      if (banner) {
        banner.innerHTML = `🚫 <strong>Walk-Ins Disabled Today (${esc(todayStr)}):</strong> Club reserved for Birthday Party <code>${esc(b.booking_number)}</code> (${esc(b.host_name)} · ${esc(facilityLabel(b.zone_access))}, ${esc(b.start_time)}–${esc(b.end_time)}).`;
        banner.classList.remove('hidden');
      }
      if (submitBtn) submitBtn.disabled = true;
    } else {
      if (banner) banner.classList.add('hidden');
      if (submitBtn) submitBtn.disabled = false;
    }
    initWalkInKidsInputs();
    renderWalkInFoodPicker();
    updateWalkInBillPreview();
    const st = document.getElementById('wi-filter-status')?.value || '';
    const list = await api('/api/v1/walkins?limit=100' + (st ? '&status=' + encodeURIComponent(st) : ''));
    state.walkinCache = list;
    document.getElementById('walkin-body').innerHTML = list.map(w => {
      const foodNote = (w.food_items || []).length
        ? `<div style="font-size:11px; color:#b45309;">🍿 ${(w.food_items || []).map(fi => `${fi.qty}x ${esc(fi.name)}`).join(', ')} (${fmtMoney(w.food_total_cents)})</div>`
        : '';
      return `
        <tr>
          <td><strong><code>${esc(w.bill_number)}</code></strong><div style="font-size:11px; color:var(--muted);">${fmtTime(w.checked_in_at)}</div></td>
          <td><strong>${esc(w.guardian_name)}</strong><div style="font-size:11px; color:var(--muted);">${esc(w.guardian_phone)}</div></td>
          <td><strong>${w.kids_count} kid(s)</strong><div style="font-size:11px; color:var(--muted);">${esc((w.kids_names || []).join(', '))}</div>${foodNote}</td>
          <td><span class="badge badge-info">${esc(facilityLabel(w.zone_access))}</span></td>
          <td><strong>${fmtMoney(w.total_cents)}</strong><div style="font-size:11px; color:var(--muted);">${esc(w.payment_method.toUpperCase())}${w.discount_percent > 0 ? ` · ${w.discount_percent}% off` : ''}</div></td>
          <td><span class="badge ${w.status === 'inside' ? 'badge-ok' : 'badge-muted'}">${esc(w.status)}</span></td>
          <td style="white-space:nowrap;">
            <button class="btn btn-outline btn-sm" onclick="printWalkInBill('${esc(w.id)}')">🧾 Bill</button>
            ${w.status === 'inside' ? `<button class="btn btn-primary btn-sm" onclick="checkOutWalkIn('${esc(w.id)}')">Check Out</button>` : ''}
          </td>
        </tr>
      `;
    }).join('') || '<tr><td colspan="7" style="color:var(--muted);">No walk-in entries recorded yet.</td></tr>';
  } catch (err) { showToast(err.message); }
}

async function checkOutWalkIn(id) {
  try {
    await api(`/api/v1/walkins/${encodeURIComponent(id)}/checkout`, { method: 'POST' });
    showToast('Walk-in guests checked out');
    loadWalkInsTab();
  } catch (err) { showToast(err.message); }
}

function showWalkInReceiptModal(w) {
  const guests = (w.kids_count || 0) + (w.adults_count || 0);
  const subtotal = (w.unit_price_cents || 0) * Math.max(1, guests);
  const foodItems = w.food_items || [];
  const foodLine = foodItems.length
    ? `<strong>Food &amp; Refreshments (${fmtMoney(w.food_total_cents)}):</strong> ${foodItems.map(fi => `${fi.qty}× ${esc(fi.name)} (${fmtMoney(fi.line_total_cents)})`).join(', ')}`
    : '';
  const lines = [
    `<strong>Guardian:</strong> ${esc(w.guardian_name)} (${esc(w.guardian_phone)})`,
    w.guardian_aadhaar ? `<strong>Guardian ID:</strong> <code>${esc(w.guardian_aadhaar)}</code>` : '',
    `<strong>Kids Attending (${w.kids_count}):</strong> ${esc((w.kids_names || []).join(', '))}`,
    w.adults_count ? `<strong>Adults Entering:</strong> ${w.adults_count}` : '',
    `<strong>Facility Access:</strong> ${esc(facilityLabel(w.zone_access))}`,
    `<strong>Entry Ticket:</strong> ${guests} × ${fmtMoney(w.unit_price_cents)} = ${fmtMoney(subtotal)}`,
    w.discount_cents > 0 ? `<span style="color:#059669;"><strong>Entry Discount (${w.discount_percent}%):</strong> −${fmtMoney(w.discount_cents)}</span>` : '',
    foodLine,
    `<strong>Mode of Payment:</strong> ${esc(formatPaymentMode(w.payment_method))}`,
    (w.payment_method === 'cash' || w.cash_tendered_cents > 0)
      ? `<strong>Cash Given:</strong> ${fmtMoney(w.cash_tendered_cents > 0 ? w.cash_tendered_cents : w.total_cents)} · <strong>Change Returned:</strong> ${fmtMoney(w.cash_change_cents || 0)}`
      : '',
  ].filter(Boolean);
  renderPrintableReceipt({
    title: `Walk-In Bill — ${w.bill_number}`,
    subtitle: 'Walk-In Entry & Cafe Receipt',
    billNumber: w.bill_number,
    dateStr: fmtTime(w.checked_in_at),
    lines,
    totalLabel: 'TOTAL PAID',
    totalCents: w.total_cents,
    emailEndpoint: `/api/v1/walkins/${encodeURIComponent(w.id)}/email`,
    defaultEmail: w.guardian_email || '',
    emailStatus: w.email_status || '',
  });
}

function printWalkInBill(id) {
  const w = (state.walkinCache || []).find(item => item.id === id);
  if (w) showWalkInReceiptModal(w);
}

// --- FOOD & SNACKS MENU + COUNTER ORDERS ---
function filterFoodMenuCat(cat) {
  state.foodMenuCat = cat || '';
  document.querySelectorAll('.food-cat-btn').forEach(b => {
    const active = (b.dataset.cat || '') === state.foodMenuCat;
    b.classList.toggle('btn-primary', active);
    b.classList.toggle('btn-outline', !active);
  });
  renderFoodMenu();
}

function renderFoodMenu() {
  const body = document.getElementById('food-menu-body');
  if (!body) return;
  const isAdmin = state.employee?.role === 'admin';
  const cat = state.foodMenuCat || '';
  const items = (state.foodItemsCache || []).filter(it => !cat || it.category === cat);
  body.innerHTML = items.map(it => `
    <tr>
      <td>
        <strong>${esc(it.name)}</strong>
        ${it.description ? `<div style="font-size:11px; color:var(--muted);">${esc(it.description)}</div>` : ''}
      </td>
      <td><span class="badge badge-info">${esc(foodCatLabel(it.category))}</span></td>
      <td><strong>${fmtMoney(it.price_cents)}</strong></td>
      <td><span class="badge ${it.available ? 'badge-ok' : 'badge-muted'}">${it.available ? 'Available' : 'Out of Stock'}</span></td>
      <td style="white-space:nowrap;">
        ${it.available ? `<button type="button" class="btn btn-primary btn-sm" onclick="addCafeCartItem('${esc(it.id)}', 1)">+ Order</button>` : ''}
        ${isAdmin ? `
          <button type="button" class="btn btn-outline btn-sm" onclick="editFoodItem('${esc(it.id)}')">Edit</button>
          <button type="button" class="btn btn-outline btn-sm" onclick="toggleFoodItemStock('${esc(it.id)}', ${!it.available})">${it.available ? 'Disable' : 'Enable'}</button>
          <button type="button" class="btn btn-danger btn-sm" onclick="deleteFoodItem('${esc(it.id)}', '${esc(it.name)}')">Delete</button>
        ` : ''}
      </td>
    </tr>
  `).join('') || '<tr><td colspan="5" style="color:var(--muted);">No menu items found.</td></tr>';
}

function addCafeCartItem(itemId, delta) {
  const next = Math.max(0, (state.cafeCart[itemId] || 0) + delta);
  if (next === 0) delete state.cafeCart[itemId];
  else state.cafeCart[itemId] = next;
  renderCafeCart();
}

function clearCafeCart() {
  state.cafeCart = {};
  renderCafeCart();
}

function renderCafeCart() {
  const el = document.getElementById('cafe-cart-list');
  if (!el) return;
  const summary = summarizeFoodCart(state.cafeCart);
  if (!summary.items.length) {
    el.innerHTML = '<div style="font-size:12px; color:var(--muted); padding:10px; border:1px dashed var(--border); border-radius:8px;">Click <strong>+ Order</strong> next to any Popcorn, Snack, or Cool Drink on the left to build a counter order.</div>';
  } else {
    el.innerHTML = summary.items.map(it => `
      <div style="display:flex; justify-content:space-between; align-items:center; gap:8px; padding:7px 10px; border:1px solid var(--border); border-radius:8px; margin-bottom:6px; background:var(--surface-alt);">
        <div>
          <strong style="font-size:13px;">${esc(it.name)}</strong>
          <div style="font-size:11px; color:var(--muted);">${fmtMoney(it.unit_price_cents)} × ${it.qty} = <strong>${fmtMoney(it.line_total_cents)}</strong></div>
        </div>
        <div style="display:flex; align-items:center; gap:4px;">
          <button type="button" class="btn btn-outline btn-sm" onclick="addCafeCartItem('${esc(it.food_item_id)}', -1)">−</button>
          <span style="min-width:20px; text-align:center; font-weight:700;">${it.qty}</span>
          <button type="button" class="btn btn-primary btn-sm" onclick="addCafeCartItem('${esc(it.food_item_id)}', 1)">+</button>
        </div>
      </div>
    `).join('');
  }
  updateCafeOrderPreview();
}

function toggleFoodOrderCashBox() {
  const pm = document.getElementById('fo-payment')?.value;
  document.getElementById('fo-cash-wrap')?.classList.toggle('hidden', pm !== 'cash');
  updateCafeOrderPreview();
}

function updateCafeOrderPreview() {
  const summary = summarizeFoodCart(state.cafeCart);
  const sumEl = document.getElementById('fo-summary-text');
  const totEl = document.getElementById('fo-total');
  if (sumEl) sumEl.textContent = `${summary.totalQty} item(s) selected`;
  if (totEl) totEl.textContent = fmtMoney(summary.totalCents);
  updateCashChangeLabel('fo-payment', 'fo-cash-given', 'fo-cash-change', summary.totalCents);
}

function editFoodItem(id) {
  const it = (state.foodItemsCache || []).find(f => f.id === id);
  if (!it) return;
  document.getElementById('food-edit-id').value = it.id;
  document.getElementById('food-name').value = it.name;
  document.getElementById('food-category').value = it.category || 'snacks';
  document.getElementById('food-price').value = (it.price_cents / 100);
  document.getElementById('food-desc').value = it.description || '';
  document.getElementById('food-available').checked = !!it.available;
  document.getElementById('food-form-title').textContent = `Edit Menu Item — ${it.name}`;
}

function resetFoodItemForm() {
  document.getElementById('food-edit-id').value = '';
  document.getElementById('food-item-form')?.reset();
  document.getElementById('food-available').checked = true;
  document.getElementById('food-form-title').textContent = '➕ Add / Edit Menu Item (Admin)';
}

async function toggleFoodItemStock(id, available) {
  const it = (state.foodItemsCache || []).find(f => f.id === id);
  if (!it) return;
  try {
    await api('/api/v1/food/items/' + encodeURIComponent(id), {
      method: 'PUT',
      body: JSON.stringify({ ...it, available }),
    });
    showToast(`${it.name} marked ${available ? 'Available' : 'Out of Stock'}`);
    loadFoodTab();
  } catch (err) { showToast(err.message); }
}

async function deleteFoodItem(id, name) {
  if (!confirm(`Remove "${name || id}" from Food & Snacks menu?`)) return;
  try {
    await api('/api/v1/food/items/' + encodeURIComponent(id), { method: 'DELETE' });
    delete state.cafeCart[id];
    delete state.wiFoodCart[id];
    showToast(`Removed menu item: ${name}`);
    loadFoodTab();
  } catch (err) { showToast(err.message); }
}

function showFoodOrderReceipt(o) {
  const itemsText = (o.items || []).map(it => `${it.qty}× ${esc(it.name)} (${fmtMoney(it.line_total_cents)})`).join('<br/>');
  const lines = [
    `<strong>Guest / Member:</strong> ${esc(o.customer_name)}${o.customer_phone ? ` (${esc(o.customer_phone)})` : ''}`,
    `<strong>Items Ordered:</strong><br/>${itemsText}`,
    `<strong>Mode of Payment:</strong> ${esc(formatPaymentMode(o.payment_method))}`,
    (o.payment_method === 'cash' || o.cash_tendered_cents > 0)
      ? `<strong>Cash Given:</strong> ${fmtMoney(o.cash_tendered_cents > 0 ? o.cash_tendered_cents : o.total_cents)} · <strong>Change Returned:</strong> ${fmtMoney(o.cash_change_cents || 0)}`
      : '',
    o.notes ? `<strong>Notes:</strong> ${esc(o.notes)}` : '',
  ].filter(Boolean);
  renderPrintableReceipt({
    title: `Cafe Bill — ${o.order_number}`,
    subtitle: 'Popcorn, Snacks & Cool Drinks Receipt',
    billNumber: o.order_number,
    dateStr: fmtTime(o.created_at),
    lines,
    totalLabel: 'TOTAL PAID',
    totalCents: o.total_cents,
  });
}

function printFoodOrderBill(id) {
  const o = (state.foodOrdersCache || []).find(item => item.id === id);
  if (o) showFoodOrderReceipt(o);
}

async function loadFoodTab() {
  try {
    await loadSettings();
    const isAdmin = state.employee?.role === 'admin';
    document.getElementById('food-admin-card')?.classList.toggle('hidden', !isAdmin);
    const [items, orders] = await Promise.all([
      loadFoodItemsForUI(true),
      api('/api/v1/food/orders?limit=50'),
    ]);
    state.foodOrdersCache = orders || [];
    renderFoodMenu();
    renderCafeCart();
    toggleFoodOrderCashBox();
    document.getElementById('food-orders-body').innerHTML = (state.foodOrdersCache || []).map(o => `
      <tr>
        <td><strong><code>${esc(o.order_number)}</code></strong><div style="font-size:11px; color:var(--muted);">${fmtTime(o.created_at)}</div></td>
        <td><strong>${esc(o.customer_name)}</strong>${o.customer_phone ? `<div style="font-size:11px; color:var(--muted);">${esc(o.customer_phone)}</div>` : ''}</td>
        <td style="font-size:12px;">${(o.items || []).map(it => `${it.qty}x ${esc(it.name)}`).join(', ')}</td>
        <td><strong>${fmtMoney(o.total_cents)}</strong><div style="font-size:11px; color:var(--muted);">${esc(o.payment_method.toUpperCase())}</div></td>
        <td><button type="button" class="btn btn-outline btn-sm" onclick="printFoodOrderBill('${esc(o.id)}')">🧾 Bill</button></td>
      </tr>
    `).join('') || '<tr><td colspan="5" style="color:var(--muted);">No counter food orders placed yet.</td></tr>';
  } catch (err) { showToast(err.message); }
}

// --- FINANCIAL AUDIT (DAILY / WEEKLY / MONTHLY / YEARLY + SALARIES & EXPENSES) ---
function toggleExpenseStaffField() {
  const cat = document.getElementById('exp-category')?.value;
  document.getElementById('exp-staff-wrap')?.classList.toggle('hidden', cat !== 'salary');
}

function applyEmployeeSalaryPreset() {
  const empId = document.getElementById('exp-employee')?.value;
  const emp = (state.employeesCache || []).find(e => e.id === empId);
  if (!emp) return;
  const monthLabel = new Date().toLocaleString([], { month: 'short', year: 'numeric' });
  document.getElementById('exp-title').value = `Salary (${monthLabel}) — ${emp.full_name}`;
  if (emp.monthly_salary_cents > 0) {
    document.getElementById('exp-amount').value = (emp.monthly_salary_cents / 100);
  }
}

function printFinancialBill(txId) {
  const tx = (state.financeCache?.transactions || []).find(item => item.id === txId);
  if (!tx) return;
  const lines = [
    `<strong>Guest / Member:</strong> ${esc(tx.customer_name)}${tx.customer_phone ? ` (${esc(tx.customer_phone)})` : ''}`,
    `<strong>Bill Type:</strong> ${esc(tx.source.replace(/_/g, ' ').toUpperCase())}`,
    `<strong>Facility:</strong> ${esc(facilityLabel(tx.zone_access))}`,
    tx.kids_count > 0 ? `<strong>Kids Count:</strong> ${tx.kids_count}` : '',
    tx.notes ? `<strong>Details:</strong> ${esc(tx.notes)}` : '',
    `<strong>Mode of Payment:</strong> ${esc(formatPaymentMode(tx.payment_method))}`,
    (tx.payment_method === 'cash' || tx.cash_tendered_cents > 0)
      ? `<strong>Cash Given:</strong> ${fmtMoney(tx.cash_tendered_cents > 0 ? tx.cash_tendered_cents : tx.amount_cents)} · <strong>Change Returned:</strong> ${fmtMoney(tx.cash_change_cents || 0)}`
      : '',
    `<strong>Collected By:</strong> ${esc(tx.created_by || '-')}`,
  ].filter(Boolean);
  const emailEndpoint = tx.reference_id && tx.source !== 'food_order'
    ? (tx.source === 'walkin'
      ? `/api/v1/walkins/${encodeURIComponent(tx.reference_id)}/email`
      : (tx.source === 'party_booking'
        ? `/api/v1/parties/${encodeURIComponent(tx.reference_id)}/email`
        : `/api/v1/memberships/${encodeURIComponent(tx.reference_id)}/email`))
    : '';
  renderPrintableReceipt({
    title: `Bill Receipt — ${tx.bill_number}`,
    subtitle: tx.source === 'food_order'
      ? 'Food & Refreshments Receipt'
      : (tx.source === 'party_booking'
        ? 'Birthday Party Booking Receipt'
        : (tx.source === 'walkin' ? 'Walk-In Entry Receipt' : 'Membership Payment Receipt')),
    billNumber: tx.bill_number,
    dateStr: fmtTime(tx.created_at),
    lines,
    totalLabel: 'TOTAL PAID',
    totalCents: tx.amount_cents,
    qrToken: (tx.source === 'membership' || tx.source === 'membership_renewal') ? tx.bill_number : '',
    emailEndpoint,
    defaultEmail: tx.customer_email || '',
  });
}

function printExpenseVoucher(expId) {
  const ex = (state.financeCache?.expenses || []).find(item => item.id === expId);
  if (!ex) return;
  const lines = [
    `<strong>Voucher Category:</strong> ${esc(ex.category.toUpperCase())}`,
    `<strong>Description:</strong> ${esc(ex.title)}`,
    ex.employee_name ? `<strong>Staff Member:</strong> ${esc(ex.employee_name)}` : '',
    `<strong>Expense Date:</strong> ${esc(ex.expense_date)}`,
    `<strong>Payment Mode:</strong> ${esc(ex.payment_method.replace(/_/g, ' ').toUpperCase())}`,
    ex.notes ? `<strong>Remarks:</strong> ${esc(ex.notes)}` : '',
    `<strong>Recorded By:</strong> ${esc(ex.created_by || '-')}`,
  ].filter(Boolean);
  renderPrintableReceipt({
    title: `Payment Voucher — ${ex.voucher_number}`,
    subtitle: ex.category === 'salary' ? 'Employee Salary Voucher' : 'Center Expense Voucher',
    billNumber: ex.voucher_number,
    dateStr: ex.expense_date,
    lines,
    totalLabel: 'AMOUNT PAID',
    totalCents: ex.amount_cents,
  });
}

async function deleteExpense(id) {
  try {
    await api('/api/v1/expenses/' + encodeURIComponent(id), { method: 'DELETE' });
    showToast('Expense voucher removed');
    loadFinanceTab(state.financePeriod);
  } catch (err) { showToast(err.message); }
}

async function loadFinanceTab(period) {
  state.financePeriod = period || state.financePeriod || 'daily';
  document.querySelectorAll('.fin-period-btn').forEach(b => {
    const active = b.dataset.period === state.financePeriod;
    b.classList.toggle('btn-primary', active);
    b.classList.toggle('btn-outline', !active);
  });
  document.getElementById('fin-period-label').textContent = state.financePeriod.charAt(0).toUpperCase() + state.financePeriod.slice(1);
  const expDateEl = document.getElementById('exp-date');
  if (expDateEl && !expDateEl.value) {
    expDateEl.value = new Date().toISOString().slice(0, 10);
  }
  toggleExpenseStaffField();

  try {
    const [rep, employees] = await Promise.all([
      api('/api/v1/finance/report?period=' + encodeURIComponent(state.financePeriod)),
      api('/api/v1/employees'),
    ]);
    state.financeCache = rep;
    state.employeesCache = employees;

    const empSel = document.getElementById('exp-employee');
    if (empSel) {
      const prev = empSel.value;
      empSel.innerHTML = '<option value="">-- Select Employee --</option>' +
        employees.map(e => `<option value="${esc(e.id)}">${esc(e.full_name)} (${esc(e.role)})${e.monthly_salary_cents > 0 ? ' — ' + fmtMoney(e.monthly_salary_cents) : ''}</option>`).join('');
      empSel.value = prev;
    }

    document.getElementById('fin-kpis').innerHTML = `
      <div class="card">
        <div class="stat-label">Daily (Today)</div>
        <div class="stat-value">${fmtMoney(rep.today_cents)}</div>
        <div style="font-size:12px; color:var(--muted); margin-top:4px;">${rep.today_count} bill(s) · Exp: ${fmtMoney(rep.today_expenses_cents)} · <strong>Net: ${fmtMoney(rep.today_net_cents)}</strong></div>
      </div>
      <div class="card">
        <div class="stat-label">Weekly (This Week)</div>
        <div class="stat-value">${fmtMoney(rep.week_cents)}</div>
        <div style="font-size:12px; color:var(--muted); margin-top:4px;">${rep.week_count} bill(s) · Exp: ${fmtMoney(rep.week_expenses_cents)} · <strong>Net: ${fmtMoney(rep.week_net_cents)}</strong></div>
      </div>
      <div class="card">
        <div class="stat-label">Monthly (This Month)</div>
        <div class="stat-value">${fmtMoney(rep.month_cents)}</div>
        <div style="font-size:12px; color:var(--muted); margin-top:4px;">${rep.month_count} bill(s) · Exp: ${fmtMoney(rep.month_expenses_cents)} · <strong>Net: ${fmtMoney(rep.month_net_cents)}</strong></div>
      </div>
      <div class="card">
        <div class="stat-label">Yearly (This Year)</div>
        <div class="stat-value">${fmtMoney(rep.year_cents)}</div>
        <div style="font-size:12px; color:var(--muted); margin-top:4px;">${rep.year_count} bill(s) · Exp: ${fmtMoney(rep.year_expenses_cents)} · <strong>Net: ${fmtMoney(rep.year_net_cents)}</strong></div>
      </div>
    `;

    document.getElementById('fin-buckets-body').innerHTML = (rep.buckets || []).map(b => `
      <tr>
        <td><strong>${esc(b.label)}</strong></td>
        <td>${fmtMoney(b.walkin_cents)} <span style="font-size:11px; color:var(--muted);">(${b.walkin_bills})</span></td>
        <td>${fmtMoney(b.membership_cents)} <span style="font-size:11px; color:var(--muted);">(${b.membership_bills})</span></td>
        <td>${fmtMoney(b.food_cents || 0)} <span style="font-size:11px; color:var(--muted);">(${b.food_bills || 0})</span></td>
        <td>${fmtMoney(b.party_cents || 0)} <span style="font-size:11px; color:var(--muted);">(${b.party_bills || 0})</span></td>
        <td><strong>${fmtMoney(b.total_cents)}</strong></td>
        <td style="color:var(--danger);">${fmtMoney(b.expenses_cents)}</td>
        <td><strong style="color:${b.net_cents >= 0 ? 'var(--ok)' : 'var(--danger)'};">${fmtMoney(b.net_cents)}</strong></td>
      </tr>
    `).join('') || '<tr><td colspan="8" style="color:var(--muted);">No records yet.</td></tr>';

    const zones = rep.by_zone || {};
    const pays = rep.by_payment_method || {};
    const expCats = rep.by_expense_category || {};
    const zoneRows = Object.keys(zones).length
      ? Object.keys(zones).map(k => `<div style="display:flex; justify-content:space-between; font-size:13px;"><span>${esc(facilityLabel(k))}</span><strong>${fmtMoney(zones[k])}</strong></div>`).join('')
      : '<div style="font-size:12px; color:var(--muted);">No facility revenue in selected period.</div>';
    const payRows = Object.keys(pays).length
      ? Object.keys(pays).map(k => `<div style="display:flex; justify-content:space-between; font-size:13px;"><span>${esc(k.toUpperCase())}</span><strong>${fmtMoney(pays[k])}</strong></div>`).join('')
      : '<div style="font-size:12px; color:var(--muted);">No payments in selected period.</div>';
    const expRows = Object.keys(expCats).length
      ? Object.keys(expCats).map(k => `<div style="display:flex; justify-content:space-between; font-size:13px;"><span>${esc(k.toUpperCase())}</span><strong style="color:var(--danger);">${fmtMoney(expCats[k])}</strong></div>`).join('')
      : '<div style="font-size:12px; color:var(--muted);">No expenses in selected period.</div>';

    document.getElementById('fin-breakdowns').innerHTML = `
      <div style="border:1px solid var(--border); border-radius:10px; padding:12px; background:var(--surface-alt);">
        <div style="font-size:12px; font-weight:700; color:var(--muted); margin-bottom:6px;">REVENUE BY FACILITY (${esc(state.financePeriod.toUpperCase())})</div>
        ${zoneRows}
      </div>
      <div style="border:1px solid var(--border); border-radius:10px; padding:12px; background:var(--surface-alt);">
        <div style="font-size:12px; font-weight:700; color:var(--muted); margin-bottom:6px;">BY PAYMENT METHOD (${esc(state.financePeriod.toUpperCase())})</div>
        ${payRows}
      </div>
      <div style="border:1px solid var(--border); border-radius:10px; padding:12px; background:var(--surface-alt);">
        <div style="font-size:12px; font-weight:700; color:var(--muted); margin-bottom:6px;">SALARIES &amp; EXPENSES (${esc(state.financePeriod.toUpperCase())})</div>
        ${expRows}
      </div>
    `;

    document.getElementById('fin-exp-body').innerHTML = (rep.expenses || []).map(ex => `
      <tr>
        <td style="white-space:nowrap;">${esc(ex.expense_date)}</td>
        <td><code>${esc(ex.voucher_number)}</code></td>
        <td><span class="badge ${ex.category === 'salary' ? 'badge-info' : 'badge-warn'}">${esc(ex.category)}</span> <strong>${esc(ex.title)}</strong></td>
        <td><strong style="color:var(--danger);">${fmtMoney(ex.amount_cents)}</strong></td>
        <td style="white-space:nowrap;">
          <button class="btn btn-outline btn-sm" onclick="printExpenseVoucher('${esc(ex.id)}')">🧾 Voucher</button>
          <button class="btn btn-outline btn-sm" onclick="deleteExpense('${esc(ex.id)}')">✕</button>
        </td>
      </tr>
    `).join('') || '<tr><td colspan="5" style="color:var(--muted);">No salaries or expenses recorded yet.</td></tr>';

    document.getElementById('fin-tx-body').innerHTML = (rep.transactions || []).map(tx => `
      <tr>
        <td style="white-space:nowrap;">${fmtTime(tx.created_at)}</td>
        <td><code>${esc(tx.bill_number)}</code></td>
        <td><span class="badge ${tx.source === 'walkin' ? 'badge-info' : 'badge-ok'}">${esc(tx.source.replace(/_/g, ' '))}</span></td>
        <td><strong>${esc(tx.customer_name)}</strong><div style="font-size:11px; color:var(--muted);">${esc(tx.customer_phone)}</div></td>
        <td>${esc(facilityLabel(tx.zone_access))}</td>
        <td>${tx.kids_count}</td>
        <td>${esc(tx.payment_method.toUpperCase())}</td>
        <td><strong>${fmtMoney(tx.amount_cents)}</strong></td>
        <td>${esc(tx.created_by)}</td>
        <td><button class="btn btn-outline btn-sm" onclick="printFinancialBill('${esc(tx.id)}')">🧾 Bill</button></td>
      </tr>
    `).join('') || '<tr><td colspan="10" style="color:var(--muted);">No financial transactions yet.</td></tr>';
  } catch (err) { showToast(err.message); }
}

function exportFinanceCSV() {
  const rep = state.financeCache;
  if (!rep || (!(rep.transactions || []).length && !(rep.expenses || []).length)) {
    showToast('No financial records to export');
    return;
  }
  const csvEsc = (v) => '"' + String(v == null ? '' : v).replace(/"/g, '""') + '"';
  const header = ['type', 'timestamp_or_date', 'bill_or_voucher', 'category_or_source', 'party_name', 'facility', 'payment_method', 'amount', 'currency', 'notes', 'recorded_by'];
  const revLines = (rep.transactions || []).map(t => [
    'REVENUE', t.created_at, t.bill_number, t.source, t.customer_name, facilityLabel(t.zone_access),
    t.payment_method, (Number(t.amount_cents || 0) / 100).toFixed(2), t.currency, t.notes, t.created_by
  ].map(csvEsc).join(','));
  const expLines = (rep.expenses || []).map(e => [
    'EXPENSE', e.expense_date, e.voucher_number, e.category, e.employee_name || e.title, '-',
    e.payment_method, (-Number(e.amount_cents || 0) / 100).toFixed(2), e.currency, e.notes || e.title, e.created_by
  ].map(csvEsc).join(','));
  const lines = [header.join(',')].concat(revLines, expLines);
  const blob = new Blob([lines.join('\n')], { type: 'text/csv;charset=utf-8;' });
  const a = document.createElement('a');
  a.href = URL.createObjectURL(blob);
  a.download = `playarena_financial_audit_${state.financePeriod}_${new Date().toISOString().slice(0, 10)}.csv`;
  a.click();
  URL.revokeObjectURL(a.href);
}

// --- AUDIT HISTORY ---
function debouncedAuditSearch() {
  clearTimeout(debouncedAuditSearch._t);
  debouncedAuditSearch._t = setTimeout(() => loadAuditTab(), 220);
}

function setAuditChip(entityType) {
  document.getElementById('audit-entity').value = entityType;
  loadAuditTab();
}

function resetAuditFilters() {
  document.getElementById('audit-q').value = '';
  document.getElementById('audit-entity').value = '';
  document.getElementById('audit-actor').value = '';
  document.getElementById('audit-from').value = '';
  document.getElementById('audit-to').value = '';
  loadAuditTab();
}

function auditFor(keyword) {
  if (!canAccessTab('audit')) {
    showToast('Audit History is restricted to Admin role');
    return;
  }
  switchTab('audit');
  document.getElementById('audit-entity').value = '';
  document.getElementById('audit-actor').value = '';
  document.getElementById('audit-q').value = keyword || '';
  loadAuditTab();
}

async function loadAuditTab() {
  try {
    const params = new URLSearchParams();
    const q = document.getElementById('audit-q')?.value.trim() || '';
    const et = document.getElementById('audit-entity')?.value || '';
    const actor = document.getElementById('audit-actor')?.value.trim() || '';
    const from = document.getElementById('audit-from')?.value || '';
    const to = document.getElementById('audit-to')?.value || '';
    const scope = document.getElementById('audit-scope')?.value || 'active';
    if (q) params.set('q', q);
    if (et) params.set('entity_type', et);
    if (actor) params.set('actor', actor);
    if (from) params.set('from', from);
    if (to) params.set('to', to);
    params.set('scope', scope);
    params.set('limit', '150');

    const [logs, stats] = await Promise.all([
      api('/api/v1/audit?' + params.toString()),
      api('/api/v1/audit/stats').catch(() => null),
    ]);
    state.auditCache = logs;
    document.getElementById('audit-count-badge').textContent = `${logs.length} records (${scope})`;
    const sumEl = document.getElementById('audit-stats-summary');
    if (sumEl && stats) {
      const expNote = stats.last_export_at ? ` · Last Zip Export: ${fmtTime(stats.last_export_at)}` : ' · Not exported yet';
      const mailNote = stats.last_email_status ? ` · Email: ${esc(stats.last_email_status)}` : '';
      sumEl.innerHTML = `<strong>Active (≤1 mo):</strong> ${stats.active_count} · <strong>Archived (&gt;1 mo):</strong> ${stats.archived_count} (Exported: ${stats.exported_archived_count})${expNote}${mailNote}`;
    }

    document.getElementById('audit-body').innerHTML = logs.map(a => {
      const badge = a.action.includes('denied') ? 'badge-danger'
        : a.action === 'create' || a.action.includes('granted') ? 'badge-ok'
        : a.action === 'login' ? 'badge-muted' : 'badge-info';
      return `
        <tr>
          <td style="white-space:nowrap;">${fmtTime(a.created_at)}</td>
          <td><strong>${esc(a.actor_username)}</strong><div style="font-size:11px; color:var(--muted);">${esc(a.actor_role || '-')}</div></td>
          <td><span class="badge ${badge}">${esc(a.action.replace(/_/g, ' '))}</span></td>
          <td><code>${esc(a.entity_type)}</code><div style="font-size:11px; color:var(--muted);">${esc(a.entity_id)}</div></td>
          <td>${esc(a.summary)}</td>
          <td><button class="btn btn-outline btn-sm" onclick="inspectAudit('${esc(a.id)}')">Details</button></td>
        </tr>
      `;
    }).join('') || '<tr><td colspan="6" style="color:var(--muted);">No matching audit records found.</td></tr>';
  } catch (err) { showToast(err.message); }
}

async function archiveOldAuditLogs() {
  try {
    const res = await api('/api/v1/audit/archive', { method: 'POST' });
    showToast(`Archived ${res.archived_count || 0} log(s) older than 1 month`);
    loadAuditTab();
  } catch (err) { showToast(err.message); }
}

async function exportAuditZip() {
  try {
    const scope = document.getElementById('audit-scope')?.value || 'archived';
    const exportScope = scope === 'active' ? 'all' : scope;
    const res = await fetch('/api/v1/audit/export-zip?scope=' + encodeURIComponent(exportScope), {
      headers: { Authorization: 'Bearer ' + state.token },
    });
    if (!res.ok) {
      const errData = await res.json().catch(() => ({}));
      throw new Error(errData.error || 'Failed to export zipped Excel');
    }
    const blob = await res.blob();
    const disp = res.headers.get('Content-Disposition') || '';
    const m = disp.match(/filename="?([^"]+)"?/i);
    const filename = m ? m[1] : `playarena_audit_${exportScope}.zip`;
    const a = document.createElement('a');
    a.href = URL.createObjectURL(blob);
    a.download = filename;
    a.click();
    URL.revokeObjectURL(a.href);
    showToast(`Downloaded ${filename} (archived logs marked exported)`);
    loadAuditTab();
  } catch (err) { showToast(err.message); }
}

async function cleanupExportedAuditLogs() {
  if (!confirm('Permanently delete old archived audit logs that have already been exported to zipped Excel?')) return;
  try {
    const res = await api('/api/v1/audit/cleanup', { method: 'POST' });
    showToast(`Cleaned up ${res.deleted_count || 0} exported old audit logs`);
    loadAuditTab();
  } catch (err) { showToast(err.message); }
}

async function sendAuditEmailNow() {
  try {
    const res = await api('/api/v1/audit/email-now', { method: 'POST' });
    showToast(`Sent zipped Excel report (${res.rows_count} rows) to ${res.recipient}`);
    if (state.currentTab === 'audit') loadAuditTab();
    if (state.currentTab === 'admin') loadAdminTab();
  } catch (err) { showToast(err.message); }
}

function inspectAudit(id) {
  const a = (state.auditCache || []).find(item => item.id === id);
  if (!a) return;
  let pretty = a.details_json || '{}';
  try { pretty = JSON.stringify(JSON.parse(pretty), null, 2); } catch (_) {}
  document.getElementById('doc-modal-title').textContent = `Audit Event — ${a.action}`;
  document.getElementById('doc-modal-body').innerHTML = `
    <div style="font-size:13px; margin-bottom:10px;">
      <div><strong>Summary:</strong> ${esc(a.summary)}</div>
      <div style="margin-top:4px;"><strong>Actor:</strong> ${esc(a.actor_username)} (${esc(a.actor_role || '-')}) · <strong>IP:</strong> <code>${esc(a.ip_address || '-')}</code></div>
      <div style="margin-top:4px;"><strong>Entity:</strong> <code>${esc(a.entity_type)}</code> / <code>${esc(a.entity_id)}</code> · <strong>Time:</strong> ${fmtTime(a.created_at)}</div>
    </div>
    <label>Structured Event Payload</label>
    <pre style="background:#0f172a; color:#e2e8f0; padding:12px; border-radius:8px; overflow:auto; font-size:12px; margin:0;">${esc(pretty)}</pre>
  `;
  document.getElementById('doc-modal').classList.remove('hidden');
}

function exportAuditCSV() {
  const rows = state.auditCache || [];
  if (!rows.length) { showToast('No audit rows to export'); return; }
  const csvEsc = (v) => '"' + String(v == null ? '' : v).replace(/"/g, '""') + '"';
  const header = ['timestamp', 'actor', 'role', 'action', 'entity_type', 'entity_id', 'summary', 'ip_address', 'details_json'];
  const lines = [header.join(',')].concat(rows.map(r => [
    r.created_at, r.actor_username, r.actor_role, r.action, r.entity_type, r.entity_id, r.summary, r.ip_address, r.details_json
  ].map(csvEsc).join(',')));
  const blob = new Blob([lines.join('\n')], { type: 'text/csv;charset=utf-8;' });
  const a = document.createElement('a');
  a.href = URL.createObjectURL(blob);
  a.download = `playarena_audit_${new Date().toISOString().slice(0, 10)}.csv`;
  a.click();
  URL.revokeObjectURL(a.href);
}

// --- ADMIN & CLOUD/MOBILE ---
function applyCurrencyPreset() {
  const val = document.getElementById('set-currency-preset').value;
  if (val === 'CUSTOM') return;
  const [code, sym] = val.split('|');
  document.getElementById('set-currency-code').value = code;
  document.getElementById('set-currency-symbol').value = sym;
}

function togglePlanVisitsField() {
  const type = document.getElementById('plan-type').value;
  const visitsInput = document.getElementById('plan-visits');
  if (type === 'unlimited') {
    visitsInput.value = 0;
    visitsInput.disabled = true;
  } else {
    visitsInput.disabled = false;
    if (parseInt(visitsInput.value, 10) <= 0) {
      visitsInput.value = type === 'day_pass' ? 1 : 10;
    }
  }
}

function resetPlanForm() {
  document.getElementById('plan-edit-id').value = '';
  document.getElementById('plan-form').reset();
  document.getElementById('plan-duration').value = 30;
  document.getElementById('plan-visits').value = 0;
  document.getElementById('plan-form-title').textContent = '➕ Add Membership Type';
  document.getElementById('plan-submit-btn').textContent = 'Add Membership Plan';
  document.getElementById('plan-cancel-btn').classList.add('hidden');
  const cbs = Array.from(document.querySelectorAll('#plan-zones-box .plan-zone-cb'));
  cbs.forEach((cb, i) => { cb.checked = i === 0; });
  togglePlanVisitsField();
}

function editPlan(id) {
  const p = (state.plansCache || []).find(item => item.id === id);
  if (!p) return;
  document.getElementById('plan-edit-id').value = p.id;
  document.getElementById('plan-name').value = p.name;
  const isAll = p.zone_access === 'both' || p.zone_access === 'all';
  const linked = new Set(String(p.zone_access || '').split(',').map(s => s.trim()).filter(Boolean));
  document.querySelectorAll('#plan-zones-box .plan-zone-cb').forEach(cb => {
    cb.checked = isAll || linked.has(cb.value);
  });
  document.getElementById('plan-type').value = p.plan_type;
  document.getElementById('plan-duration').value = p.duration_days;
  document.getElementById('plan-visits').value = p.total_visits;
  document.getElementById('plan-price').value = (Number(p.price_cents || 0) / 100).toString();
  document.getElementById('plan-desc').value = p.description || '';
  document.getElementById('plan-form-title').textContent = '✏️ Edit Membership Plan';
  document.getElementById('plan-submit-btn').textContent = 'Save Plan Changes';
  document.getElementById('plan-cancel-btn').classList.remove('hidden');
  togglePlanVisitsField();
  document.getElementById('plan-name').focus();
}

async function togglePlanActive(id, active) {
  try {
    await api(`/api/v1/plans/${encodeURIComponent(id)}`, {
      method: 'PATCH',
      body: JSON.stringify({ active }),
    });
    showToast(active ? 'Plan activated' : 'Plan deactivated');
    loadAdminTab();
  } catch (err) { showToast(err.message); }
}

async function deletePlan(id, name) {
  if (!confirm(`Delete membership plan "${name || id}"?`)) return;
  try {
    await api(`/api/v1/plans/${encodeURIComponent(id)}`, { method: 'DELETE' });
    showToast('Membership plan deleted');
    loadAdminTab();
  } catch (err) { showToast(err.message); }
}

async function loadAdminTab() {
  try {
    const base = window.location.origin;
    const mobileURL = base + '/mobile';
    const scannerURL = base + '/scanner';
    document.getElementById('mobile-url-link').textContent = mobileURL;
    document.getElementById('mobile-url-link').href = mobileURL;
    document.getElementById('scanner-url-link').textContent = scannerURL;
    document.getElementById('scanner-url-link').href = scannerURL;
    document.getElementById('mobile-portal-qr').src = '/api/v1/passes/qr.png?token=' + encodeURIComponent(mobileURL);

    const [settings, zones, plans, employees] = await Promise.all([
      api('/api/v1/settings'),
      api('/api/v1/zones'),
      api('/api/v1/plans?include_inactive=true'),
      api('/api/v1/employees'),
    ]);

    state.settings = settings;
    state.plansCache = plans;
    syncFacilitySelects(zones);
    syncCurrencyLabels();

    document.getElementById('set-arena-name').value = settings.arena_name || 'PlayArena';
    document.getElementById('set-arena-phone').value = settings.arena_phone || '';
    document.getElementById('set-arena-email').value = settings.arena_email || '';
    document.getElementById('set-arena-address').value = settings.arena_address || '';
    document.getElementById('set-currency-code').value = settings.currency_code || 'INR';
    document.getElementById('set-currency-symbol').value = settings.currency_symbol || '₹';
    document.getElementById('set-walkin-both').value = ((settings.walkin_both_price_cents || 44900) / 100);
    if (document.getElementById('set-party-both')) {
      document.getElementById('set-party-both').value = ((settings.party_both_price_cents || 899900) / 100);
    }
    renderAdminPartyPackages();
    const profFacEl = document.getElementById('profile-facilities-rates');
    if (profFacEl) {
      profFacEl.innerHTML = zones.length ? zones.map(z => {
        const badgeCls = z.status === 'open' ? 'badge-ok' : z.status === 'maintenance' ? 'badge-warn' : 'badge-danger';
        return `
          <div style="background:var(--surface-alt); border:1px solid var(--border); border-radius:8px; padding:8px;">
            <div style="display:flex; justify-content:space-between; align-items:center; gap:6px; margin-bottom:4px;">
              <strong style="font-size:12px;">${esc(z.name)}</strong>
              <span class="badge ${badgeCls}" style="font-size:10px;">${esc(z.status)}</span>
            </div>
            <input type="number" min="0" step="1" data-zone-rate="${esc(z.id)}" value="${((z.walkin_price_cents || 0) / 100)}" />
          </div>
        `;
      }).join('') : '<div style="font-size:12px; color:var(--muted);">No facilities added yet. Add one on the right.</div>';
    }
    const presetVal = `${settings.currency_code}|${settings.currency_symbol}`;
    const presetEl = document.getElementById('set-currency-preset');
    const hasOption = Array.from(presetEl.options).some(o => o.value === presetVal);
    presetEl.value = hasOption ? presetVal : 'CUSTOM';
    if (document.getElementById('set-customer-email-enabled')) {
      document.getElementById('set-customer-email-enabled').checked = settings.customer_email_enabled !== false;
    }
    if (document.getElementById('set-audit-email-enabled')) {
      document.getElementById('set-audit-email-enabled').checked = !!settings.audit_email_enabled;
      document.getElementById('set-audit-email-to').value = settings.audit_email_to || '';
      document.getElementById('set-audit-email-freq').value = settings.audit_email_frequency || 'weekly';
      document.getElementById('set-smtp-host').value = settings.smtp_host || '';
      document.getElementById('set-smtp-port').value = settings.smtp_port || 587;
      document.getElementById('set-smtp-from').value = settings.smtp_from || '';
      document.getElementById('set-smtp-user').value = settings.smtp_username || '';
      document.getElementById('set-smtp-pass').value = '';
      document.getElementById('set-smtp-pass').placeholder = settings.smtp_password_set
        ? 'Password saved (leave blank to keep)'
        : 'Enter SMTP password / app password';
      const stNote = document.getElementById('audit-email-status-note');
      if (stNote) {
        if (!String(settings.smtp_host || '').trim()) {
          stNote.style.color = '#b45309';
          stNote.textContent = '⚠️ SMTP Host is not configured — registration, invoice & audit emails are skipped until SMTP settings are saved.';
        } else {
          stNote.style.color = 'var(--muted)';
          stNote.textContent = settings.last_audit_email_sent_at
            ? `Last audit email: ${fmtTime(settings.last_audit_email_sent_at)} — ${settings.last_audit_email_status || ''}`
            : `SMTP ready (${settings.smtp_host}:${settings.smtp_port || 587}) — click "Send Test Email" to verify.`;
        }
      }
    }
    togglePlanVisitsField();

    document.getElementById('admin-plans-body').innerHTML = plans.map(p => `
      <tr>
        <td>
          <strong>${esc(p.name)}</strong>
          <div style="font-size:11px; color:var(--muted);">${esc(facilityLabel(p.zone_access))} · ${esc(p.description || '')}</div>
        </td>
        <td>${esc(p.plan_type.replace('_', ' '))} · ${p.duration_days}d${p.plan_type === 'unlimited' ? '' : ` (${p.total_visits} visits)`}</td>
        <td><strong>${fmtMoney(p.price_cents)}</strong></td>
        <td><span class="badge ${p.active ? 'badge-ok' : 'badge-muted'}">${p.active ? 'Active' : 'Disabled'}</span></td>
        <td style="white-space:nowrap;">
          <button class="btn btn-outline btn-sm" onclick="editPlan('${esc(p.id)}')">Edit</button>
          <button class="btn btn-outline btn-sm" onclick="togglePlanActive('${esc(p.id)}', ${!p.active})">${p.active ? 'Disable' : 'Enable'}</button>
          <button class="btn btn-danger btn-sm" onclick="deletePlan('${esc(p.id)}', '${esc(p.name)}')">Delete</button>
        </td>
      </tr>
    `).join('') || '<tr><td colspan="5" style="color:var(--muted);">No plans yet.</td></tr>';

    document.getElementById('admin-zones-list').innerHTML = zones.map(z => `
      <div style="border:1px solid var(--border); border-radius:10px; padding:12px; margin-bottom:10px;">
        <div style="display:flex; justify-content:space-between; align-items:center; margin-bottom:8px;">
          <span style="font-weight:700;">${esc(z.name)} <span style="font-size:11px; color:var(--muted); font-weight:400;">(${esc(z.id)})</span></span>
          <span style="font-size:12px; color:var(--muted);">Currently ${z.current_occupancy} inside</span>
        </div>
        <div class="form-row" style="margin-bottom:8px;">
          <div>
            <label>Facility Name</label>
            <input id="zname-${esc(z.id)}" type="text" value="${esc(z.name)}" />
          </div>
          <div>
            <label>Walk-In Rate (${esc(state.settings.currency_symbol || '₹')})</label>
            <input id="zprice-${esc(z.id)}" type="number" min="0" step="1" value="${((z.walkin_price_cents || 0) / 100)}" />
          </div>
          <div>
            <label>Birthday Party Rate (${esc(state.settings.currency_symbol || '₹')})</label>
            <input id="zpprice-${esc(z.id)}" type="number" min="0" step="1" value="${((z.party_price_cents || 499900) / 100)}" />
          </div>
        </div>
        <div class="form-row" style="margin-bottom:0;">
          <div>
            <label>Max Capacity</label>
            <input id="zcap-${esc(z.id)}" type="number" min="1" value="${z.max_capacity}" />
          </div>
          <div>
            <label>Status</label>
            <select id="zstat-${esc(z.id)}">
              <option value="open" ${z.status === 'open' ? 'selected' : ''}>Open</option>
              <option value="maintenance" ${z.status === 'maintenance' ? 'selected' : ''}>Maintenance</option>
              <option value="closed" ${z.status === 'closed' ? 'selected' : ''}>Closed</option>
            </select>
          </div>
          <div style="display:flex; align-items:flex-end; gap:8px;">
            <button class="btn btn-primary btn-sm" onclick="saveZone('${esc(z.id)}')">Save Facility</button>
            <button class="btn btn-danger btn-sm" onclick="deleteZone('${esc(z.id)}', '${esc(z.name)}')">Delete</button>
          </div>
        </div>
      </div>
    `).join('');

    state.employeesCache = employees;
    document.getElementById('employees-body').innerHTML = employees.map(e => {
      const avatar = e.photo_data
        ? `<img src="${esc(e.photo_data)}" class="avatar-thumb" alt="Photo" />`
        : `<span style="display:inline-flex;width:30px;height:30px;border-radius:50%;background:#e2e8f0;align-items:center;justify-content:center;font-size:12px;">👤</span>`;
      const hasAadhaar = !!(e.aadhaar_copy_data || e.aadhaar_number);
      return `
        <tr>
          <td>
            <div style="display:flex; align-items:center; gap:8px;">
              ${avatar}
              <div>
                <strong>${esc(e.full_name)}</strong>
                <div style="font-size:11px; color:var(--muted);"><code>${esc(e.username)}</code>${e.phone ? ' · ' + esc(e.phone) : ''}</div>
              </div>
            </div>
          </td>
          <td>
            <span class="badge badge-info">${esc(e.role)}</span>
            <div style="font-size:11px; color:var(--muted); margin-top:2px;">Salary: ${fmtMoney(e.monthly_salary_cents || 0)}/mo</div>
          </td>
          <td><span class="badge ${hasAadhaar ? 'badge-ok' : 'badge-warn'}">${hasAadhaar ? '🪪 Aadhaar' : 'No ID'}</span></td>
          <td><span class="badge ${e.active ? 'badge-ok' : 'badge-danger'}">${e.active ? 'Active' : 'Disabled'}</span></td>
          <td style="white-space:nowrap;">
            <button class="btn btn-outline btn-sm" onclick="editEmployee('${esc(e.id)}')">Edit</button>
            <button class="btn btn-outline btn-sm" onclick="viewSafetyDocs('employee','${esc(e.id)}')">ID/Photo</button>
            <button class="btn btn-outline btn-sm" onclick="auditFor('${esc(e.username)}')">History</button>
            <button class="btn btn-outline btn-sm" onclick="toggleEmployeeActive('${esc(e.id)}', ${!e.active})">${e.active ? 'Disable' : 'Enable'}</button>
          </td>
        </tr>
      `;
    }).join('');
  } catch (err) { showToast(err.message); }
}

function resetEmployeeForm() {
  document.getElementById('emp-edit-id').value = '';
  document.getElementById('employee-form').reset();
  document.getElementById('emp-salary').value = '20000';
  document.getElementById('emp-active').checked = true;
  document.getElementById('emp-pass').required = true;
  document.getElementById('emp-pass').placeholder = 'Minimum 6 chars';
  document.getElementById('emp-pass-hint').textContent = '*';
  document.getElementById('emp-form-title').textContent = '🧑‍💼 Add Staff Account (Admin Only)';
  document.getElementById('emp-submit-btn').textContent = 'Create Employee';
  document.getElementById('emp-cancel-btn').classList.add('hidden');
  setDocPreview('emp_photo', '');
  setDocPreview('emp_aadhaar', '');
}

function editEmployee(id) {
  const e = (state.employeesCache || []).find(item => item.id === id);
  if (!e) return;
  document.getElementById('emp-edit-id').value = e.id;
  document.getElementById('emp-username').value = e.username || '';
  document.getElementById('emp-fullname').value = e.full_name || '';
  document.getElementById('emp-phone').value = e.phone || '';
  document.getElementById('emp-email').value = e.email || '';
  document.getElementById('emp-role').value = e.role || 'front_desk';
  document.getElementById('emp-aadhaar-num').value = e.aadhaar_number || '';
  document.getElementById('emp-salary').value = ((e.monthly_salary_cents || 0) / 100);
  document.getElementById('emp-active').checked = !!e.active;
  document.getElementById('emp-pass').value = '';
  document.getElementById('emp-pass').required = false;
  document.getElementById('emp-pass').placeholder = 'Leave blank to keep current password';
  document.getElementById('emp-pass-hint').textContent = '(Optional)';
  setDocPreview('emp_photo', e.photo_data || '');
  setDocPreview('emp_aadhaar', e.aadhaar_copy_data || '');
  document.getElementById('emp-form-title').textContent = '✏️ Edit Staff Account';
  document.getElementById('emp-submit-btn').textContent = 'Save Staff Changes';
  document.getElementById('emp-cancel-btn').classList.remove('hidden');
  document.getElementById('emp-fullname').focus();
}

async function toggleEmployeeActive(id, active) {
  try {
    await api('/api/v1/employees/' + encodeURIComponent(id), {
      method: 'PATCH',
      body: JSON.stringify({ active }),
    });
    showToast(active ? 'Staff account enabled' : 'Staff account disabled');
    loadAdminTab();
  } catch (err) { showToast(err.message); }
}

async function saveZone(id) {
  try {
    const existing = (state.zonesCache || []).find(z => z.id === id) || {};
    const name = document.getElementById('zname-' + id).value.trim() || existing.name || id;
    const walkin_price_cents = Math.round((parseFloat(document.getElementById('zprice-' + id).value) || 0) * 100);
    const party_price_cents = Math.round((parseFloat(document.getElementById('zpprice-' + id)?.value || '0') || 0) * 100);
    const max_capacity = parseInt(document.getElementById('zcap-' + id).value, 10) || 40;
    const status = document.getElementById('zstat-' + id).value;
    await api('/api/v1/zones/' + encodeURIComponent(id), {
      method: 'PUT',
      body: JSON.stringify({
        name,
        description: existing.description || '',
        walkin_price_cents,
        party_price_cents,
        max_capacity,
        status,
      }),
    });
    showToast('Facility settings saved');
    loadAdminTab();
    loadZonesAndSyncSelects();
  } catch (err) { showToast(err.message); }
}

async function deleteZone(id, name) {
  if (!confirm(`Delete facility "${name || id}"? Walk-ins and QR access for this facility will no longer be available.`)) {
    return;
  }
  try {
    await api('/api/v1/zones/' + encodeURIComponent(id), { method: 'DELETE' });
    showToast(`Facility deleted: ${name || id}`);
    loadAdminTab();
    loadZonesAndSyncSelects();
  } catch (err) { showToast(err.message); }
}

// --- EVENT LISTENERS ---
document.getElementById('login-form').addEventListener('submit', async (e) => {
  e.preventDefault();
  const errEl = document.getElementById('login-error');
  errEl.classList.add('hidden');
  try {
    const res = await fetch('/api/v1/auth/login', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({
        username: document.getElementById('login-username').value.trim(),
        password: document.getElementById('login-password').value,
      }),
    });
    const data = await res.json();
    if (!res.ok) throw new Error(data.error || 'Login failed');
    state.token = data.token;
    state.employee = data.employee;
    state.allowedTabs = Array.isArray(data.allowed_tabs) ? data.allowed_tabs : null;
    state.defaultTab = data.default_tab || '';
    localStorage.setItem('pa_token', state.token);
    localStorage.setItem('pa_employee', JSON.stringify(state.employee));
    if (state.allowedTabs) {
      localStorage.setItem('pa_allowed_tabs', JSON.stringify(state.allowedTabs));
      localStorage.setItem('pa_default_tab', state.defaultTab);
    } else {
      localStorage.removeItem('pa_allowed_tabs');
      localStorage.removeItem('pa_default_tab');
    }
    enterApp();
  } catch (err) {
    errEl.textContent = err.message;
    errEl.classList.remove('hidden');
  }
});

document.getElementById('usb-scan-form').addEventListener('submit', (e) => {
  e.preventDefault();
  const input = document.getElementById('scan-token-input');
  const val = input.value.trim();
  if (!val) return;
  input.value = '';
  submitScan(val, 'usb_scanner');
});

document.getElementById('customer-form').addEventListener('submit', async (e) => {
  e.preventDefault();
  const editId = document.getElementById('cust-edit-id').value;
  const payload = {
    full_name: document.getElementById('cust-name').value.trim(),
    phone: document.getElementById('cust-phone').value.trim(),
    email: document.getElementById('cust-email').value.trim(),
    date_of_birth: document.getElementById('cust-dob').value,
    emergency_contact_name: document.getElementById('cust-emg-name').value.trim(),
    emergency_contact_phone: document.getElementById('cust-emg-phone').value.trim(),
    guardian_id: document.getElementById('cust-guardian').value,
    is_minor: document.getElementById('cust-minor').checked,
    aadhaar_number: document.getElementById('cust-aadhaar-num').value.trim(),
    photo_data: state.docs.cust_photo || '',
    aadhaar_copy_data: state.docs.cust_aadhaar || '',
    medical_notes: document.getElementById('cust-medical').value.trim(),
    waiver_signed: document.getElementById('cust-waiver').checked,
  };
  try {
    if (editId) {
      await api('/api/v1/customers/' + encodeURIComponent(editId), { method: 'PUT', body: JSON.stringify(payload) });
      showToast('Member details updated!');
    } else {
      const created = await api('/api/v1/customers', { method: 'POST', body: JSON.stringify(payload) });
      const mailNote = created.email_status ? ` · Email: ${created.email_status}` : '';
      showToast(`Member registered!${mailNote}`);
    }
    resetCustomerForm();
    loadCustomers();
  } catch (err) { showToast(err.message); }
});

document.getElementById('membership-form').addEventListener('submit', async (e) => {
  e.preventDefault();
  const discountPct = Math.min(100, Math.max(0, parseFloat(document.getElementById('mem-discount-pct')?.value || '0') || 0));
  const pm = document.getElementById('mem-payment').value;
  let cashTenderedCents = 0;
  if (pm === 'cash') {
    const rawGiven = document.getElementById('mem-cash-given')?.value || '';
    if (rawGiven !== '') {
      cashTenderedCents = Math.round((parseFloat(rawGiven) || 0) * 100);
    }
  }
  try {
    const created = await api('/api/v1/memberships', {
      method: 'POST',
      body: JSON.stringify({
        customer_id: document.getElementById('mem-customer').value,
        plan_id: document.getElementById('mem-plan').value,
        discount_percent: discountPct,
        payment_method: pm,
        cash_tendered_cents: cashTenderedCents,
      }),
    });
    document.getElementById('mem-discount-pct').value = '0';
    if (document.getElementById('mem-cash-given')) document.getElementById('mem-cash-given').value = '';
    toggleMembershipCashBox();
    const mailNote = created.email_status ? ` · Email: ${created.email_status}` : '';
    showToast((created.cash_change_cents > 0
      ? `Membership created! Change: ${fmtMoney(created.cash_change_cents)}`
      : 'Membership created & QR pass generated!') + mailNote);
    await loadMembershipsTab();
    printMembershipBill(created.id, created.email_status || '');
  } catch (err) { showToast(err.message); }
});

document.getElementById('maint-log-form').addEventListener('submit', async (e) => {
  e.preventDefault();
  const numOrNull = (id) => {
    const v = document.getElementById(id).value;
    return v === '' ? null : parseFloat(v);
  };
  try {
    await api('/api/v1/maintenance/logs', {
      method: 'POST',
      body: JSON.stringify({
        zone_id: document.getElementById('mlog-zone').value,
        log_type: document.getElementById('mlog-type').value,
        task_id: document.getElementById('mlog-task').value,
        safety_status: document.getElementById('mlog-status').value,
        chlorine_ppm: numOrNull('mlog-cl'),
        ph_level: numOrNull('mlog-ph'),
        water_temp_c: numOrNull('mlog-temp'),
        notes: document.getElementById('mlog-notes').value.trim(),
      }),
    });
    e.target.reset();
    showToast('Maintenance log saved!');
    loadMaintenanceTab();
  } catch (err) { showToast(err.message); }
});

document.getElementById('maint-task-form').addEventListener('submit', async (e) => {
  e.preventDefault();
  try {
    await api('/api/v1/maintenance/tasks', {
      method: 'POST',
      body: JSON.stringify({
        title: document.getElementById('mtask-title').value.trim(),
        zone_id: document.getElementById('mtask-zone').value,
        category: document.getElementById('mtask-cat').value,
        priority: document.getElementById('mtask-priority').value,
        assigned_to: document.getElementById('mtask-emp').value,
        description: document.getElementById('mtask-desc').value.trim(),
      }),
    });
    e.target.reset();
    showToast('Maintenance task created');
    loadMaintenanceTab();
  } catch (err) { showToast(err.message); }
});

document.getElementById('walkin-form').addEventListener('submit', async (e) => {
  e.preventDefault();
  const kidsNames = Array.from(document.querySelectorAll('.wi-kid-name')).map(el => el.value.trim()).filter(Boolean);
  if (kidsNames.length === 0) {
    showToast('Please enter at least 1 kid name');
    return;
  }
  const discountPct = Math.min(100, Math.max(0, parseFloat(document.getElementById('wi-discount').value || '0') || 0));
  const pm = document.getElementById('wi-payment').value;
  let cashTenderedCents = 0;
  if (pm === 'cash') {
    const rawGiven = document.getElementById('wi-cash-given')?.value || '';
    if (rawGiven !== '') {
      cashTenderedCents = Math.round((parseFloat(rawGiven) || 0) * 100);
    }
  }
  const foodSummary = summarizeFoodCart(state.wiFoodCart);
  try {
    const created = await api('/api/v1/walkins', {
      method: 'POST',
      body: JSON.stringify({
        guardian_name: document.getElementById('wi-guardian-name').value.trim(),
        guardian_phone: document.getElementById('wi-guardian-phone').value.trim(),
        guardian_email: document.getElementById('wi-guardian-email')?.value.trim() || '',
        guardian_aadhaar: document.getElementById('wi-guardian-aadhaar').value.trim(),
        kids_names: kidsNames,
        kids_count: parseInt(document.getElementById('wi-kids-count').value, 10) || kidsNames.length,
        adults_count: parseInt(document.getElementById('wi-adults-count').value, 10) || 0,
        zone_access: document.getElementById('wi-zone').value,
        discount_percent: discountPct,
        food_items: foodSummary.items,
        payment_method: pm,
        cash_tendered_cents: cashTenderedCents,
        waiver_signed: document.getElementById('wi-waiver').checked,
        notes: document.getElementById('wi-notes').value.trim(),
      }),
    });
    e.target.reset();
    state.wiFoodCart = {};
    document.getElementById('wi-waiver').checked = true;
    document.getElementById('wi-kids-list').innerHTML = '';
    initWalkInKidsInputs();
    renderWalkInFoodPicker();
    toggleWalkInCashBox();
    const mailNote = created.email_status ? ` · Email: ${created.email_status}` : '';
    showToast((created.cash_change_cents > 0
      ? `Bill ${created.bill_number} — Change: ${fmtMoney(created.cash_change_cents)}`
      : `Bill ${created.bill_number} generated!`) + mailNote);
    await loadWalkInsTab();
    showWalkInReceiptModal(created);
  } catch (err) { showToast(err.message); }
});

document.getElementById('food-item-form')?.addEventListener('submit', async (e) => {
  e.preventDefault();
  const editId = document.getElementById('food-edit-id').value;
  const payload = {
    name: document.getElementById('food-name').value.trim(),
    category: document.getElementById('food-category').value,
    price_cents: Math.round((parseFloat(document.getElementById('food-price').value) || 0) * 100),
    description: document.getElementById('food-desc').value.trim(),
    available: document.getElementById('food-available').checked,
  };
  try {
    if (editId) {
      await api('/api/v1/food/items/' + encodeURIComponent(editId), { method: 'PUT', body: JSON.stringify(payload) });
      showToast('Menu item updated!');
    } else {
      await api('/api/v1/food/items', { method: 'POST', body: JSON.stringify(payload) });
      showToast('Menu item added!');
    }
    resetFoodItemForm();
    loadFoodTab();
  } catch (err) { showToast(err.message); }
});

document.getElementById('food-order-form')?.addEventListener('submit', async (e) => {
  e.preventDefault();
  const summary = summarizeFoodCart(state.cafeCart);
  if (!summary.items.length) {
    showToast('Add at least 1 Popcorn, Snack, or Cool Drink item first');
    return;
  }
  const pm = document.getElementById('fo-payment').value;
  let cashTenderedCents = 0;
  if (pm === 'cash') {
    const rawGiven = document.getElementById('fo-cash-given')?.value || '';
    if (rawGiven !== '') {
      cashTenderedCents = Math.round((parseFloat(rawGiven) || 0) * 100);
    }
  }
  try {
    const created = await api('/api/v1/food/orders', {
      method: 'POST',
      body: JSON.stringify({
        customer_name: document.getElementById('fo-name').value.trim() || 'Counter Guest',
        customer_phone: document.getElementById('fo-phone').value.trim(),
        items: summary.items,
        payment_method: pm,
        cash_tendered_cents: cashTenderedCents,
        notes: document.getElementById('fo-notes').value.trim(),
      }),
    });
    e.target.reset();
    clearCafeCart();
    toggleFoodOrderCashBox();
    showToast(created.cash_change_cents > 0
      ? `Order ${created.order_number} — Change: ${fmtMoney(created.cash_change_cents)}`
      : `Order ${created.order_number} placed!`);
    await loadFoodTab();
    showFoodOrderReceipt(created);
  } catch (err) { showToast(err.message); }
});

document.getElementById('settings-form').addEventListener('submit', async (e) => {
  e.preventDefault();
  try {
    const rateInputs = Array.from(document.querySelectorAll('#profile-facilities-rates [data-zone-rate]'));
    const zoneUpdates = [];
    let kidsRateCents = state.settings.walkin_kids_price_cents || 24900;
    let poolRateCents = state.settings.walkin_pool_price_cents || 29900;
    for (const inp of rateInputs) {
      const zId = inp.dataset.zoneRate;
      const cents = Math.round((parseFloat(inp.value) || 0) * 100);
      if (zId === 'kids_play') kidsRateCents = cents;
      if (zId === 'swimming_pool') poolRateCents = cents;
      const existing = (state.zonesCache || []).find(z => z.id === zId);
      if (existing && existing.walkin_price_cents !== cents) {
        zoneUpdates.push(api('/api/v1/zones/' + encodeURIComponent(zId), {
          method: 'PUT',
          body: JSON.stringify({
            name: existing.name,
            description: existing.description || '',
            walkin_price_cents: cents,
            max_capacity: existing.max_capacity,
            status: existing.status,
          }),
        }));
      }
    }
    const updated = await api('/api/v1/settings', {
      method: 'PUT',
      body: JSON.stringify({
        ...state.settings,
        arena_name: document.getElementById('set-arena-name').value.trim(),
        arena_phone: document.getElementById('set-arena-phone').value.trim(),
        arena_email: document.getElementById('set-arena-email')?.value.trim() || '',
        arena_address: document.getElementById('set-arena-address').value.trim(),
        currency_code: document.getElementById('set-currency-code').value.trim().toUpperCase(),
        currency_symbol: document.getElementById('set-currency-symbol').value.trim(),
        walkin_kids_price_cents: kidsRateCents,
        walkin_pool_price_cents: poolRateCents,
        walkin_both_price_cents: Math.round((parseFloat(document.getElementById('set-walkin-both').value) || 0) * 100),
        party_both_price_cents: Math.round((parseFloat(document.getElementById('set-party-both')?.value || '8999') || 0) * 100),
      }),
    });
    if (zoneUpdates.length) await Promise.all(zoneUpdates);
    state.settings = updated;
    syncCurrencyLabels();
    showToast(`Settings saved (${updated.arena_name || 'PlayArena'} · ${updated.currency_code} ${updated.currency_symbol})`);
    loadAdminTab();
    loadZonesAndSyncSelects();
  } catch (err) { showToast(err.message); }
});

document.getElementById('set-smtp-user')?.addEventListener('change', (e) => {
  const email = (e.target.value || '').trim().toLowerCase();
  const hostEl = document.getElementById('set-smtp-host');
  const portEl = document.getElementById('set-smtp-port');
  const fromEl = document.getElementById('set-smtp-from');
  if (fromEl && !fromEl.value.trim() && email.includes('@')) fromEl.value = e.target.value.trim();
  if (hostEl && !hostEl.value.trim()) {
    if (email.endsWith('@gmail.com') || email.endsWith('@googlemail.com')) {
      hostEl.value = 'smtp.gmail.com';
      if (portEl) portEl.value = '587';
    } else if (email.endsWith('@outlook.com') || email.endsWith('@hotmail.com') || email.endsWith('@live.com')) {
      hostEl.value = 'smtp-mail.outlook.com';
      if (portEl) portEl.value = '587';
    } else if (email.endsWith('@zoho.com') || email.endsWith('@zoho.in')) {
      hostEl.value = 'smtp.zoho.com';
      if (portEl) portEl.value = '587';
    }
  }
});

document.getElementById('audit-email-form').addEventListener('submit', async (e) => {
  e.preventDefault();
  try {
    const payload = {
      ...state.settings,
      customer_email_enabled: !!document.getElementById('set-customer-email-enabled')?.checked,
      audit_email_enabled: document.getElementById('set-audit-email-enabled').checked,
      audit_email_to: document.getElementById('set-audit-email-to').value.trim(),
      audit_email_frequency: document.getElementById('set-audit-email-freq').value,
      smtp_host: document.getElementById('set-smtp-host').value.trim(),
      smtp_port: parseInt(document.getElementById('set-smtp-port').value, 10) || 587,
      smtp_from: document.getElementById('set-smtp-from').value.trim(),
      smtp_username: document.getElementById('set-smtp-user').value.trim(),
      smtp_password: document.getElementById('set-smtp-pass').value,
    };
    const updated = await api('/api/v1/settings', {
      method: 'PUT',
      body: JSON.stringify(payload),
    });
    state.settings = updated;
    showToast('Email & SMTP settings saved!');
    loadAdminTab();
  } catch (err) { showToast(err.message); }
});

document.getElementById('facility-form').addEventListener('submit', async (e) => {
  e.preventDefault();
  try {
    const created = await api('/api/v1/zones', {
      method: 'POST',
      body: JSON.stringify({
        name: document.getElementById('fac-name').value.trim(),
        description: document.getElementById('fac-desc').value.trim(),
        walkin_price_cents: Math.round((parseFloat(document.getElementById('fac-price').value) || 0) * 100),
        max_capacity: parseInt(document.getElementById('fac-cap').value, 10) || 35,
        status: 'open',
      }),
    });
    document.getElementById('facility-form').reset();
    document.getElementById('fac-price').value = '349';
    document.getElementById('fac-cap').value = '35';
    showToast(`Facility added: ${created.name}`);
    loadAdminTab();
    loadZonesAndSyncSelects();
  } catch (err) { showToast(err.message); }
});

document.getElementById('expense-form').addEventListener('submit', async (e) => {
  e.preventDefault();
  try {
    const cat = document.getElementById('exp-category').value;
    const empId = cat === 'salary' ? document.getElementById('exp-employee').value : '';
    const exp = await api('/api/v1/expenses', {
      method: 'POST',
      body: JSON.stringify({
        category: cat,
        employee_id: empId,
        title: document.getElementById('exp-title').value.trim(),
        amount_cents: Math.round((parseFloat(document.getElementById('exp-amount').value) || 0) * 100),
        currency: state.settings.currency_code || 'INR',
        payment_method: document.getElementById('exp-payment').value,
        expense_date: document.getElementById('exp-date').value,
        notes: document.getElementById('exp-notes').value.trim(),
      }),
    });
    document.getElementById('expense-form').reset();
    document.getElementById('exp-date').value = new Date().toISOString().slice(0, 10);
    toggleExpenseStaffField();
    showToast(`Voucher ${exp.voucher_number} recorded!`);
    await loadFinanceTab();
    printExpenseVoucher(exp.id);
  } catch (err) { showToast(err.message); }
});

document.getElementById('plan-form').addEventListener('submit', async (e) => {
  e.preventDefault();
  const editId = document.getElementById('plan-edit-id').value;
  const planType = document.getElementById('plan-type').value;
  const priceMain = parseFloat(document.getElementById('plan-price').value) || 0;
  const selectedZones = Array.from(document.querySelectorAll('#plan-zones-box .plan-zone-cb:checked')).map(cb => cb.value);
  if (selectedZones.length === 0) {
    showToast('Select at least 1 facility for this membership plan');
    return;
  }
  const payload = {
    name: document.getElementById('plan-name').value.trim(),
    description: document.getElementById('plan-desc').value.trim(),
    zone_access: selectedZones.join(','),
    plan_type: planType,
    duration_days: parseInt(document.getElementById('plan-duration').value, 10) || 30,
    total_visits: planType === 'unlimited' ? 0 : (parseInt(document.getElementById('plan-visits').value, 10) || 1),
    price_cents: Math.round(priceMain * 100),
    currency: state.settings.currency_code || 'INR',
    active: true,
  };
  try {
    if (editId) {
      await api('/api/v1/plans/' + encodeURIComponent(editId), { method: 'PUT', body: JSON.stringify(payload) });
      showToast('Membership plan updated!');
    } else {
      await api('/api/v1/plans', { method: 'POST', body: JSON.stringify(payload) });
      showToast('New membership plan created!');
    }
    resetPlanForm();
    loadAdminTab();
  } catch (err) { showToast(err.message); }
});

document.getElementById('employee-form').addEventListener('submit', async (e) => {
  e.preventDefault();
  const editId = document.getElementById('emp-edit-id').value;
  const payload = {
    username: document.getElementById('emp-username').value.trim(),
    full_name: document.getElementById('emp-fullname').value.trim(),
    phone: document.getElementById('emp-phone').value.trim(),
    email: document.getElementById('emp-email').value.trim(),
    role: document.getElementById('emp-role').value,
    aadhaar_number: document.getElementById('emp-aadhaar-num').value.trim(),
    monthly_salary_cents: Math.round((parseFloat(document.getElementById('emp-salary').value) || 0) * 100),
    photo_data: state.docs.emp_photo || '',
    aadhaar_copy_data: state.docs.emp_aadhaar || '',
    active: document.getElementById('emp-active').checked,
    password: document.getElementById('emp-pass').value,
  };
  try {
    if (editId) {
      await api('/api/v1/employees/' + encodeURIComponent(editId), { method: 'PUT', body: JSON.stringify(payload) });
      showToast('Staff account updated!');
    } else {
      await api('/api/v1/employees', { method: 'POST', body: JSON.stringify(payload) });
      showToast('Employee account created!');
    }
    resetEmployeeForm();
    loadAdminTab();
  } catch (err) { showToast(err.message); }
});

document.getElementById('global-audit-form').addEventListener('submit', (e) => {
  e.preventDefault();
  const q = document.getElementById('global-audit-input').value.trim();
  auditFor(q);
});

// --- BIRTHDAY PARTY CLUB BOOKINGS & ADMIN COMBINATION PRICING ---
function setPartyTimeSlot(startTime, endTime) {
  const sEl = document.getElementById('pty-start');
  const eEl = document.getElementById('pty-end');
  if (sEl) sEl.value = startTime;
  if (eEl) eEl.value = endTime;
  checkPartyAvailabilityUI();
}

function getSelectedPartyZoneAccess() {
  return Array.from(document.querySelectorAll('#party-zones-box .party-zone-cb:checked'))
    .map(cb => cb.value)
    .filter(Boolean)
    .join(',');
}

function renderPartyFoodPicker() {
  const items = (state.foodItemsCache || []).filter(it => it.available);
  renderMenuPickerGrid('party-food-picker', items, state.partyFoodCart, 'adjustPartyFoodQty', 'No food items available.');
}

function adjustPartyFoodQty(itemId, delta) {
  const next = Math.max(0, (state.partyFoodCart[itemId] || 0) + delta);
  if (next === 0) delete state.partyFoodCart[itemId];
  else state.partyFoodCart[itemId] = next;
  renderPartyFoodPicker();
  updatePartyBillPreview();
}

function togglePartyCashBox() {
  const pm = document.getElementById('pty-payment')?.value;
  document.getElementById('pty-cash-wrap')?.classList.toggle('hidden', pm !== 'cash');
  updatePartyBillPreview();
}

async function checkPartyAvailabilityUI() {
  const dateEl = document.getElementById('pty-date');
  const startEl = document.getElementById('pty-start');
  const endEl = document.getElementById('pty-end');
  const banner = document.getElementById('party-avail-banner');
  const submitBtn = document.getElementById('pty-submit-btn');
  const date = dateEl?.value || '';
  const startTime = startEl?.value || '14:00';
  const endTime = endEl?.value || '18:00';
  const zoneAccess = getSelectedPartyZoneAccess();

  try {
    const res = await api(`/api/v1/parties/availability?date=${encodeURIComponent(date)}&start_time=${encodeURIComponent(startTime)}&end_time=${encodeURIComponent(endTime)}&zone_access=${encodeURIComponent(zoneAccess)}`);
    state.partyAvailCache = res;
    if (dateEl && res.min_date) dateEl.min = res.min_date;
    if (dateEl && res.max_date) dateEl.max = res.max_date;

    const existingHtml = (res.existing_bookings || []).length
      ? `<div style="margin-top:6px; font-size:11px; color:#475569;"><strong>Existing bookings on ${esc(res.date)}:</strong> ${(res.existing_bookings || []).map(b => `${esc(b.booking_number)} (${esc(b.start_time)}–${esc(b.end_time)}, ${esc(facilityLabel(b.zone_access))})`).join(' · ')}</div>`
      : '';
    if (banner) {
      if (res.available) {
        banner.style.background = '#f0fdf4';
        banner.style.borderColor = '#86efac';
        banner.style.color = '#166534';
        banner.innerHTML = `✅ <strong>Available!</strong> ${esc(facilityLabel(res.zone_access))} on <strong>${esc(res.date)}</strong> (${esc(res.start_time)}–${esc(res.end_time)}) · ${esc(res.price_source || 'Package Rate')}: <strong>${fmtMoney(res.base_price_cents)}</strong>${existingHtml}`;
      } else {
        banner.style.background = '#fef2f2';
        banner.style.borderColor = '#fca5a5';
        banner.style.color = '#991b1b';
        banner.innerHTML = `❌ <strong>Not Available:</strong> ${esc(res.reason || 'Unavailable for selected date/time/facilities')}${existingHtml}`;
      }
    }
    if (submitBtn) submitBtn.disabled = !res.available;
  } catch (err) {
    if (banner) {
      banner.style.background = '#fef2f2';
      banner.style.borderColor = '#fca5a5';
      banner.style.color = '#991b1b';
      banner.textContent = err.message;
    }
  }
  updatePartyBillPreview();
}

function updatePartyBillPreview() {
  const avail = state.partyAvailCache;
  const baseCents = avail && avail.base_price_cents > 0 ? avail.base_price_cents : 0;
  const discountPct = Math.min(100, Math.max(0, parseFloat(document.getElementById('pty-discount')?.value || '0') || 0));
  const discCents = Math.round(baseCents * discountPct / 100);
  const netBase = Math.max(0, baseCents - discCents);
  const foodSummary = summarizeFoodCart(state.partyFoodCart);
  const foodBadge = document.getElementById('pty-food-total-badge');
  if (foodBadge) {
    foodBadge.textContent = foodSummary.totalQty > 0
      ? `Food (${foodSummary.totalQty} items): ${fmtMoney(foodSummary.totalCents)}`
      : `Food: ${fmtMoney(0)}`;
  }
  const totalCents = netBase + foodSummary.totalCents;
  const brEl = document.getElementById('pty-bill-breakdown');
  const totEl = document.getElementById('pty-bill-total');
  if (brEl) {
    let txt = baseCents > 0
      ? `Package (${avail?.price_source || 'Selected'}): ${fmtMoney(baseCents)}${discountPct > 0 ? ` − ${discountPct}% (${fmtMoney(discCents)})` : ''}`
      : 'Select date & open facilities to calculate party total';
    if (foodSummary.totalQty > 0) txt += ` + Food (${fmtMoney(foodSummary.totalCents)})`;
    brEl.textContent = txt;
  }
  if (totEl) totEl.textContent = fmtMoney(totalCents);
  updateCashChangeLabel('pty-payment', 'pty-cash-given', 'pty-cash-change', totalCents);
}

async function loadPartiesTab() {
  try {
    await Promise.all([loadSettings(), loadZonesAndSyncSelects(), loadFoodItemsForUI(false)]);
    const dateEl = document.getElementById('pty-date');
    if (dateEl && !dateEl.value) {
      dateEl.value = localYYYYMMDD();
    }
    renderPartyFoodPicker();
    togglePartyCashBox();
    await checkPartyAvailabilityUI();

    const status = document.getElementById('party-filter-status')?.value || '';
    const list = await api('/api/v1/parties?limit=100' + (status ? '&status=' + encodeURIComponent(status) : ''));
    state.partyBookingsCache = list || [];
    document.getElementById('party-bookings-body').innerHTML = (state.partyBookingsCache || []).map(b => {
      const badgeCls = b.status === 'confirmed' ? 'badge-ok' : (b.status === 'cancelled' ? 'badge-danger' : 'badge-muted');
      return `
        <tr>
          <td>
            <strong><code>${esc(b.booking_number)}</code></strong>
            <div style="font-size:11px; color:var(--muted);">${esc(b.party_date)} · ${esc(b.start_time)}–${esc(b.end_time)}</div>
          </td>
          <td>
            <strong>${esc(b.host_name)}</strong> (${esc(b.host_phone)})
            <div style="font-size:11px; color:var(--muted);">🎂 ${esc(b.birthday_kid_name || 'Party')}${b.birthday_kid_age ? ` (${b.birthday_kid_age}y)` : ''} · ${b.guests_count} guests</div>
          </td>
          <td><span class="badge badge-info">${esc(facilityLabel(b.zone_access))}</span></td>
          <td><strong>${fmtMoney(b.total_cents)}</strong><div style="font-size:11px; color:var(--muted);">${esc(b.payment_method.toUpperCase())}</div></td>
          <td><span class="badge ${badgeCls}">${esc(b.status)}</span></td>
          <td style="white-space:nowrap;">
            <button type="button" class="btn btn-outline btn-sm" onclick="printPartyBill('${esc(b.id)}')">🧾 Bill</button>
            ${b.status === 'confirmed' ? `
              <button type="button" class="btn btn-success btn-sm" onclick="updatePartyStatus('${esc(b.id)}','completed')">Done</button>
              <button type="button" class="btn btn-danger btn-sm" onclick="updatePartyStatus('${esc(b.id)}','cancelled')">Cancel</button>
            ` : ''}
          </td>
        </tr>
      `;
    }).join('') || '<tr><td colspan="6" style="color:var(--muted);">No birthday party bookings yet.</td></tr>';
  } catch (err) { showToast(err.message); }
}

async function updatePartyStatus(id, status) {
  if (status === 'cancelled' && !confirm('Cancel this birthday party booking? Walk-ins on that date will be allowed again.')) return;
  try {
    await api(`/api/v1/parties/${encodeURIComponent(id)}/status`, {
      method: 'PATCH',
      body: JSON.stringify({ status }),
    });
    showToast(`Birthday booking marked ${status}`);
    loadPartiesTab();
  } catch (err) { showToast(err.message); }
}

function showPartyReceiptModal(b) {
  const foodItems = b.food_items || [];
  const foodLine = foodItems.length
    ? `<strong>Add-On Food (${fmtMoney(b.food_total_cents)}):</strong> ${foodItems.map(fi => `${fi.qty}× ${esc(fi.name)}`).join(', ')}`
    : '';
  const lines = [
    `<strong>Host:</strong> ${esc(b.host_name)} (${esc(b.host_phone)})`,
    b.birthday_kid_name ? `<strong>Birthday Star:</strong> ${esc(b.birthday_kid_name)}${b.birthday_kid_age ? ` (Age ${b.birthday_kid_age})` : ''}` : '',
    `<strong>Date &amp; Time:</strong> ${esc(b.party_date)} (${esc(b.start_time)}–${esc(b.end_time)})`,
    `<strong>Facilities Reserved:</strong> ${esc(facilityLabel(b.zone_access))} · ${b.guests_count} guests`,
    `<strong>Club Package Rate:</strong> ${fmtMoney(b.base_price_cents)}`,
    b.discount_cents > 0 ? `<span style="color:#059669;"><strong>Discount (${b.discount_percent}%):</strong> −${fmtMoney(b.discount_cents)}</span>` : '',
    foodLine,
    `<strong>Mode of Payment:</strong> ${esc(formatPaymentMode(b.payment_method))}`,
    (b.payment_method === 'cash' || b.cash_tendered_cents > 0)
      ? `<strong>Cash Given:</strong> ${fmtMoney(b.cash_tendered_cents > 0 ? b.cash_tendered_cents : b.total_cents)} · <strong>Change Returned:</strong> ${fmtMoney(b.cash_change_cents || 0)}`
      : '',
    b.notes ? `<strong>Notes:</strong> ${esc(b.notes)}` : '',
  ].filter(Boolean);
  renderPrintableReceipt({
    title: `Birthday Party Booking — ${b.booking_number}`,
    subtitle: 'Private Club Birthday Party Receipt',
    billNumber: b.booking_number,
    dateStr: `${b.party_date} (${b.start_time}–${b.end_time})`,
    lines,
    totalLabel: 'TOTAL PAID',
    totalCents: b.total_cents,
    emailEndpoint: `/api/v1/parties/${encodeURIComponent(b.id)}/email`,
    defaultEmail: b.host_email || '',
    emailStatus: b.email_status || '',
  });
}

function printPartyBill(id) {
  const b = (state.partyBookingsCache || []).find(item => item.id === id);
  if (b) showPartyReceiptModal(b);
}

function renderAdminPartyPackages() {
  const listEl = document.getElementById('admin-party-packages-list');
  if (!listEl) return;
  const pkgs = state.settings?.party_packages || [];
  listEl.innerHTML = pkgs.length ? pkgs.map(pkg => `
    <div style="display:flex; justify-content:space-between; align-items:center; gap:8px; background:var(--surface-alt); border:1px solid var(--border); border-radius:8px; padding:6px 10px; font-size:12px;">
      <div>
        <strong>${esc(pkg.name)}</strong> — <span style="color:var(--muted);">${esc(facilityLabel((pkg.zone_ids || []).join(',')))}</span>
      </div>
      <div style="display:flex; align-items:center; gap:8px;">
        <strong>${fmtMoney(pkg.price_cents)}</strong>
        <button type="button" class="btn btn-danger btn-sm" style="padding:2px 7px;" onclick="deletePartyPackage('${esc(pkg.id)}')">✕</button>
      </div>
    </div>
  `).join('') : '<div style="font-size:12px; color:var(--muted);">No custom combination overrides added yet (individual rates + All-Facilities Combo rate apply).</div>';
}

async function deletePartyPackage(pkgId) {
  const nextPkgs = (state.settings?.party_packages || []).filter(p => p.id !== pkgId);
  try {
    const updated = await api('/api/v1/settings', {
      method: 'PUT',
      body: JSON.stringify({ ...state.settings, party_packages: nextPkgs }),
    });
    state.settings = updated;
    renderAdminPartyPackages();
    showToast('Combination pricing rule removed');
  } catch (err) { showToast(err.message); }
}

document.getElementById('party-pkg-form')?.addEventListener('submit', async (e) => {
  e.preventDefault();
  const zoneIds = Array.from(document.querySelectorAll('#ppkg-zones-box .ppkg-zone-cb:checked')).map(cb => cb.value).filter(Boolean);
  if (!zoneIds.length) {
    showToast('Select at least one facility for the combination price');
    return;
  }
  const priceCents = Math.round((parseFloat(document.getElementById('ppkg-price').value) || 0) * 100);
  if (priceCents <= 0) {
    showToast('Enter a valid party price');
    return;
  }
  const pkg = {
    name: document.getElementById('ppkg-name').value.trim(),
    zone_ids: zoneIds,
    price_cents: priceCents,
  };
  const sortedKey = [...zoneIds].sort().join(',');
  const existingPkgs = (state.settings?.party_packages || []).filter(p => [...(p.zone_ids || [])].sort().join(',') !== sortedKey);
  existingPkgs.push(pkg);
  try {
    const updated = await api('/api/v1/settings', {
      method: 'PUT',
      body: JSON.stringify({ ...state.settings, party_packages: existingPkgs }),
    });
    state.settings = updated;
    e.target.reset();
    renderAdminPartyPackages();
    showToast(`Saved party combo price: ${pkg.name} (${fmtMoney(pkg.price_cents)})`);
  } catch (err) { showToast(err.message); }
});

document.getElementById('party-form')?.addEventListener('submit', async (e) => {
  e.preventDefault();
  const zoneAccess = getSelectedPartyZoneAccess();
  if (!zoneAccess) {
    showToast('Select at least one open facility for the birthday booking');
    return;
  }
  const foodSummary = summarizeFoodCart(state.partyFoodCart);
  const pm = document.getElementById('pty-payment').value;
  let cashTenderedCents = 0;
  if (pm === 'cash') {
    const rawGiven = document.getElementById('pty-cash-given')?.value || '';
    if (rawGiven !== '') cashTenderedCents = Math.round((parseFloat(rawGiven) || 0) * 100);
  }
  try {
    const created = await api('/api/v1/parties', {
      method: 'POST',
      body: JSON.stringify({
        host_name: document.getElementById('pty-host-name').value.trim(),
        host_phone: document.getElementById('pty-host-phone').value.trim(),
        host_email: document.getElementById('pty-host-email')?.value.trim() || '',
        birthday_kid_name: document.getElementById('pty-kid-name').value.trim(),
        birthday_kid_age: parseInt(document.getElementById('pty-kid-age').value, 10) || 0,
        guests_count: parseInt(document.getElementById('pty-guests').value, 10) || 15,
        party_date: document.getElementById('pty-date').value,
        start_time: document.getElementById('pty-start').value,
        end_time: document.getElementById('pty-end').value,
        zone_access: zoneAccess,
        discount_percent: Math.min(100, Math.max(0, parseFloat(document.getElementById('pty-discount').value || '0') || 0)),
        food_items: foodSummary.items,
        payment_method: pm,
        cash_tendered_cents: cashTenderedCents,
        notes: document.getElementById('pty-notes').value.trim(),
      }),
    });
    e.target.reset();
    state.partyFoodCart = {};
    document.getElementById('pty-start').value = '14:00';
    document.getElementById('pty-end').value = '18:00';
    document.getElementById('pty-guests').value = '20';
    const mailNote = created.email_status ? ` · Email: ${created.email_status}` : '';
    showToast(`Birthday Party ${created.booking_number} booked for ${created.party_date}!${mailNote}`);
    await loadPartiesTab();
    showPartyReceiptModal(created);
  } catch (err) { showToast(err.message); }
});

if (state.token && state.employee) {
  enterApp();
}
