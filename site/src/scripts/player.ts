import { stations } from '../data/stations';
import { spectrum, toggleVisualizer } from './spectrum';

const player = document.querySelector<HTMLElement>('#player')!;
const get = (id: string) => document.getElementById(id)!;
const volume = document.querySelector<HTMLInputElement>('#volume')!;
const list = get('station-list');
const tuneButtons = document.querySelectorAll<HTMLButtonElement>('[data-tune]');
let favorites = new Set<string>();
let selected = 0;
let audio: HTMLAudioElement | null = null;
let context: AudioContext | undefined;
// True while a station loads or plays. `audio` can also hold a stream that the browser paused.
let on = false;
let lastVolume = volume.value;
let filters: BiquadFilterNode[] = [];
let preset = 0;

// A compact set of curves from ui/model/eq_presets.go.
const frequencies = [70, 180, 320, 600, 1000, 3000, 6000, 12000, 14000, 16000];
const presets = [
  { name: 'Flat', gains: [0, 0, 0, 0, 0, 0, 0, 0, 0, 0] },
  { name: 'Rock', gains: [5, 4, 2, -1, -2, 2, 4, 5, 5, 5] },
  { name: 'Pop', gains: [-1, 2, 4, 5, 4, 1, -1, -1, 1, 2] },
  { name: 'Jazz', gains: [3, 4, 2, 1, -1, -1, 1, 2, 3, 4] },
  { name: 'Vocal', gains: [-2, -1, 1, 4, 5, 4, 2, 0, -1, -2] },
];

function playbackState(state: 'idle' | 'loading' | 'playing') {
  on = state !== 'idle';
  player.dataset.state = state;
  get('state').textContent = { idle: 'Stopped', loading: 'Buffering…', playing: 'Streaming' }[state];
  get('play').querySelector('span')!.textContent = on ? 'Stop' : 'Play';
  for (const button of tuneButtons) {
    const active = on && Number(button.dataset.tune) === selected;
    button.querySelector('[data-action]')!.textContent = active ? 'Stop' : 'Play';
    button.classList.toggle('active', active);
  }
}

function updateControls() {
  const station = stations[selected];
  const root = document.documentElement;
  root.style.setProperty('--station', station.accent);
  root.style.setProperty('--station-peak', station.peak);
  document.dispatchEvent(new Event('stationchange'));
  get('station-name').textContent = station.name;
  get('genre').textContent = station.genre;
  get('index').textContent = `${selected + 1}/${stations.length}`;
  player.style.setProperty('--offset', `${100 * selected / stations.length}%`);
  showFavorites();
  get('player-command').textContent = `cliamp ${station.url}.pls`;
  for (const button of tuneButtons) {
    button.setAttribute('aria-current', String(Number(button.dataset.tune) === selected));
  }
}

function disconnect() {
  const previous = audio;
  audio = null;
  if (previous) {
    previous.pause();
    previous.removeAttribute('src');
    previous.load();
  }
  for (const filter of filters) filter.disconnect();
  filters = [];
  get('elapsed').textContent = '00:00';
}

function stop(message = '') {
  disconnect();
  if (context?.state === 'running') void context.suspend();
  if (navigator.mediaSession) {
    navigator.mediaSession.playbackState = 'none';
    navigator.mediaSession.metadata = null;
  }
  get('playback-status').textContent = message;
  playbackState('idle');
  (get('eq') as HTMLButtonElement).disabled = !window.AudioContext;
  get('preset').textContent = presets[preset].name;
  updateControls();
  spectrum(null);
}

