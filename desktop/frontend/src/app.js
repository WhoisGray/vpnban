/**
 * vpnban • Frontend Application Controller
 * Supports Wails Desktop and Web GUI modes, Leaflet interactive map,
 * accessible <dialog> inspector, and moveBefore-powered sortable table.
 */

const state = {
  currentView: 'map',
  providers: [],
  selectedProvider: 'nordvpn',
  servers: [],
  filteredServers: [],
  selectedServerIds: new Set(),
  activeProtocols: ['wireguard', 'ikev2', 'openvpn'],
  results: [],
  resultsByHost: new Map(),
  resultFilter: 'all',
  customNodes: [],
  inspectedServer: null,
  inspectedCluster: null,
  isProbing: false,
  probeTotal: 0,
  probeCompleted: 0,
  terminalPaused: false,
  streamCollapsed: true,
  mapRegion: 'all',
  cardLimit: 240,
  useDarkTiles: false,
  countryFilter: '',
  maxLoad: 100,
  sortBy: 'load',
};

// Leaflet Map References
const mapCtrl = {
  map: null,
  countriesLayer: null,
  graticuleLayer: null,
  tilesLayer: null,
  clustersLayer: null,
  beamsLayer: null,
  worldGeoJson: null,
  clusters: [],
  markerByKey: new Map(),
};

const collator = new Intl.Collator(undefined, { numeric: true, sensitivity: 'base' });

function isWails() {
  return typeof window.go !== 'undefined' &&
         typeof window.go.main !== 'undefined' &&
         typeof window.go.main.App !== 'undefined';
}

async function waitForWails(timeoutMs = 800) {
  const start = Date.now();
  while (Date.now() - start < timeoutMs) {
    if (isWails() && window.runtime && window.runtime.EventsOn) return true;
    await new Promise(r => setTimeout(r, 25));
  }
  return isWails();
}

document.addEventListener('DOMContentLoaded', async () => {
  setupNavigation();
  setupDropzone();
  setupSortableTable();
  setupDialogFallback();
  initLeafletMap();

  await waitForWails();
  setupEvents();
  await loadProviders();
  await loadServers();

  const hash = (window.location.hash || '').replace('#', '').trim();
  if (['map', 'matrix', 'results', 'ingress'].includes(hash)) {
    switchView(hash);
  }

  logTerminal('Engine ready. Select a cluster on the map or choose servers from the catalog.');
});

// =========================================================================
// NAVIGATION
// =========================================================================
function setupNavigation() {
  document.querySelectorAll('.nav-item').forEach(btn => {
    btn.addEventListener('click', () => {
      const view = btn.getAttribute('data-view');
      switchView(view);
      window.location.hash = view;
    });
  });

  window.addEventListener('hashchange', () => {
    const h = (window.location.hash || '').replace('#', '').trim();
    if (['map', 'matrix', 'results', 'ingress'].includes(h)) {
      switchView(h);
    }
  });
}

function switchView(viewName) {
  state.currentView = viewName;

  document.querySelectorAll('.view-panel').forEach(v => v.classList.remove('is-active'));
  const target = document.getElementById(`view-${viewName}`);
  if (target) target.classList.add('is-active');

  const titles = {
    map: 'vpnban · Global Endpoint Map',
    matrix: 'vpnban · Provider Catalog',
    results: 'vpnban · Protocol Audit',
    ingress: 'vpnban · Custom Hostlist',
  };
  if (titles[viewName]) document.title = titles[viewName];

  document.querySelectorAll('.nav-item').forEach(btn => {
    if (btn.getAttribute('data-view') === viewName) {
      btn.setAttribute('aria-current', 'page');
    } else {
      btn.removeAttribute('aria-current');
    }
  });

  if (viewName === 'map' && mapCtrl.map) {
    requestAnimationFrame(() => {
      mapCtrl.map.invalidateSize();
      renderMapClusters();
    });
  }
}

// =========================================================================
// LEAFLET INTERACTIVE WORLD MAP (Leaflet/Leaflet + world-atlas TopoJSON)
// =========================================================================
async function initLeafletMap() {
  const container = document.getElementById('leaflet-map');
  if (!container || typeof L === 'undefined') return;

  const map = L.map(container, {
    center: [26, 12],
    zoom: 2.25,
    minZoom: 1.5,
    maxZoom: 10,
    zoomSnap: 0.25,
    zoomDelta: 0.5,
    worldCopyJump: false,
    maxBounds: [[-80, -195], [84, 195]],
    maxBoundsViscosity: 0.85,
    preferCanvas: true,
    zoomControl: false,
    attributionControl: true,
  });

  L.control.zoom({ position: 'bottomleft' }).addTo(map);
  map.attributionControl.setPrefix('');
  map.attributionControl.addAttribution('Leaflet · Natural Earth');

  // Position zoom control cleanly above legend
  const zoomEl = container.querySelector('.leaflet-bottom.leaflet-left');
  if (zoomEl) zoomEl.style.bottom = '52px';

  mapCtrl.map = map;
  mapCtrl.countryPolys = [];
  mapCtrl.graticuleLayer = buildGraticuleLayer().addTo(map);
  mapCtrl.countriesLayer = L.layerGroup().addTo(map);
  mapCtrl.beamsLayer = L.layerGroup().addTo(map);
  mapCtrl.clustersLayer = L.layerGroup().addTo(map);

  await loadWorldCountries();
  renderMapClusters();
}

function buildGraticuleLayer() {
  const group = L.layerGroup();
  const style = { color: '#171c29', weight: 0.7, opacity: 0.9, interactive: false };
  for (let lat = -60; lat <= 75; lat += 30) {
    L.polyline([[lat, -180], [lat, 180]], style).addTo(group);
  }
  for (let lng = -150; lng <= 180; lng += 30) {
    L.polyline([[-80, lng], [82, lng]], style).addTo(group);
  }
  return group;
}

async function loadWorldCountries() {
  if (!mapCtrl.map || typeof topojson === 'undefined') return;
  try {
    const resp = await fetch('vendor/countries-110m.json');
    const topo = await resp.json();
    const geojson = topojson.feature(topo, topo.objects.countries);
    // Filter Antarctica (ISO numeric 010) for cleaner operational viewport
    geojson.features = geojson.features.filter(f => String(f.id) !== '010');
    mapCtrl.worldGeoJson = geojson;

    const layer = L.geoJSON(geojson, {
      style: () => ({
        fillColor: '#131722',
        fillOpacity: 1,
        color: '#252c3f',
        weight: 0.8,
      }),
      onEachFeature: (feature, poly) => {
        const name = feature.properties && feature.properties.name ? feature.properties.name : '';
        if (!name) return;
        poly.on('mouseover', () => poly.setStyle({ weight: 1.6, color: '#5ec2f2' }));
        poly.on('mouseout', () => poly.setStyle({ weight: 0.8, color: '#252c3f' }));
        poly.on('click', () => mapCtrl.map.flyToBounds(poly.getBounds(), { padding: [40, 40], maxZoom: 6, duration: 0.5 }));
        mapCtrl.countryPolys.push({ name: name.toLowerCase(), poly });
      },
    });
    mapCtrl.countriesLayer.clearLayers();
    layer.addTo(mapCtrl.countriesLayer);
  } catch (err) {
    console.warn('Could not load local world geometry:', err);
  }
}

