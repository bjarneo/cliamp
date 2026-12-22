const get = (id) => document.getElementById(id);
const fmt = (n) => n.toLocaleString('en-US');
let globe;
let latest;
let loaded = -Infinity;
let timer;

function focusCountry(code) {
  for (const button of get('countries').children) {
    button.setAttribute('aria-current', String(button.dataset.code === code));
  }
}

// Defer the atlas and projection code until the map is close to the viewport.
new IntersectionObserver(
  async ([entry]) => {
    clearInterval(timer);
    if (!entry.isIntersecting) return;
    refresh();
    timer = setInterval(refresh, 15000);
    if (globe) return;
    try {
      const { createGlobe } = await import('./globe.js');
      globe = createGlobe(focusCountry);
      if (latest) globe.setData(latest.rows, latest.live);
    } catch {
      get('globe-empty').textContent = 'Map unavailable. Reload the page to retry.';
    }
  },
  { rootMargin: '500px' },
).observe(get('stats'));

function addCountry(map, country, n) {
  const code = country.country_code;
  if (!code || !n) return;
  if (!map.has(code)) map.set(code, { code, name: country.country, n: 0 });
  map.get(code).n += n;
}

function renderStats(radio, playlists) {
  const active = new Map();
  const total = new Map();
  let listeners = 0;
  let tracks = 0;
  for (const [catalog, isPlaylist] of [
    [radio, false],
    [playlists, true],
  ]) {
    for (const station of Object.values(catalog?.stations ?? {})) {
      const n = station.active_listeners || 0;
      listeners += n;
      if (isPlaylist) tracks += n;
      for (const country of station.active_listener_countries ?? []) {
        addCountry(active, country, isPlaylist ? country.listeners : country.sessions);
      }
      if (!isPlaylist) {
        for (const country of station.top_countries ?? []) addCountry(total, country, country.sessions);
      }
    }
  }
  get('n-listeners').textContent = fmt(listeners);
  get('n-playlists').textContent = playlists ? fmt(tracks) : '–';
  get('n-countries').textContent = fmt(active.size);

  const live = active.size > 0;
  const rows = [...(live ? active : total).values()].sort((a, b) => b.n - a.n);
  get('country-label').textContent = live ? 'Listeners by country' : 'All-time radio sessions by country';
  const countries = get('countries');
  const focus = document.activeElement?.dataset.code;
  const buttons = rows.slice(0, 10).map((country) => {
    const button = document.createElement('button');
    button.dataset.code = country.code;
    button.textContent = country.name;
    const number = document.createElement('span');
    number.textContent = fmt(country.n);
    button.append(number);
    button.onclick = () => globe?.focus(country.code);
    return button;
  });
  countries.replaceChildren(...buttons);
  if (focus) buttons.find((b) => b.dataset.code === focus)?.focus({ preventScroll: true });
  latest = { rows, live };
  globe?.setData(rows, live);
}

async function stats(path) {
  const response = await fetch(`https://radio.cliamp.stream/${path}`, {
    cache: 'no-store',
    signal: AbortSignal.timeout(10000),
  });
  if (!response.ok) throw new Error(String(response.status));
  return response.json();
}

async function refresh() {
  const now = performance.now();
  // The 2 files are large, so load them about once each minute. After an error, the next tick tries again.
  if (document.hidden || now - loaded < 55000) return;
  try {
    const [radio, playlists] = await Promise.all([
      stats('statistics'),
      stats('tracks/statistics').catch(() => null),
    ]);
    renderStats(radio, playlists);
    if (playlists) loaded = now;
    get('stats-err').textContent = playlists ? '' : 'Playlist counts are unavailable.';
  } catch {
    get('stats-err').textContent = latest
      ? 'Live updates paused. The last counts appear below.'
      : 'Live statistics are unavailable. Retrying automatically.';
  }
}