function start(withSpectrum = true, retry = true) {
  disconnect();
  takeMediaKeys(true);
  playbackState('loading');
  get('playback-status').textContent = '';
  const stream = new Audio();
  const station = stations[selected];
  audio = stream;
  stream.volume = Number(volume.value) / 100;
  let analyzer: AnalyserNode | null = null;
  if (withSpectrum && window.AudioContext) {
    try {
      context ??= new AudioContext();
      void context.resume().catch(() => {
        if (stream === audio) start(false, retry);
      });
      stream.crossOrigin = 'anonymous';
      analyzer = context.createAnalyser();
      analyzer.fftSize = 4096;
      analyzer.smoothingTimeConstant = 0.77;
      let output: AudioNode = context.createMediaElementSource(stream);
      for (const frequency of frequencies) {
        const filter = context.createBiquadFilter();
        filter.type = 'peaking';
        filter.frequency.value = frequency;
        filter.gain.value = presets[preset].gains[filters.length];
        output = output.connect(filter);
        filters.push(filter);
      }
      output.connect(analyzer).connect(context.destination);
    } catch {
      start(false, retry);
      return;
    }
  }
  function fail() {
    if (stream !== audio) return;
    // Only the visitor starts a stream again that the browser paused.
    if (!on) return stop();
    // A stream without CORS can play directly, but cannot feed Web Audio.
    if (analyzer && stream.error && !stream.currentTime) start(false, false);
    // A live stream has no end, so a stream that ends or stalls lost its connection.
    // A stream that did not play for 5 seconds gets only one more request.
    else if (retry || stream.currentTime > 5) start(true, false);
    else stop('This stream is unavailable. Try another station.');
  }
  stream.onerror = stream.onended = fail;
  // A server can accept a request and then send no data. The clock then stands still.
  // The timer also reads the clock, so a late `timeupdate` does not end a stream that plays.
  let timer = 0;
  let quiet = 0;
  function watch() {
    const from = stream.currentTime;
    clearTimeout(timer);
    clearTimeout(quiet);
    timer = window.setTimeout(() => (stream.currentTime < from + 1 ? fail() : watch()), 15000);
    quiet = window.setTimeout(buffering, 2000);
  }
  // The label follows the clock. Firefox sends no `waiting` when the data stops, and WebKit
  // also sends it during sound.
  let held = 0;
  function buffering() {
    if (stream !== audio || player.dataset.state === 'loading') return;
    held = stream.currentTime;
    playbackState('loading');
  }
  stream.onplay = watch;
  // A phone pauses the stream for a call and can resume it.
  stream.onpause = () => {
    if (stream !== audio || stream.ended) return;
    clearTimeout(timer);
    clearTimeout(quiet);
    playbackState('idle');
    get('elapsed').textContent = '00:00';
    spectrum(null);
    if (navigator.mediaSession) navigator.mediaSession.playbackState = 'paused';
  };
  stream.onwaiting = buffering;
  stream.onplaying = () => {
    if (stream !== audio) return;
    playbackState('playing');
    spectrum(analyzer);
    if (navigator.mediaSession) {
      navigator.mediaSession.metadata = new MediaMetadata({
        title: station.name,
        artist: 'cliamp radio',
        album: station.genre,
      });
      navigator.mediaSession.playbackState = 'playing';
    }
  };
  stream.ontimeupdate = () => {
    if (stream !== audio || !on) return;
    watch();
    if (player.dataset.state === 'loading' && stream.currentTime > held + 0.5) playbackState('playing');
    const seconds = Math.floor(stream.currentTime);
    get('elapsed').textContent = [Math.floor(seconds / 60), seconds % 60]
      .map((v) => String(v).padStart(2, '0'))
      .join(':');
  };
  stream.src = station.url;
  (get('eq') as HTMLButtonElement).disabled = !analyzer;
  get('preset').textContent = analyzer ? presets[preset].name : 'Off';
  updateControls();
  spectrum(null);
  stream.play().catch((error) => {
    if (stream !== audio) return;
    if (error.name === 'NotAllowedError') stop('Playback blocked. Press play to retry.');
    // The AbortError of a pause is not a failure.
    else if (error.name !== 'AbortError') fail();
  });
}

function tune(i: number) {
  if (i === selected && on) return stop();
  selected = (i + stations.length) % stations.length;
  revealSelection();
  start();
}
function revealSelection() {
  const viewport = list.getBoundingClientRect();
  const row = list.children[selected].getBoundingClientRect();
  if (row.top < viewport.top) list.scrollTop += row.top - viewport.top;
  if (row.bottom > viewport.bottom) list.scrollTop += row.bottom - viewport.bottom;
}
// Browsers stop the stream of a page that they keep for Back, and do not resume it.
addEventListener('pageshow', (event) => {
  if (event.persisted && audio) stop();
});
get('play').onclick = () => tune(selected);
get('prev').onclick = () => tune(selected - 1);
get('next').onclick = () => tune(selected + 1);
get('visualizer').onclick = toggleVisualizer;
get('eq').onclick = () => {
  preset = (preset + 1) % presets.length;
  const curve = presets[preset];
  get('preset').textContent = curve.name;
  filters.forEach((filter, i) => filter.gain.setTargetAtTime(curve.gains[i], filter.context.currentTime, 0.02));
};
get('browse').onclick = () => {
  const open = get('browse').getAttribute('aria-expanded') !== 'true';
  get('browse').setAttribute('aria-expanded', String(open));
  get('browse').title = open ? 'Collapse playlist' : 'Expand playlist';
  revealSelection();
};
for (const button of tuneButtons) {
  button.onclick = () => tune(Number(button.dataset.tune));
}
function showFavorites() {
  get('favorite').setAttribute('aria-pressed', String(favorites.has(stations[selected].slug)));
  stations.forEach(({ slug }, i) => list.children[i].classList.toggle('saved', favorites.has(slug)));
}
// The browser can block the storage. The favorites then last until the page closes.
function loadFavorites() {
  try {
    favorites = new Set<string>(JSON.parse(localStorage.getItem('favorites') ?? '[]'));
  } catch {}
  showFavorites();
}
get('favorite').onclick = () => {
  const { slug } = stations[selected];
  if (!favorites.delete(slug)) favorites.add(slug);
  try {
    localStorage.setItem('favorites', JSON.stringify([...favorites]));
  } catch {}
  showFavorites();
};
// Another tab changed the favorites, or a later page changed them before Back.
addEventListener('storage', loadFavorites);
addEventListener('pageshow', loadFavorites);
function changeVolume() {
  const value = Number(volume.value);
  const blocks = Math.round(value / 10);
  get('blocks').textContent = '█'.repeat(blocks) + '░'.repeat(10 - blocks);
  const db = value ? Math.round(20 * Math.log10(value / 100)) : 0;
  get('decibels').textContent = value ? `${db || '+0'} dB` : 'Muted';
  if (value) lastVolume = volume.value;
  if (audio) audio.volume = value / 100;
  get('mute').setAttribute('aria-label', value ? 'VOL: Mute' : 'VOL: Unmute');
  get('mute').title = value ? 'Mute volume' : 'Unmute volume';
}
get('mute').onclick = () => {
  volume.value = volume.value === '0' ? lastVolume : '0';
  changeVolume();
};
volume.oninput = changeVolume;