function toggleMapBasemap() {
  if (!mapCtrl.map) return;
  state.useDarkTiles = !state.useDarkTiles;

  const btn = document.getElementById('btn-map-layer');
  if (btn) btn.setAttribute('aria-pressed', String(state.useDarkTiles));

  if (state.useDarkTiles) {
    if (!mapCtrl.tilesLayer) {
      mapCtrl.tilesLayer = L.tileLayer(
        'https://{s}.basemaps.cartocdn.com/dark_nolabels/{z}/{x}/{y}{r}.png',
        {
          subdomains: 'abcd',
          maxZoom: 18,
          opacity: 0.88,
          attribution: 'CARTO',
        }
      );
    }
    mapCtrl.tilesLayer.addTo(mapCtrl.map);
    if (mapCtrl.countriesLayer) mapCtrl.countriesLayer.remove();
    if (mapCtrl.graticuleLayer) mapCtrl.graticuleLayer.remove();
  } else {
    if (mapCtrl.tilesLayer) mapCtrl.tilesLayer.remove();
    if (mapCtrl.graticuleLayer) mapCtrl.graticuleLayer.addTo(mapCtrl.map);
    if (mapCtrl.countriesLayer) mapCtrl.countriesLayer.addTo(mapCtrl.map);
  }
}

function renderMapClusters() {
  if (!mapCtrl.map || !mapCtrl.clustersLayer || !window.VPNBanGeo) return;

  mapCtrl.clustersLayer.clearLayers();
  mapCtrl.markerByKey.clear();

  const sourceList = state.filteredServers.length > 0 ? state.filteredServers : state.servers;
  const clusters = window.VPNBanGeo.clusterServers(sourceList, state.resultsByHost);
  mapCtrl.clusters = clusters;
  paintCountries(clusters);

  for (const c of clusters) {
    const color = clusterColor(c.status);
    const radius = Math.min(13, Math.max(5.5, 4.5 + Math.sqrt(c.servers.length) * 0.85));

    // Outer subtle ring for clusters with live audit results
    if (c.status !== 'untested') {
      L.circleMarker([c.lat, c.lng], {
        radius: radius + 4,
        color,
        weight: 1,
        opacity: 0.45,
        fillColor: color,
        fillOpacity: 0.12,
        interactive: false,
      }).addTo(mapCtrl.clustersLayer);
    }

    const n = c.servers.length;
    const size = n > 1 ? Math.round(Math.max(18, radius * 2 + (n > 9 ? 8 : 0))) : 10;
    const marker = L.marker([c.lat, c.lng], {
      icon: L.divIcon({
        className: 'cluster-pin',
        html: `<span style="--c:${color};width:${size}px;height:${size}px">${n > 1 ? n : ''}</span>`,
        iconSize: [size, size],
      }),
      keyboard: true,
      title: `${c.city}, ${c.countryCode}: ${n} nodes`,
    });

    const pingText = c.bestPing !== null ? ` · ${c.bestPing} ms` : '';
    const statusText = clusterStatusLabel(c);
    marker.bindTooltip(
      `<div style="font-weight:500;">${escapeHtml(c.city)}, ${escapeHtml(c.countryCode)}</div>` +
      `<div class="tabular" style="font-size:11px;color:#a3a9b8;">${c.servers.length} nodes · ${c.avgLoad}% load${escapeHtml(pingText)}</div>` +
      (statusText ? `<div class="tabular" style="font-size:11px;color:${color};margin-top:2px;">${escapeHtml(statusText)}</div>` : ''),
      { direction: 'top', offset: [0, -radius], className: 'vpnban-tooltip' }
    );

    marker.on('click', () => openClusterInspector(c));
    marker.on('keypress', (e) => { if (e.originalEvent.key === 'Enter') openClusterInspector(c); });
    marker.addTo(mapCtrl.clustersLayer);
    mapCtrl.markerByKey.set(c.key, marker);
  }
}

const NE_ALIASES = { 'united states of america': 'US', 'dem. rep. congo': 'CD', 'congo': 'CG', 'dominican rep.': 'DO',
  'bosnia and herz.': 'BA', 'macedonia': 'MK', 'czechia': 'CZ', "côte d'ivoire": 'CI', 'central african rep.': 'CF',
  'eq. guinea': 'GQ', 's. sudan': 'SS', 'solomon is.': 'SB', 'falkland is.': 'FK', 'w. sahara': 'EH', 'eswatini': 'SZ',
  'n. cyprus': 'CY', 'somaliland': 'SO', 'kosovo': 'XK', 'palestine': 'PS', 'timor-leste': 'TL', 'fr. s. antarctic lands': 'TF', 'myanmar': 'MM', 'turkey': 'TR' };
let regionNames = null;
function countryCodeForMapName(name) {
  if (NE_ALIASES[name]) return NE_ALIASES[name];
  if (!regionNames) {
    regionNames = new Map();
    const dn = new Intl.DisplayNames(['en'], { type: 'region' });
    for (let i = 0; i < 676; i++) {
      const code = String.fromCharCode(65 + Math.floor(i / 26), 65 + (i % 26));
      try { const n = dn.of(code); if (n && n !== code) regionNames.set(n.toLowerCase().replace(' & ', ' and '), code); } catch (e) {}
    }
  }
  return regionNames.get(name) || window.VPNBanGeo.COUNTRY_NAME_TO_CODE[name];
}

// Tint each country by how many servers it hosts and the best audit verdict there.
function paintCountries(clusters) {
  if (!mapCtrl.countryPolys || !window.VPNBanGeo) return;
  const byCode = new Map();
  for (const c of clusters) {
    const g = byCode.get(c.countryCode) || { n: 0, status: 'untested' };
    g.n += c.servers.length;
    const rank = { real: 3, p1: 2, silent: 1, untested: 0 };
    if (rank[c.status] > rank[g.status]) g.status = c.status;
    byCode.set(c.countryCode, g);
  }
  const max = Math.max(1, ...[...byCode.values()].map(g => g.n));
  for (const { name, poly } of mapCtrl.countryPolys) {
    const g = byCode.get(countryCodeForMapName(name));
    if (!g) { poly.setStyle({ fillColor: '#131722', fillOpacity: 1 }); continue; }
    const base = g.status === 'untested' ? '#3b6ea5' : clusterColor(g.status);
    poly.setStyle({ fillColor: base, fillOpacity: 0.12 + 0.33 * Math.sqrt(g.n / max) });
    poly.unbindTooltip();
    poly.bindTooltip(`${escapeHtml(name.replace(/\b\w/g, ch => ch.toUpperCase()))} · ${g.n} nodes`, { sticky: true, className: 'vpnban-tooltip' });
  }
}

function clusterColor(status) {
  if (status === 'real') return '#4cc38a';
  if (status === 'p1') return '#e5a93b';
  if (status === 'silent') return '#e5484d';
  return '#7c879e';
}

function clusterStatusLabel(c) {
  const parts = [];
  if (c.realCount > 0) parts.push(`${c.realCount} responsive`);
  if (c.p1Count > 0) parts.push(`${c.p1Count} phase-1`);
  if (c.silentCount > 0) parts.push(`${c.silentCount} silent`);
  return parts.join(' · ');
}

