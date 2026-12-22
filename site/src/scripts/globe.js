import * as d3 from 'd3-geo';
import { feature } from 'topojson-client';
import atlas from 'world-atlas/countries-110m.json';
import A2NUM from '../data/countries.json';
import PLACES from '../data/places.json';

const $ = (selector) => document.querySelector(selector);
const fmt = (n) => n.toLocaleString('en-US');
function rgbArr(hex) {
  return [1, 3, 5].map(function (i) {
    return parseInt(hex.substr(i, 2), 16);
  });
}
function rgb(hex) {
  return rgbArr(hex).join(',');
}
function toHex(arr) {
  return (
    '#' +
    arr
      .map(function (v) {
        v = Math.max(0, Math.min(255, Math.round(v)));
        return (v < 16 ? '0' : '') + v.toString(16);
      })
      .join('')
  );
}
function mix(a, b, t) {
  var x = rgbArr(a),
    y = rgbArr(b);
  return toHex(
    [0, 1, 2].map(function (i) {
      return x[i] + (y[i] - x[i]) * t;
    }),
  );
}

export function createGlobe(onFocus) {
  const reduce = matchMedia('(prefers-reduced-motion: reduce)').matches;
  var cv = $('#globe'),
    wrap = $('#globe-wrap'),
    empty = $('#globe-empty'),
    tip = $('#tip'),
    g = cv.getContext('2d');
  var dpr = Math.min(2, window.devicePixelRatio || 1);
  var proj = null,
    path = null,
    grat = null,
    sphere = { type: 'Sphere' },
    features = null,
    byId = {},
    marks = [],
    maxV = 1;
  var W = 0,
    H = 0,
    R = 0,
    cx = 0,
    cy = 0,
    rot = [-18, -14],
    dragging = false,
    last = null,
    t = 0,
    live = true;
  var visible = true,
    raf = 0,
    hover = false,
    lastDraw = 0;
  var DOT_MIN = 2.5,
    DOT_MAX = 11;
  var fly = null,
    sel = null,
    focusMark = null,
    focusAt = 0,
    holdUntil = 0,
    pendingFly = false,
    gesture = null,
    pressing = false;
  var FLY_MS = 1050,
    HOLD_MS = 3000;

  function clock() {
    return performance.now();
  }
  function setEmpty(msg) {
    empty.textContent = msg || '';
  }
  function init() {
    proj = d3.geoOrthographic().clipAngle(90);
    path = d3.geoPath(proj, g);
    grat = d3.geoGraticule10();
    features = feature(atlas, atlas.objects.countries).features;
    resize();
    draw();
    new ResizeObserver(function () {
      resize();
      draw();
    }).observe(wrap);
    new IntersectionObserver(function ([entry]) {
      visible = entry.isIntersecting;
      if (visible) {
        draw();
        start();
      }
    }).observe(wrap);
    bindPointer();
    watchDPR();
    /* A restored context is empty. With reduced motion, no frame loop draws it again. */
    cv.addEventListener('contextrestored', draw);
    document.addEventListener('omarchythemechange', draw);
    document.addEventListener('stationchange', draw);
  }
  function resize() {
    var r = wrap.getBoundingClientRect();
    W = Math.max(200, r.width);
    H = Math.max(200, r.height);
    dpr = Math.min(2, window.devicePixelRatio || 1);
    cv.width = Math.round(W * dpr);
    cv.height = Math.round(H * dpr);
    R = Math.min(W, H) / 2 - 8;
    cx = W / 2;
    cy = H / 2;
    if (proj) proj.translate([cx, cy]).scale(R);
  }
  function markForCode(code) {
    for (var i = 0; i < marks.length; i++) if (marks[i].code === code) return marks[i];
    return null;
  }
  function setData(rows, isLive) {
    live = isLive;

    byId = {};
    maxV = 1;
    marks = [];
    rows.forEach(function (c) {
      var n = A2NUM[c.code],
        place = PLACES[c.code];
      if (n != null) byId[('00' + n).slice(-3)] = { n: c.n, name: c.name, code: c.code };
      /* The atlas has no shape for a small place such as Singapore. */
      else if (place) marks.push({ code: c.code, lon: place[0], lat: place[1], v: c.n, name: c.name });
      else return;
      if (c.n > maxV) maxV = c.n;
    });
    features.forEach(function (f) {
      var v = byId[String(f.id)];
      if (!v) return;
      var c = d3.geoCentroid(f);
      if (!c || isNaN(c[0])) return;
      marks.push({
        code: v.code,
        lon: c[0],
        lat: c[1],
        v: v.n,
        name: (f.properties && f.properties.name) || v.name,
      });
    });
    marks.sort(function (a, b) {
      return a.v - b.v;
    });
    if (sel) {
      focusMark = markForCode(sel);
      if (!focusMark) {
        sel = null;
        pendingFly = false;
      }
    }
    if (pendingFly && sel && focusMark) {
      pendingFly = false;
      selectMark(focusMark);
    } else onFocus(sel);
    setEmpty(rows.length ? '' : 'nobody is tuned in right now');
    draw();
  }
  function radiusFor(v) {
    return DOT_MIN + Math.sqrt(v / maxV) * (DOT_MAX - DOT_MIN);
  }
  function ensureVisible() {
    var card = wrap.closest ? wrap.closest('.globe-card') : null;
    if (!card) return;
    var r = card.getBoundingClientRect(),
      vh = window.innerHeight || document.documentElement.clientHeight || 0;
    if (r.height > vh - 16 || r.top < 8 || r.bottom > vh - 8) {
      try {
        card.scrollIntoView({ behavior: reduce ? 'auto' : 'smooth', block: 'center' });
      } catch (e) {
        card.scrollIntoView();
      }
    }
  }
  function flyTo(lon, lat) {
    /* Center a point on the visible face: d3 rotates by the negative of its coordinates. */
    var targetLon = ((-lon % 360) + 360) % 360;
    var targetLat = Math.max(-58, Math.min(58, -lat));
    var from0 = rot[0],
      delta = ((targetLon - from0 + 540) % 360) - 180;
    holdUntil = clock() + HOLD_MS;
    if (reduce) {
      rot = [from0 + delta, targetLat];
      fly = null;
      draw();
      return;
    }
    fly = { lon0: from0, dlon: delta, lat0: rot[1], lat1: targetLat, t0: clock(), dur: FLY_MS };
    start();
  }
  function selectMark(m) {
    if (!m) return false;
    sel = m.code;
    focusMark = m;
    focusAt = clock();
    ensureVisible();
    flyTo(m.lon, m.lat);
    onFocus(sel);
    return true;
  }
  function focus(code) {
    sel = code || null;
    var m = sel ? markForCode(sel) : null;
    if (!m) {
      pendingFly = !!sel;
      if (sel) ensureVisible();
      onFocus(sel);
      return !!sel;
    }
    pendingFly = false;
    return selectMark(m);
  }
  function clearFocus() {
    if (!sel && !focusMark && !pendingFly) return;
    sel = null;
    focusMark = null;
    pendingFly = false;
    focusAt = 0;
    fly = null;
    onFocus(sel);
    if (reduce) draw();
  }
  function draw() {
    if (!proj) return;
    proj.rotate(rot);
    /* A lost GPU context resets the transform, so set the pixel ratio for each frame. */
    g.setTransform(dpr, 0, 0, dpr, 0, 0);
    g.clearRect(0, 0, W, H);
    const css = getComputedStyle(document.documentElement);
    const accent = css.getPropertyValue('--accent').trim();
    const bg = css.getPropertyValue('--bg').trim();
    const fg = css.getPropertyValue('--fg').trim();
    var a = rgb(accent);
    var ocean = mix(bg, fg, 0.03),
      land = mix(bg, fg, 0.1),
      landLit = mix(bg, accent, 0.36),
      coast = mix(bg, fg, 0.18);
    g.beginPath();
    path(sphere);
    g.fillStyle = ocean;
    g.fill();
    g.beginPath();
    path(grat);
    g.strokeStyle = 'rgba(' + a + ',.08)';
    g.lineWidth = 0.6;
    g.stroke();
    if (features) {
      features.forEach(function (f) {
        var lit = !!byId[String(f.id)];
        g.beginPath();
        path(f);
        g.fillStyle = lit ? landLit : land;
        g.fill();
        g.strokeStyle = lit ? 'rgba(' + a + ',.32)' : coast;
        g.lineWidth = 0.6;
        g.stroke();
      });
      var rr = d3.geoRotation(rot);
      marks.forEach(function (m) {
        var rp = rr([m.lon, m.lat]);
        if (Math.abs(rp[0]) > 89) return;
        var p = proj([m.lon, m.lat]);
        if (!p) return;
        var facing = Math.cos((rp[0] * Math.PI) / 180) * Math.cos((rp[1] * Math.PI) / 180),
          depth = 0.45 + 0.55 * Math.max(0, facing);
        var rad = radiusFor(m.v),
          pulse = reduce ? 1 : 1 + 0.06 * Math.sin(t * 1.9 + m.lon * 0.05);
        g.beginPath();
        g.arc(p[0], p[1], rad * 2.4 * pulse, 0, Math.PI * 2);
        g.fillStyle = 'rgba(' + a + ',' + 0.1 * depth + ')';
        g.fill();
        g.beginPath();
        g.arc(p[0], p[1], rad * pulse, 0, Math.PI * 2);
        g.fillStyle = 'rgba(' + a + ',' + 0.9 * depth + ')';
        g.fill();
        g.lineWidth = 1;
        g.strokeStyle = 'rgba(' + rgb(bg) + ',.85)';
        g.stroke();
        if (m === focusMark) {
          var age = (clock() - focusAt) / 1000,
            glow = Math.max(0, 1 - age / 3);
          g.beginPath();
          g.arc(p[0], p[1], rad * 2.6 + 3, 0, Math.PI * 2);
          g.strokeStyle = 'rgba(' + a + ',' + (0.18 + 0.5 * glow).toFixed(3) + ')';
          g.lineWidth = 1.2;
          g.stroke();
        }
      });
    }
    g.beginPath();
    g.arc(cx, cy, R, 0, Math.PI * 2);
    g.strokeStyle = 'rgba(' + a + ',.28)';
    g.lineWidth = 1;
    g.stroke();
  }
  function frame(now) {
    raf = 0;
    if (!visible || reduce) return;
    if (fly) {
      var k = (now - fly.t0) / fly.dur;
      if (k > 1) k = 1;
      var e = k < 0.5 ? 4 * k * k * k : 1 - Math.pow(-2 * k + 2, 3) / 2;
      rot[0] = fly.lon0 + fly.dlon * e;
      rot[1] = fly.lat0 + (fly.lat1 - fly.lat0) * e;
      if (k >= 1) {
        rot[0] = fly.lon0 + fly.dlon;
        rot[1] = fly.lat1;
        fly = null;
      }
      lastDraw = now;
      t += 0.016;
      draw();
    } else if (now - lastDraw >= 33) {
      lastDraw = now;
      t += 0.033;
      /* A selected country stays in view, so the globe turns only without a selection. */
      if (!sel && !dragging && !hover && !pressing && !reduce && now > holdUntil) rot[0] += 0.32;
      draw();
    }
    raf = requestAnimationFrame(frame);
  }
  function start() {
    if (!raf && !reduce && features) raf = requestAnimationFrame(frame);
  }
  function label(name, n) {
    return name + '  ' + fmt(n) + (live ? ' listening' : ' sessions');
  }
  function markAt(mx, my) {
    if (!features) return null;
    var rr = d3.geoRotation(rot),
      best = null,
      bestD = 18;
    marks.forEach(function (m) {
      if (Math.abs(rr([m.lon, m.lat])[0]) > 89) return;
      var p = proj([m.lon, m.lat]);
      if (!p) return;
      var d = Math.hypot(p[0] - mx, p[1] - my);
      if (d < bestD) {
        bestD = d;
        best = m;
      }
    });
    return best;
  }
  function endDrag() {
    if (gesture && gesture.timer) clearTimeout(gesture.timer);
    pressing = false;
    dragging = false;
    last = null;
    gesture = null;
    cv.classList.remove('drag');
    cv.style.cursor = '';
  }
  function startDrag(e) {
    dragging = true;
    last = [e.clientX, e.clientY];
    fly = null;
    holdUntil = 0;
    cv.classList.add('drag');
  }
  function bindPointer() {
    cv.addEventListener('pointerdown', function (e) {
      var g = (gesture = { x: e.clientX, y: e.clientY, type: e.pointerType, scrolling: false, timer: 0 });
      /* A swipe on a touch screen belongs to the page. Only a clearly
         horizontal drag claims the gesture; vertical moves scroll. */
      if (e.pointerType !== 'touch') startDrag(e);
      else
        g.timer = setTimeout(function () {
          /* A finger held on the globe stops the spin; a swipe does not. */
          if (gesture !== g || dragging || g.scrolling) return;
          pressing = true;
          g.held = true;
        }, 200);
      try {
        cv.setPointerCapture(e.pointerId);
      } catch (x) {}
    });
    cv.addEventListener('pointerup', function (e) {
      var g = gesture;
      endDrag();
      if (g && g.type === 'touch' && !g.scrolling) holdUntil = clock() + HOLD_MS;
      if (!g || g.scrolling) return;
      if (Math.hypot(e.clientX - g.x, e.clientY - g.y) >= 10) return;
      var r = cv.getBoundingClientRect(),
        m = markAt(e.clientX - r.left, e.clientY - r.top);
      if (m) selectMark(m);
      else clearFocus();
    });
    cv.addEventListener('pointercancel', function () {
      var g = gesture;
      if (g && g.type === 'touch' && !g.scrolling) holdUntil = clock() + HOLD_MS;
      endDrag();
    });
    cv.addEventListener('pointerenter', function (e) {
      if (e.pointerType === 'mouse') hover = true;
    });
    cv.addEventListener('pointerleave', function (e) {
      if (e.pointerType !== 'mouse') return;
      hover = false;
      tip.style.opacity = 0;
      endDrag();
    });
    cv.addEventListener('pointermove', function (e) {
      if (gesture && !dragging && gesture.type === 'touch') {
        var dx = e.clientX - gesture.x,
          dy = e.clientY - gesture.y;
        if (Math.hypot(dx, dy) > 10) {
          if (gesture.timer) {
            clearTimeout(gesture.timer);
            gesture.timer = 0;
          }
          if (Math.abs(dy) > Math.abs(dx)) gesture.scrolling = true;
          else startDrag(e);
        }
      }
      if (dragging && last) {
        rot[0] += (e.clientX - last[0]) * 0.3;
        rot[1] = Math.max(-80, Math.min(80, rot[1] - (e.clientY - last[1]) * 0.3));
        last = [e.clientX, e.clientY];
        tip.style.opacity = 0;
        if (gesture && gesture.type === 'touch') holdUntil = clock() + 3000;
        if (reduce) draw();
        return;
      }
      if (e.pointerType !== 'mouse') return;
      if (!features) return;
      var r = cv.getBoundingClientRect(),
        mx = e.clientX - r.left,
        my = e.clientY - r.top;
      var best = markAt(mx, my),
        text = null;
      if (best) text = label(best.name, best.v);
      else if (Math.hypot(mx - cx, my - cy) <= R) {
        var inv = proj.invert([mx, my]);
        if (inv && !isNaN(inv[0])) {
          for (var i = 0; i < features.length; i++) {
            if (d3.geoContains(features[i], inv)) {
              var v = byId[String(features[i].id)];
              if (v) text = label((features[i].properties && features[i].properties.name) || v.name, v.n);
              break;
            }
          }
        }
      }
      cv.style.cursor = best ? 'pointer' : '';
      if (text) {
        tip.textContent = text;
        tip.style.left = e.clientX + 'px';
        tip.style.top = e.clientY + 'px';
        tip.style.opacity = 1;
      } else tip.style.opacity = 0;
    });
  }
  /* Moving the window to a screen with another pixel ratio resizes the bitmap. */
  function watchDPR() {
    if (!window.matchMedia) return;
    var mq = window.matchMedia('(resolution: ' + (window.devicePixelRatio || 1) + 'dppx)');
    var onChange = function () {
      resize();
      draw();
      watchDPR();
    };
    if (mq.addEventListener) mq.addEventListener('change', onChange, { once: true });
    else if (mq.addListener) mq.addListener(onChange);
  }
  init();
  return { setData, focus };
}