const dialog = document.createElement('dialog');
const placeholder = document.createElement('div');
dialog.className = 'radio-dialog';
dialog.setAttribute('aria-label', 'Expanded radio player');
player.after(dialog);
function expand(open: boolean) {
  const height = player.offsetHeight;
  player.classList.toggle('expanded', open);
  const label = open ? 'Collapse player' : 'Expand player';
  get('expand').setAttribute('aria-label', label);
  get('expand').title = label;
  if (open) {
    placeholder.style.height = `${height}px`;
    placeholder.style.gridArea = matchMedia('(max-width: 920px)').matches ? '2 / 1' : '1 / 2';
    player.before(placeholder);
    dialog.append(player);
    dialog.showModal();
  } else {
    dialog.before(player);
    placeholder.remove();
    dialog.close();
  }
  get('expand').focus({ preventScroll: true });
  revealSelection();
}
get('expand').onclick = () => expand(!dialog.open);
dialog.oncancel = () => expand(false);
document.addEventListener('click', (event) => {
  const target = event.target as Node;
  if (dialog.open && !player.contains(target)) expand(false);
});
const demo = document.querySelector<HTMLDialogElement>('#demo');
document.addEventListener('keydown', (event) => {
  // The open demo covers the page and handles its own keys.
  if (demo?.open) return;
  if (event.key === 'Escape' && get('browse').getAttribute('aria-expanded') === 'true') {
    event.preventDefault();
    get('browse').click();
    get('browse').focus();
  }
  if (event.altKey || event.ctrlKey || event.metaKey || event.repeat) return;
  const target = event.target as HTMLElement;
  if (target.closest('input, textarea, select, [contenteditable]')) return;
  // The expanded player covers the page. On the page, the keys work only while a station plays.
  if (dialog.open || player.contains(target)) {
    if (event.key === 'e') get('eq').click();
    if (event.key === 'f') get('favorite').click();
    if (event.key === 'v') toggleVisualizer();
    if (event.key === 'ArrowUp' || event.key === 'ArrowDown' || event.key === 'j' || event.key === 'k') {
      event.preventDefault();
      const delta = event.key === 'j' || event.key === 'ArrowDown' ? 1 : -1;
      const i = target.dataset.tune === undefined ? selected : Number(target.dataset.tune) + delta;
      (list.children[(i + stations.length) % stations.length] as HTMLButtonElement).focus();
    }
  } else if (!on) return;
  if (['.', '>'].includes(event.key)) tune(selected + 1);
  if ([',', '<'].includes(event.key)) tune(selected - 1);
  if (event.code === 'Space' && (target === document.body || target === dialog)) {
    event.preventDefault();
    tune(selected);
  }
});
// Without these handlers, the browser sends the media keys to the demo video.
function takeMediaKeys(take: boolean) {
  if (!navigator.mediaSession) return;
  const handle = (key: MediaSessionAction, action: () => void) =>
    navigator.mediaSession.setActionHandler(key, take ? action : null);
  handle('play', () => {
    if (!on) start();
  });
  handle('pause', () => stop());
  handle('stop', () => stop());
  handle('nexttrack', () => tune(selected + 1));
  handle('previoustrack', () => tune(selected - 1));
}
demo?.querySelector('video')?.addEventListener('play', () => {
  // The dialog can close before the video plays.
  if (!demo.open) return;
  if (audio) stop();
  takeMediaKeys(false);
});
demo?.addEventListener('close', () => takeMediaKeys(true));

changeVolume();
loadFavorites();