function drawProbeBeam(server) {
  if (!mapCtrl.map || !mapCtrl.beamsLayer || !window.VPNBanGeo) return;
  const coords = window.VPNBanGeo.resolveCoordinates(server);
  if (!coords || mapCtrl.beamsLayer.getLayers().length > 40) return;

  // Draw transient pulse ring at probed location
  const pulse = L.circleMarker(coords, {
    radius: 14,
    color: '#5ec2f2',
    weight: 1.5,
    opacity: 0.85,
    fillColor: '#5ec2f2',
    fillOpacity: 0.16,
    interactive: false,
  }).addTo(mapCtrl.beamsLayer);

  setTimeout(() => {
    if (mapCtrl.beamsLayer && mapCtrl.beamsLayer.hasLayer(pulse)) {
      mapCtrl.beamsLayer.removeLayer(pulse);
    }
  }, 1400);
}

function filterMapRegion(region) {
  state.mapRegion = region;

  document.querySelectorAll('.region-btn[data-region]').forEach(btn => {
    btn.setAttribute('aria-pressed', String(btn.getAttribute('data-region') === region));
  });

  if (mapCtrl.map && window.VPNBanGeo && window.VPNBanGeo.REGION_BOUNDS[region]) {
    mapCtrl.map.flyToBounds(window.VPNBanGeo.REGION_BOUNDS[region], {
      padding: [36, 36],
      duration: 0.55,
    });
  }
}

function fitMapToClusters() {
  if (!mapCtrl.map || mapCtrl.clusters.length === 0) return;
  const latlngs = mapCtrl.clusters.map(c => [c.lat, c.lng]);
  const bounds = L.latLngBounds(latlngs);
  mapCtrl.map.flyToBounds(bounds, { padding: [48, 48], maxZoom: 6, duration: 0.55 });
}

// =========================================================================
// EVENTS & STREAM DOCK
// =========================================================================
function setupEvents() {
  if (isWails() && window.runtime && window.runtime.EventsOn) {
    try {
      window.runtime.EventsOn('probe_event', onProbeEvent);
      logTerminal('Wails core event stream attached.');
      return;
    } catch (e) {
      console.warn('Wails EventsOn error:', e);
    }
  }

  try {
    const evtSource = new EventSource('/api/events');
    evtSource.onmessage = (e) => {
      try {
        const ev = JSON.parse(e.data);
        onProbeEvent(ev);
      } catch (err) {}
    };
  } catch (e) {}
}

function onProbeEvent(ev) {
  if (!ev) return;

  if (ev.type === 'log' && ev.message) {
    if (ev.total) {
      state.probeTotal = ev.total;
      state.probeCompleted = 0;
      updateProbeProgress();
    }
    logTerminal(ev.message);
  } else if (ev.type === 'result' && ev.result) {
    const res = ev.result;
    state.probeCompleted = ev.progress || (state.probeCompleted + 1);
    if (ev.total) state.probeTotal = ev.total;
    updateProbeProgress();

    upsertResult(res);
    drawProbeBeam(res.server);

    const rttLabel = res.ping_ms > 0 ? `${res.ping_ms} ms` : 'timeout';
    logTerminal(`[${res.verdict}] ${res.server.hostname} (${res.server.ip || 'no-ip'}) · ${rttLabel} · IKE:${res.ike} WG:${res.wg} OVPN:${res.ovpn}`);
  } else if (ev.type === 'done') {
    state.isProbing = false;
    updateEngineState(false);
    updateProbeProgress(true);
    const msg = sanitizeLogMessage(ev.message) || `Audit complete (${state.probeCompleted} nodes)`;
    showToast(msg, 'success');
    logTerminal(msg);
    flushRender();
  }
}

function updateProbeProgress(done = false) {
  const bar = document.getElementById('probe-progress');
  const meta = document.getElementById('stream-progress-meta');
  const footer = document.getElementById('terminal-status-metric');

  if (bar) {
    if (state.probeTotal > 0) {
      bar.max = state.probeTotal;
      bar.value = done ? state.probeTotal : state.probeCompleted;
    } else {
      bar.max = 100;
      bar.value = 0;
    }
  }

  if (meta) {
    if (state.isProbing && state.probeTotal > 0) {
      meta.textContent = `${state.probeCompleted} / ${state.probeTotal}`;
    } else if (done && state.probeTotal > 0) {
      meta.textContent = `Done (${state.probeCompleted})`;
    } else {
      meta.textContent = 'Idle';
    }
  }

  if (footer) {
    footer.textContent = `${state.results.length} audited in session`;
  }
}

function toggleStreamDock(forceOpen = null) {
  const dock = document.getElementById('stream-dock');
  const btn = document.getElementById('btn-stream-toggle');
  if (!dock) return;

  state.streamCollapsed = forceOpen === null ? !state.streamCollapsed : !forceOpen;
  dock.classList.toggle('is-collapsed', state.streamCollapsed);
  if (btn) {
    btn.setAttribute('aria-expanded', String(!state.streamCollapsed));
    btn.innerHTML = state.streamCollapsed
      ? `<svg class="icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="m18 15-6-6-6 6"/></svg>`
      : `<svg class="icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="m6 9 6 6 6-6"/></svg>`;
  }
}

function sanitizeLogMessage(msg) {
  if (!msg) return '';
  return String(msg).replace(/[\u{1F300}-\u{1FAFF}\u2600-\u27BF]/gu, '').trim();
}

function logTerminal(rawMsg) {
  if (state.terminalPaused) return;
  const feed = document.getElementById('terminal-feed');
  if (!feed) return;

  const msg = sanitizeLogMessage(rawMsg);
  const now = new Date();
  const timeStr = now.toTimeString().split(' ')[0] + '.' + String(now.getMilliseconds()).padStart(3, '0');
  const line = document.createElement('div');
  line.className = 'stream-line';

  let cls = '';
  if (msg.includes('[REAL]') || msg.includes('[FRESH]')) cls = 'stream-msg-ok';
  else if (msg.includes('[P1]')) cls = 'stream-msg-warn';
  else if (msg.includes('[SILENT]') || msg.toLowerCase().includes('error')) cls = 'stream-msg-bad';
  else if (msg.includes('Initializing') || msg.includes('completed') || msg.includes('Audit complete')) cls = 'stream-msg-accent';

  line.innerHTML = `<span class="stream-ts">[${timeStr}]</span> <span class="${cls}">${escapeHtml(msg)}</span>`;
  feed.appendChild(line);
  feed.scrollTop = feed.scrollHeight;

  while (feed.children.length > 180) {
    feed.removeChild(feed.firstChild);
  }
}

function clearTerminalLogs() {
  const feed = document.getElementById('terminal-feed');
  if (feed) feed.innerHTML = '';
  showToast('Stream log cleared', 'info');
}

function toggleTerminalPause() {
  state.terminalPaused = !state.terminalPaused;
  const btn = document.getElementById('btn-terminal-pause');
  if (btn) {
    btn.setAttribute('aria-label', state.terminalPaused ? 'Resume stream' : 'Pause stream');
    btn.title = state.terminalPaused ? 'Resume stream' : 'Pause stream';
    btn.innerHTML = state.terminalPaused
      ? `<svg class="icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><polygon points="6 3 20 12 6 21 6 3"/></svg>`
      : `<svg class="icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><rect width="4" height="16" x="6" y="4"/><rect width="4" height="16" x="14" y="4"/></svg>`;
  }
}

// =========================================================================
// PROVIDERS & SERVER CATALOG
// =========================================================================
async function loadProviders() {
  try {
    let providers = [];
    if (isWails()) {
      providers = await window.go.main.App.GetProviders();
    } else {
      const resp = await fetch('/api/providers');
      providers = await resp.json();
    }
    state.providers = providers || [];

    const selects = [
      document.getElementById('select-provider'),
      document.getElementById('map-select-provider'),
    ];
    for (const select of selects) {
      if (!select) continue;
      select.innerHTML = '';
      state.providers.forEach(p => {
        const opt = document.createElement('option');
        opt.value = p.id;
        opt.textContent = select.id === 'map-select-provider'
          ? p.name
          : `${p.name} (${p.type === 'official' ? 'Official API' : 'Gluetun'})`;
        select.appendChild(opt);
      });
      select.value = state.selectedProvider;
    }
  } catch (err) {
    console.error('Failed to load providers:', err);
  }
}

async function onProviderChanged() {
  const select = document.getElementById('select-provider');
  if (!select) return;
  state.selectedProvider = select.value;
  const mapSelect = document.getElementById('map-select-provider');
  if (mapSelect) mapSelect.value = state.selectedProvider;
  state.selectedServerIds.clear();
  await loadServers();
}

async function onMapProviderChanged(providerId) {
  state.selectedProvider = providerId;
  const catSelect = document.getElementById('select-provider');
  if (catSelect) catSelect.value = providerId;
  state.selectedServerIds.clear();
  await loadServers();
}

async function refreshCatalog() {
  showToast('Refreshing provider catalog', 'info');
  await loadServers(true);
}

async function loadServers(refresh = false) {
  const statusHint = document.getElementById('grid-status-hint');
  if (statusHint) statusHint.textContent = 'Loading catalog';

  try {
    let servers = [];
    if (isWails()) {
      servers = await window.go.main.App.FetchServers(state.selectedProvider, state.countryFilter, state.maxLoad, refresh);
    } else {
      const resp = await fetch(`/api/servers?provider=${encodeURIComponent(state.selectedProvider)}&country=${encodeURIComponent(state.countryFilter)}&maxLoad=${state.maxLoad}&refresh=${refresh}`);
      servers = await resp.json();
    }
    state.servers = servers || [];
    filterServers();

    const mapCount = document.getElementById('map-servers-count');
    if (mapCount) mapCount.textContent = `${state.servers.length.toLocaleString()} servers`;

    const prov = state.providers.find(p => p.id === state.selectedProvider);
    logTerminal(`Loaded ${state.servers.length} nodes for ${prov ? prov.name : state.selectedProvider}.`);
  } catch (err) {
    console.error('Failed to fetch servers:', err);
    showToast('Error loading servers: ' + err, 'error');
  }
}

function filterServers() {
  const input = document.getElementById('input-country-filter');
  const query = input ? input.value.trim().toLowerCase() : '';

  state.filteredServers = state.servers.filter(s => {
    if (state.maxLoad < 100 && s.load > state.maxLoad) return false;
    if (query) {
      const matchName = (s.name || '').toLowerCase().includes(query);
      const matchHost = (s.hostname || '').toLowerCase().includes(query);
      const matchCountry = (s.country || '').toLowerCase().includes(query) ||
                           (s.country_code || '').toLowerCase().includes(query);
      const matchCity = (s.city || '').toLowerCase().includes(query);
      if (!matchName && !matchHost && !matchCountry && !matchCity) return false;
    }
    return true;
  });

  sortServerCards();
  renderServerCards();
  updateCounts();
  renderMapClusters();
}

function setCountryFilter(code) {
  const input = document.getElementById('input-country-filter');
  if (input) input.value = code;

  document.querySelectorAll('.filter-chip[data-country]').forEach(btn => {
    btn.setAttribute('aria-pressed', String(btn.getAttribute('data-country') === code));
  });

  filterServers();
}

function onLoadSliderChanged(val) {
  state.maxLoad = parseInt(val, 10);
  const text = document.getElementById('load-val-text');
  if (text) text.textContent = `${state.maxLoad}%`;
  filterServers();
}

function sortServerCards() {
  const select = document.getElementById('select-sort');
  const sortMode = select ? select.value : 'load';

  state.filteredServers.sort((a, b) => {
    if (sortMode === 'load') return a.load - b.load;
    if (sortMode === 'country') return collator.compare(a.country || '', b.country || '');
    return collator.compare(a.name || a.hostname || '', b.name || b.hostname || '');
  });
}

function renderServerCards() {
  const grid = document.getElementById('server-cards-grid');
  const hint = document.getElementById('grid-status-hint');
  if (!grid) return;

  if (state.filteredServers.length === 0) {
    if (hint) hint.textContent = '0 matching nodes';
    grid.innerHTML = `<div class="empty-state" style="grid-column: 1 / -1;">No servers match the active filter</div>`;
    return;
  }

  const shown = Math.min(state.cardLimit, state.filteredServers.length);
  const displayList = state.filteredServers.slice(0, shown);
  if (hint) {
    hint.textContent = `${state.filteredServers.length.toLocaleString()} matching · ${state.selectedServerIds.size.toLocaleString()} selected`;
  }
  const more = shown < state.filteredServers.length
    ? `<button type="button" class="btn load-more" onclick="state.cardLimit += 240; renderServerCards()">Show more (${(state.filteredServers.length - shown).toLocaleString()} hidden)</button>`
    : '';

  grid.innerHTML = displayList.map(s => {
    const isSelected = state.selectedServerIds.has(s.id);
    const code = (window.VPNBanGeo ? window.VPNBanGeo.resolveCountryCode(s) : s.country_code) || 'VPN';
    let loadCls = '';
    if (s.load > 70) loadCls = 'is-bad';
    else if (s.load > 45) loadCls = 'is-warn';

    return `
      <article class="server-card ${isSelected ? 'is-selected' : ''}" onclick="openNodeInspector('${escapeAttr(s.id)}')">
        <div class="server-card-head">
          <div class="server-card-title-row">
            <input type="checkbox" ${isSelected ? 'checked' : ''} aria-label="Select ${escapeAttr(s.name)}" onclick="event.stopPropagation(); toggleServerSelect('${escapeAttr(s.id)}')" style="margin-top: 3px; cursor: pointer;"/>
            <div style="min-width: 0;">
              <div class="server-card-name">${escapeHtml(s.name)}</div>
              <div class="server-card-host">${escapeHtml(s.hostname)}</div>
            </div>
          </div>
          <span class="iso-tag">${escapeHtml(code)}</span>
        </div>

        <div class="load-meter">
          <div class="load-meter-row">
            <span>Load</span>
            <span class="tabular">${s.load}%</span>
          </div>
          <div class="meter-track">
            <div class="meter-fill ${loadCls}" style="width: ${Math.min(s.load, 100)}%"></div>
          </div>
        </div>

        <div class="server-card-foot">
          <span style="overflow: hidden; text-overflow: ellipsis; white-space: nowrap;">${escapeHtml(s.city || s.country || 'Global')}</span>
          <div class="proto-tags">
            ${(s.protocols || []).map(p => {
              const short = p.includes('Wire') ? 'WG' : (p.includes('IKE') ? 'IKE' : 'OVPN');
              return `<span class="proto-tag">${short}</span>`;
            }).join('')}
          </div>
        </div>
      </article>
    `;
  }).join('') + more;
}

function toggleServerSelect(id) {
  if (state.selectedServerIds.has(id)) state.selectedServerIds.delete(id);
  else state.selectedServerIds.add(id);
  updateCounts();
  renderServerCards();
}

function selectAllServers(select) {
  if (select) {
    state.filteredServers.forEach(s => state.selectedServerIds.add(s.id));
  } else {
    state.selectedServerIds.clear();
  }
  updateCounts();
  renderServerCards();
}

function updateCounts() {
  const totalElem = document.getElementById('matrix-total-count');
  if (totalElem) totalElem.textContent = state.servers.length.toLocaleString();

  const filtElem = document.getElementById('matrix-filtered-count');
  if (filtElem) filtElem.textContent = state.filteredServers.length.toLocaleString();

  const selElem = document.getElementById('matrix-selected-count');
  if (selElem) selElem.textContent = state.selectedServerIds.size.toLocaleString();
}

// =========================================================================
// NATIVE <dialog> INSPECTOR (NODE & MAP CLUSTER)
// =========================================================================
function setupDialogFallback() {
  const dialog = document.getElementById('inspector-dialog');
  if (!dialog) return;

  if (!('closedBy' in HTMLDialogElement.prototype)) {
    const outside = (e) => {
      const r = dialog.getBoundingClientRect();
      return e.clientX < r.left || e.clientX > r.right || e.clientY < r.top || e.clientY > r.bottom;
    };
    let pressedOutside = false;
    dialog.addEventListener('pointerdown', (e) => { pressedOutside = outside(e); });
    dialog.addEventListener('pointerup', (e) => { if (pressedOutside && outside(e)) closeInspector(); });
  }
}

function openNodeInspector(id) {
  const s = state.servers.find(srv => srv.id === id);
  if (!s) return;
  state.inspectedServer = s;
  state.inspectedCluster = null;

  const dialog = document.getElementById('inspector-dialog');
  const title = document.getElementById('inspector-title');
  const content = document.getElementById('inspector-content');
  const footer = document.getElementById('inspector-footer');
  if (!dialog || !content || !footer) return;

  if (title) title.textContent = 'Node inspector';
  const code = window.VPNBanGeo ? window.VPNBanGeo.resolveCountryCode(s) : (s.country_code || '');
  const existingRes = state.resultsByHost.get(s.hostname) || state.resultsByHost.get(s.id);

  content.innerHTML = `
    <div>
      <div class="cell-sub">${escapeHtml(s.city || s.region || s.country)} · ${escapeHtml(code)}</div>
      <div style="font-size: 1.125rem; font-weight: 500; margin-top: 4px;">${escapeHtml(s.name)}</div>
    </div>

    <div class="kv-card">
      <div class="kv-row">
        <span class="kv-key">IP address</span>
        <span class="kv-val">${escapeHtml(s.ip || 'Pending DNS')}</span>
      </div>
      <div class="kv-row">
        <span class="kv-key">Hostname</span>
        <span class="kv-val">${escapeHtml(s.hostname)}</span>
      </div>
      <div class="kv-row">
        <span class="kv-key">Country</span>
        <span class="kv-val">${escapeHtml(s.country)} (${escapeHtml(code)})</span>
      </div>
      <div class="kv-row">
        <span class="kv-key">Server load</span>
        <span class="kv-val">${s.load}%</span>
      </div>
      ${s.latitude || s.longitude ? `
      <div class="kv-row">
        <span class="kv-key">Coordinates</span>
        <span class="kv-val">${s.latitude.toFixed(2)}, ${s.longitude.toFixed(2)}</span>
      </div>` : ''}
      ${s.wg_public_key ? `
      <div style="border-top: 1px solid var(--hairline); padding-top: 10px; display: flex; flex-direction: column; gap: 4px;">
        <span class="kv-key" style="font-size: 0.75rem;">WireGuard public key</span>
        <span class="kv-val" style="text-align: start; font-size: 0.75rem; color: var(--text-secondary);">${escapeHtml(s.wg_public_key)}</span>
      </div>` : ''}
    </div>

    <div style="display: flex; flex-direction: column; gap: 8px;">
      <span class="field-label">Supported protocols</span>
      <div class="proto-tags" style="flex-wrap: wrap;">
        ${(s.protocols || []).map(p => `<span class="proto-tag" style="padding: 4px 10px; font-size: 0.75rem;">${escapeHtml(p)}</span>`).join('')}
      </div>
    </div>

    ${existingRes ? `
    <div class="kv-card">
      <div class="kv-row">
        <span class="kv-key">Latest audit</span>
        <span>${renderVerdictPill(existingRes.verdict)}</span>
      </div>
      <div class="kv-row">
        <span class="kv-key">IKEv2 / WG / OVPN</span>
        <span class="kv-val">${escapeHtml(existingRes.ike)} / ${escapeHtml(existingRes.wg)} / ${escapeHtml(existingRes.ovpn)}</span>
      </div>
    </div>` : ''}
  `;

  footer.innerHTML = `
    <button type="button" onclick="probeInspectedNode()" class="btn btn-accent btn-full">Probe server</button>
  `;

  if (!dialog.open) dialog.showModal();
}

function openClusterInspector(cluster) {
  state.inspectedCluster = cluster;
  state.inspectedServer = null;

  const dialog = document.getElementById('inspector-dialog');
  const title = document.getElementById('inspector-title');
  const content = document.getElementById('inspector-content');
  const footer = document.getElementById('inspector-footer');
  if (!dialog || !content || !footer) return;

  if (title) title.textContent = `${cluster.city}, ${cluster.countryCode}`;

  const sorted = [...cluster.servers].sort((a, b) => a.load - b.load);
  const preview = sorted.slice(0, 12);

  content.innerHTML = `
    <div class="kv-card">
      <div class="kv-row">
        <span class="kv-key">Location</span>
        <span class="kv-val">${escapeHtml(cluster.city)}, ${escapeHtml(cluster.country)}</span>
      </div>
      <div class="kv-row">
        <span class="kv-key">Coordinates</span>
        <span class="kv-val">${cluster.lat.toFixed(2)}, ${cluster.lng.toFixed(2)}</span>
      </div>
      <div class="kv-row">
        <span class="kv-key">Available nodes</span>
        <span class="kv-val">${cluster.servers.length}</span>
      </div>
      <div class="kv-row">
        <span class="kv-key">Average load</span>
        <span class="kv-val">${cluster.avgLoad}%</span>
      </div>
      ${cluster.bestPing !== null ? `
      <div class="kv-row">
        <span class="kv-key">Best RTT</span>
        <span class="kv-val" style="color: var(--status-ok);">${cluster.bestPing} ms</span>
      </div>` : ''}
    </div>

    <div style="display: flex; flex-direction: column; gap: 8px;">
      <span class="field-label">Lowest-load nodes in cluster</span>
      <div class="cluster-node-list">
        ${preview.map(s => {
          const res = state.resultsByHost.get(s.hostname) || state.resultsByHost.get(s.id);
          return `
            <button type="button" class="cluster-node-item" onclick="openNodeInspector('${escapeAttr(s.id)}')">
              <div style="min-width: 0;">
                <div style="font-size: 0.8125rem; font-weight: 500; overflow: hidden; text-overflow: ellipsis; white-space: nowrap;">${escapeHtml(s.name)}</div>
                <div class="cell-sub">${escapeHtml(s.hostname)}</div>
              </div>
              <div style="display: flex; align-items: center; gap: 8px; flex-shrink: 0;">
                ${res ? renderVerdictPill(res.verdict) : ''}
                <span class="tabular" style="font-size: 0.75rem; color: var(--text-secondary);">${s.load}%</span>
              </div>
            </button>
          `;
        }).join('')}
      </div>
    </div>
  `;

  footer.innerHTML = `
    <button type="button" onclick="filterClusterInCatalog()" class="btn" style="flex: 1;">View in catalog</button>
    <button type="button" onclick="probeInspectedCluster(0)" class="btn btn-accent" style="flex: 1;">Probe all ${c.servers.length}</button>
  `;

  if (!dialog.open) dialog.showModal();
}

function closeInspector() {
  const dialog = document.getElementById('inspector-dialog');
  if (dialog && dialog.open) dialog.close();
  state.inspectedServer = null;
  state.inspectedCluster = null;
}

function filterClusterInCatalog() {
  if (!state.inspectedCluster) return;
  const query = state.inspectedCluster.city || state.inspectedCluster.countryCode;
  closeInspector();
  switchView('matrix');
  setCountryFilter(query);
}

async function probeInspectedNode() {
  if (!state.inspectedServer) return;
  const srv = state.inspectedServer;
  closeInspector();
  switchView('results');
  await executeProbing([srv]);
}

async function probeInspectedCluster(limit = 0) {
  if (!state.inspectedCluster) return;
  const sorted = [...state.inspectedCluster.servers].sort((a, b) => a.load - b.load);
  const targets = limit > 0 ? sorted.slice(0, limit) : sorted;
  closeInspector();
  toggleStreamDock(true);
  await executeProbing(targets);
}

// =========================================================================
// PROBING EXECUTION
// =========================================================================
async function triggerScanSelection() {
  if (state.selectedServerIds.size > 0) {
    await checkSelectedServers();
    return;
  }

  const targets = state.filteredServers.length ? state.filteredServers : state.servers;
  if (targets.length === 0) {
    showToast('No server nodes available to probe', 'info');
    return;
  }
  if (state.currentView === 'map') {
    toggleStreamDock(true);
  } else {
    switchView('results');
  }
  await executeProbing(targets);
}

async function checkSelectedServers() {
  const targets = state.servers.filter(s => state.selectedServerIds.has(s.id));
  if (targets.length === 0) {
    showToast('Select at least one server node', 'info');
    return;
  }
  switchView('results');
  await executeProbing(targets);
}

async function executeProbing(targets) {
  if (state.isProbing) {
    showToast('A probe sequence is already active', 'info');
    return;
  }

  state.isProbing = true;
  state.probeTotal = targets.length;
  state.probeCompleted = 0;
  updateEngineState(true);
  updateProbeProgress();
  logTerminal(`Starting probe across ${targets.length} endpoints.`);

  try {
    if (isWails()) {
      const results = await window.go.main.App.ProbeServers(targets, state.activeProtocols);
      if (Array.isArray(results)) results.forEach(r => r && r.server && r.server.hostname && upsertResult(r));
    } else {
      const resp = await fetch('/api/probe', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ servers: targets, protocols: state.activeProtocols }),
      });
      const data = await resp.json();
      if (data && Array.isArray(data.results)) data.results.forEach(r => r && r.server && r.server.hostname && upsertResult(r));
    }
  } catch (err) {
    console.error('Probe failed:', err);
    showToast('Probe failed: ' + err, 'error');
    logTerminal(`Probe error: ${err}`);
  } finally {
    state.isProbing = false;
    updateEngineState(false);
    updateProbeProgress(true);
    flushRender();
  }
}

function stopProbing() {
  try {
    if (isWails()) window.go.main.App.StopProbe();
    else fetch('/api/stop', { method: 'POST' });
  } catch (e) {
    console.error('Stop error:', e);
  } finally {
    state.isProbing = false;
    updateEngineState(false);
    logTerminal('Probe halted by operator.');
  }
}

function updateEngineState(probing) {
  const led = document.getElementById('engine-led');
  const streamDot = document.getElementById('stream-dot');
  const text = document.getElementById('engine-status-text');
  const btnScan = document.getElementById('btn-quick-scan');
  const btnStop = document.getElementById('btn-stop-probe');

  if (probing) {
    if (led) led.className = 'status-dot is-probing';
    if (streamDot) streamDot.className = 'status-dot is-probing';
    if (text) text.textContent = 'Probing';
    if (btnScan) btnScan.classList.add('is-hidden');
    if (btnStop) btnStop.classList.remove('is-hidden');
  } else {
    if (led) led.className = 'status-dot is-ok';
    if (streamDot) streamDot.className = 'status-dot';
    if (text) text.textContent = 'Engine ready';
    if (btnScan) btnScan.classList.remove('is-hidden');
    if (btnStop) btnStop.classList.add('is-hidden');
  }
}

function toggleProtocol(proto) {
  const idx = state.activeProtocols.indexOf(proto);
  if (idx >= 0) {
    if (state.activeProtocols.length > 1) {
      state.activeProtocols.splice(idx, 1);
    } else {
      showToast('Keep at least one protocol enabled', 'info');
      return;
    }
  } else {
    state.activeProtocols.push(proto);
  }

  const mapIds = {
    wireguard: 'proto-wg',
    ikev2: 'proto-ike',
    openvpn: 'proto-ovpn',
  };
  for (const [key, id] of Object.entries(mapIds)) {
    const el = document.getElementById(id);
    if (el) el.setAttribute('aria-pressed', String(state.activeProtocols.includes(key)));
  }
}

// =========================================================================
// RESULTS & SORTABLE TABLE
// =========================================================================
function upsertResult(res) {
  if (!res || !res.server) return;
  const prev = state.resultsByHost.get(res.server.hostname) || state.resultsByHost.get(res.server.id);
  const idx = prev ? state.results.indexOf(prev) : -1;
  if (idx >= 0) state.results[idx] = res;
  else state.results.unshift(res);

  if (res.server.hostname) state.resultsByHost.set(res.server.hostname, res);
  if (res.server.id) state.resultsByHost.set(res.server.id, res);

  scheduleRender();
}

// Big scans emit thousands of results; redrawing map/table per result froze the
// WebView (O(n²) DOM work). Coalesce redraws to at most one every 500 ms.
let renderTimer = null;
function scheduleRender() {
  if (!renderTimer) renderTimer = setTimeout(flushRender, 500);
}
function flushRender() {
  clearTimeout(renderTimer);
  renderTimer = null;
  updateMetrics();
  renderResultsTable();
  renderMapClusters();
  const countBadge = document.getElementById('results-count-badge');
  if (countBadge) {
    countBadge.textContent = String(state.results.length);
    countBadge.classList.remove('is-hidden');
  }
}

function clearResults() {
  state.results = [];
  state.resultsByHost.clear();
  updateMetrics();
  renderResultsTable();
  renderMapClusters();
  updateProbeProgress();

  const countBadge = document.getElementById('results-count-badge');
  if (countBadge) {
    countBadge.textContent = '0';
    countBadge.classList.add('is-hidden');
  }

  showToast('Audit results cleared', 'info');
  logTerminal('Cleared audit results.');
}

function updateMetrics() {
  const total = state.results.length;
  let real = 0, p1 = 0, silent = 0, pingSum = 0, pingCount = 0;

  for (const r of state.results) {
    if (r.verdict === 'REAL' || r.verdict === 'FRESH') {
      real++;
      if (r.ping_ms > 0) {
        pingSum += r.ping_ms;
        pingCount++;
      }
    } else if (r.verdict === 'P1') {
      p1++;
    } else {
      silent++;
    }
  }

  const pct = (n) => total > 0 ? `${Math.round((n / total) * 100)}% of audited` : '0% of audited';

  const setText = (id, val) => {
    const el = document.getElementById(id);
    if (el) el.textContent = val;
  };

  setText('metric-total-audited', total.toLocaleString());
  setText('metric-verified-real', real.toLocaleString());
  setText('metric-phase1-only', p1.toLocaleString());
  setText('metric-silent-count', silent.toLocaleString());
  setText('metric-real-share', pct(real));
  setText('metric-p1-share', pct(p1));
  setText('metric-silent-share', pct(silent));
  setText('metric-avg-ping', pingCount > 0 ? `Avg RTT ${Math.round(pingSum / pingCount)} ms` : 'Avg RTT — ms');
}

function setResultFilter(filter) {
  state.resultFilter = filter;
  document.querySelectorAll('.res-filter-btn').forEach(btn => {
    btn.setAttribute('aria-pressed', String(btn.getAttribute('data-filter') === filter));
  });
  renderResultsTable();
}

function renderVerdictPill(verdict) {
  if (verdict === 'REAL' || verdict === 'FRESH') {
    return `<span class="verdict-pill is-ok"><span class="status-dot is-ok" aria-hidden="true"></span>Responsive</span>`;
  }
  if (verdict === 'P1') {
    return `<span class="verdict-pill is-warn"><span class="status-dot is-warn" aria-hidden="true"></span>Phase-1</span>`;
  }
  return `<span class="verdict-pill is-bad"><span class="status-dot is-bad" aria-hidden="true"></span>Silent</span>`;
}

function renderResultsTable() {
  const tbody = document.getElementById('results-table-body');
  if (!tbody) return;

  let list = state.results;
  if (state.resultFilter === 'real') {
    list = list.filter(r => r.verdict === 'REAL' || r.verdict === 'FRESH');
  } else if (state.resultFilter === 'p1') {
    list = list.filter(r => r.verdict === 'P1');
  } else if (state.resultFilter === 'silent') {
    list = list.filter(r => r.verdict === 'SILENT');
  }

  if (list.length === 0) {
    tbody.innerHTML = `
      <tr>
        <td colspan="6" class="empty-state">
          ${state.results.length === 0 ? 'No probe results yet. Select a cluster on the map or probe nodes from the catalog.' : 'No entries match this filter'}
        </td>
      </tr>
    `;
    return;
  }

  const rank = r => (r.verdict === 'REAL' || r.verdict === 'FRESH') ? 1 : (r.verdict === 'P1' ? 2 : 3);
  const total = list.length;
  // shortcut: only the best 1000 rows are in the DOM; export has the full list.
  list = [...list].sort((a, b) => rank(a) - rank(b) || (a.ping_ms || 1e9) - (b.ping_ms || 1e9)).slice(0, 1000);
  const moreRow = total > list.length
    ? `<tr><td colspan="6" class="empty-state">Showing best ${list.length.toLocaleString()} of ${total.toLocaleString()} · export for the full list</td></tr>`
    : '';

  tbody.innerHTML = list.map(r => {
    const code = window.VPNBanGeo ? window.VPNBanGeo.resolveCountryCode(r.server) : (r.server.country_code || '');
    const ikeVal = r.ike === 'real' ? (r.ike_ms || 1) : (r.ike === 'p1' ? 5000 + (r.ike_ms || 0) : 99999);
    const wgVal = r.wg === 'real' ? (r.wg_ms || 1) : 99999;
    const ovpnVal = r.ovpn === 'real' ? (r.ovpn_ms || 1) : 99999;
    const verdictRank = (r.verdict === 'REAL' || r.verdict === 'FRESH') ? 1 : (r.verdict === 'P1' ? 2 : 3);

    const fmtProto = (status, ms) => {
      if (status === 'real') return `<span style="color: var(--status-ok);" class="tabular">OK · ${ms} ms</span>`;
      if (status === 'p1') return `<span style="color: var(--status-warn);" class="tabular">Phase-1 · ${ms} ms</span>`;
      if (status === 'skip') return `<span style="color: var(--text-muted);">Skipped</span>`;
      return `<span style="color: var(--text-muted);">Silent</span>`;
    };

    return `
      <tr>
        <td data-value="${escapeAttr(r.server.name || '')}">
          <div style="display: flex; align-items: center; gap: 8px;">
            <span class="iso-tag">${escapeHtml(code || 'VPN')}</span>
            <div>
              <div class="cell-primary">${escapeHtml(r.server.name)}</div>
              <div class="cell-sub">${escapeHtml(r.server.country || '')}</div>
            </div>
          </div>
        </td>
        <td data-value="${escapeAttr(r.server.ip || r.server.hostname)}">
          <div class="tabular" style="color: var(--accent);">${escapeHtml(r.server.ip || 'Unresolved')}</div>
          <div class="cell-sub">${escapeHtml(r.server.hostname)}</div>
        </td>
        <td data-value="${ikeVal}">${fmtProto(r.ike, r.ike_ms)}</td>
        <td data-value="${wgVal}">${fmtProto(r.wg, r.wg_ms)}</td>
        <td data-value="${ovpnVal}">${fmtProto(r.ovpn, r.ovpn_ms)}</td>
        <td data-value="${verdictRank}" style="text-align: end;">${renderVerdictPill(r.verdict)}</td>
      </tr>
    `;
  }).join('') + moreRow;
}

function setupSortableTable() {
  const table = document.getElementById('audit-table');
  if (!table) return;

  table.querySelectorAll('thead .th-sort-btn').forEach(btn => {
    btn.addEventListener('click', () => sortAuditTable(btn));
  });
}

function sortAuditTable(button) {
  const table = document.getElementById('audit-table');
  const tbody = document.getElementById('results-table-body');
  const status = document.getElementById('audit-sort-status');
  if (!table || !tbody || tbody.rows.length === 0 || tbody.rows[0].cells.length < 2) return;

  const th = button.closest('th');
  const direction = th.getAttribute('aria-sort') === 'ascending' ? 'descending' : 'ascending';

  for (const header of table.tHead.rows[0].cells) header.removeAttribute('aria-sort');
  th.setAttribute('aria-sort', direction);

  const index = th.cellIndex;
  const type = th.dataset.type || 'string';
  const factor = direction === 'ascending' ? 1 : -1;

  const rows = [...tbody.rows];
  rows.sort((a, b) => {
    const av = a.cells[index]?.dataset.value ?? a.cells[index]?.textContent.trim() ?? '';
    const bv = b.cells[index]?.dataset.value ?? b.cells[index]?.textContent.trim() ?? '';
    return factor * (type === 'number' ? Number(av) - Number(bv) : collator.compare(av, bv));
  });

  const move = typeof tbody.moveBefore === 'function'
    ? (row) => tbody.moveBefore(row, null)
    : (row) => tbody.appendChild(row);

  for (const row of rows) move(row);

  if (status) {
    status.textContent = `Sorted by ${button.textContent.trim()}, ${direction}, ${rows.length} rows`;
  }
}

// =========================================================================
// EXPORTS
// =========================================================================
async function exportData(format) {
  if (state.results.length === 0) {
    showToast('No probe results to export', 'info');
    return;
  }

  try {
    if (isWails()) {
      const savedPath = await window.go.main.App.SaveExportFile(format, state.results);
      if (savedPath) showToast(`Saved export to ${savedPath}`, 'success');
    } else {
      const resp = await fetch(`/api/export?format=${format}`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(state.results),
      });
      const blob = await resp.blob();
      const url = window.URL.createObjectURL(blob);
      const a = document.createElement('a');
      a.href = url;
      a.download = `vpnban-results.${format}`;
      document.body.appendChild(a);
      a.click();
      a.remove();
      window.URL.revokeObjectURL(url);
      showToast(`Exported vpnban-results.${format}`, 'success');
    }
  } catch (err) {
    console.error('Export error:', err);
    showToast('Export failed: ' + err, 'error');
  }
}

// =========================================================================
// CUSTOM HOSTLIST INGRESS
// =========================================================================
function setupDropzone() {
  const dz = document.getElementById('ingress-dropzone');
  if (!dz) return;

  dz.addEventListener('dragover', (e) => {
    e.preventDefault();
    dz.classList.add('is-dragover');
  });

  dz.addEventListener('dragleave', () => {
    dz.classList.remove('is-dragover');
  });

  dz.addEventListener('drop', (e) => {
    e.preventDefault();
    dz.classList.remove('is-dragover');
    if (e.dataTransfer.files && e.dataTransfer.files.length > 0) {
      handleFileSelected(e.dataTransfer.files);
    }
  });
}

function triggerFileUpload() {
  if (isWails()) {
    window.go.main.App.SelectFile().then(fileData => {
      if (fileData && fileData.content) parseAndStageCustomContent(fileData.content);
    }).catch(err => console.error(err));
  } else {
    const fileInput = document.getElementById('file-input');
    if (fileInput) fileInput.click();
  }
}

function handleFileSelected(files) {
  if (!files || files.length === 0) return;
  const reader = new FileReader();
  reader.onload = (e) => parseAndStageCustomContent(e.target.result);
  reader.readAsText(files[0]);
}

async function pasteFromClipboard() {
  try {
    const text = await navigator.clipboard.readText();
    if (text) {
      parseAndStageCustomContent(text);
    } else {
      showToast('Clipboard is empty', 'info');
    }
  } catch (err) {
    const pasted = prompt('Paste hostnames or JSON catalog:');
    if (pasted) parseAndStageCustomContent(pasted);
  }
}

async function parseAndStageCustomContent(content) {
  const allowPoison = document.getElementById('check-allow-poisoned')?.checked || false;
  showToast('Resolving endpoints', 'info');

  try {
    let nodes = [];
    if (isWails()) {
      nodes = await window.go.main.App.ParseCustomInput(content, allowPoison);
    } else {
      const resp = await fetch('/api/custom/parse', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ content, allowPoison }),
      });
      nodes = await resp.json();
    }

    state.customNodes = nodes || [];
    renderCustomStaging();

    const countElem = document.getElementById('custom-staged-count');
    if (countElem) countElem.textContent = String(state.customNodes.length);

    showToast(`Staged ${state.customNodes.length} endpoints`, 'success');
  } catch (err) {
    console.error('Custom parse error:', err);
    showToast('Failed to parse hostlist: ' + err, 'error');
  }
}

function renderCustomStaging() {
  const tbody = document.getElementById('custom-staging-body');
  if (!tbody) return;

  if (state.customNodes.length === 0) {
    tbody.innerHTML = `
      <tr>
        <td colspan="6" class="empty-state">Staging area is empty. Upload or paste a hostlist to resolve and verify endpoints.</td>
      </tr>
    `;
    return;
  }

  tbody.innerHTML = state.customNodes.map((node, i) => {
    let badge = `<span class="verdict-pill is-ok"><span class="status-dot is-ok" aria-hidden="true"></span>Resolved</span>`;
    if (node.status === 'POISONED_IP') {
      badge = `<span class="verdict-pill is-bad"><span class="status-dot is-bad" aria-hidden="true"></span>Poisoned DNS</span>`;
    } else if (node.status === 'FAILED') {
      badge = `<span class="verdict-pill is-muted"><span class="status-dot" aria-hidden="true"></span>Failed</span>`;
    }

    return `
      <tr>
        <td>${badge}</td>
        <td>
          <div class="cell-primary">${escapeHtml(node.hostname)}</div>
          <div class="cell-sub">${escapeHtml(node.resolved_ip || 'No IP')}</div>
        </td>
        <td>${escapeHtml(node.country || 'Unknown')}</td>
        <td style="color: var(--text-secondary);">${escapeHtml(node.architecture)}</td>
        <td class="tabular" style="color: var(--text-secondary);">UDP ${node.port}</td>
        <td style="text-align: end;">
          <button type="button" onclick="removeCustomNode(${i})" class="btn btn-ghost btn-icon" aria-label="Remove ${escapeAttr(node.hostname)}">
            <svg class="icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
              <path d="M18 6 6 18"/><path d="m6 6 12 12"/>
            </svg>
          </button>
        </td>
      </tr>
    `;
  }).join('');
}

function removeCustomNode(index) {
  state.customNodes.splice(index, 1);
  renderCustomStaging();
  const countElem = document.getElementById('custom-staged-count');
  if (countElem) countElem.textContent = String(state.customNodes.length);
}

function clearCustomStaging() {
  state.customNodes = [];
  renderCustomStaging();
  const countElem = document.getElementById('custom-staged-count');
  if (countElem) countElem.textContent = '0';
}

async function startProbingCustomList() {
  if (state.customNodes.length === 0) {
    showToast('Stage at least one endpoint first', 'info');
    return;
  }

  const targets = state.customNodes.map((n, i) => ({
    id: `custom-${i + 1}`,
    name: n.hostname,
    hostname: n.hostname,
    ip: n.resolved_ip,
    country: n.country,
    country_code: n.country_code || 'US',
    city: 'Custom',
    region: 'Custom Cluster',
    load: 10,
    status: 'online',
    protocols: ['WireGuard', 'IKEv2', 'OpenVPN'],
    latitude: n.latitude || 0,
    longitude: n.longitude || 0,
    provider: 'custom',
  }));

  switchView('results');
  await executeProbing(targets);
}

// =========================================================================
// UTILITIES
// =========================================================================
function escapeHtml(str) {
  if (!str) return '';
  return String(str)
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;')
    .replace(/'/g, '&#039;');
}

function escapeAttr(str) {
  return escapeHtml(str);
}

function showToast(message, type = 'info') {
  const container = document.getElementById('toast-container');
  if (!container) return;

  const dotClass = type === 'error' ? 'is-bad' : (type === 'success' ? 'is-ok' : 'is-probing');
  const toast = document.createElement('div');
  toast.className = 'toast-item';
  toast.innerHTML = `<span class="status-dot ${dotClass}" aria-hidden="true"></span><span>${escapeHtml(message)}</span>`;

  container.appendChild(toast);
  requestAnimationFrame(() => toast.classList.add('is-visible'));

  setTimeout(() => {
    toast.classList.remove('is-visible');
    setTimeout(() => toast.remove(), 240);
  }, 3600);
}
