'use strict';
const $ = id => document.getElementById(id);
const calm = matchMedia('(prefers-reduced-motion: reduce)').matches;

// ---------- settings, kept in a cookie ----------
const COOKIE = 'pubball';

function loadSettings() {
  const raw = document.cookie.split('; ').find(c => c.startsWith(COOKIE + '='));
  try { return JSON.parse(decodeURIComponent(raw.slice(COOKIE.length + 1))) || {}; } catch { return {}; }
}
function saveSettings() {
  const v = { location: $('location').value.trim(), radius: Number($('radius-num').value) };
  document.cookie = `${COOKIE}=${encodeURIComponent(JSON.stringify(v))}; max-age=31536000; path=/; samesite=lax`;
}
function showRadius(v) { $('radius-out').textContent = `${v || '?'} km`; }

const saved = loadSettings();
$('location').value = typeof saved.location === 'string' ? saved.location : '';
$('radius').value = $('radius-num').value = saved.radius > 0 ? saved.radius : 2;
showRadius($('radius-num').value);

$('radius').addEventListener('input', e => { $('radius-num').value = e.target.value; showRadius(e.target.value); saveSettings(); });
$('radius-num').addEventListener('input', e => { $('radius').value = e.target.value; showRadius(e.target.value); saveSettings(); });
$('location').addEventListener('input', saveSettings);
$('settings').addEventListener('input', () => { if (state === 'idle') setStatus('Grab the bottle and shake it.'); });
$('settings').addEventListener('submit', e => { e.preventDefault(); autoShake(); });

const later = () => document.querySelector('[name=when]:checked').value === 'later';
function whenChanged() {
  $('later').hidden = !later();
  if (later() && !$('date').value) {
    const d = new Date(), p = n => String(n).padStart(2, '0');
    $('date').value = `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())}`;
    $('time').value = '20:00';
  }
}
document.querySelectorAll('[name=when]').forEach(r => r.addEventListener('change', whenChanged));
whenChanged();

// ---------- asking the server ----------
let lastPub = '';

async function askForPub() {
  const res = await fetch('/api/pick', {
    method: 'POST', headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({
      location: $('location').value, radiusKm: Number($('radius-num').value),
      when: later() ? `${$('date').value}T${$('time').value}` : '', exclude: lastPub,
    }),
  }).catch(() => { throw new Error("Can't reach the server. Is it still running?"); });
  const data = await res.json().catch(() => ({}));
  if (!res.ok) throw new Error(data.error || 'Something went wrong. Shake again.');
  return data;
}

// ---------- the bottle ----------
// idle -> shaking (pressure builds, the pub is looked up) -> boom -> answer
let state = 'idle', pressure = 0, answer = null, auto = false;
const pos = { x: 0, y: 0, r: 0 }, target = { x: 0, y: 0 };
let grab = null;

function setStatus(text, error = false) {
  $('status').textContent = text;
  $('status').classList.toggle('error', error);
}

function invalidSettings() {
  if (!$('location').value.trim()) return [$('location'), 'Enter a city or an address first.'];
  const km = Number($('radius-num').value);
  if (!(km >= 0.1 && km <= 50)) return [$('radius-num'), 'The range must be between 0.1 and 50 km.'];
  if (later() && !($('date').value && $('time').value)) return [$('date'), 'Pick both a date and a time.'];
}

function start() {
  if (state === 'shaking' || state === 'boom') return state === 'shaking';
  if (state === 'answer') reset();
  const bad = invalidSettings();
  if (bad) {
    setStatus(bad[1], true);
    bad[0].focus();
    return false;
  }
  state = 'shaking';
  answer = null;
  $('fields').disabled = $('shake').disabled = true;
  setStatus('Keep shaking…');
  askForPub().then(a => { answer = a; }, err => { reset(); setStatus(err.message, true); });
  return true;
}

function reset() {
  state = 'idle'; pressure = 0; auto = false; grab = null; answer = null;
  target.x = target.y = 0;
  $('answer').hidden = true;
  $('answer').classList.remove('land');
  $('bottle').classList.remove('gone');
  $('fields').disabled = $('shake').disabled = false;
  $('shake').textContent = 'Shake it for me';
  $('fineprint').textContent = '';
  setStatus('Grab the bottle and shake it.');
}

function agitate(amount) {
  if (state === 'shaking') pressure = Math.min(100, pressure + amount);
}
function autoShake() { if (start()) auto = true; }

$('shake').addEventListener('click', () => { askMotion(); autoShake(); });

const bottle = $('bottle');
bottle.addEventListener('pointerdown', e => {
  if (e.button) return;
  e.preventDefault();
  askMotion();
  if (!start()) return;
  bottle.setPointerCapture(e.pointerId);
  grab = { x: e.clientX, y: e.clientY, lx: e.clientX, ly: e.clientY };
});
bottle.addEventListener('pointermove', e => {
  if (!grab) return;
  target.x = e.clientX - grab.x;
  target.y = e.clientY - grab.y;
  agitate(Math.min(6, Math.hypot(e.clientX - grab.lx, e.clientY - grab.ly) / 28));
  grab.lx = e.clientX; grab.ly = e.clientY;
});
const release = () => { grab = null; target.x = target.y = 0; };
bottle.addEventListener('pointerup', release);
bottle.addEventListener('pointercancel', release);

// Shaking the phone itself. Browsers only allow this over HTTPS.
let motionAsked = false;
function askMotion() {
  if (motionAsked) return;
  motionAsked = true;
  if (typeof DeviceMotionEvent !== 'undefined' && DeviceMotionEvent.requestPermission)
    DeviceMotionEvent.requestPermission().catch(() => {});
}
addEventListener('devicemotion', e => {
  const a = e.acceleration;
  if (!a || a.x === null) return;
  const force = Math.hypot(a.x, a.y, a.z);
  if (force < 12) return;
  if (state === 'idle' && $('location').value.trim() || state === 'shaking') {
    if (!start()) return;
    agitate(force / 8);
    if (!grab && !calm) { target.x = -a.x * 4; target.y = a.y * 4; setTimeout(() => { if (!grab) target.x = target.y = 0; }, 90); }
  }
});

// ---------- foam, glass and a cap ----------
const canvas = $('fx'), ctx = canvas.getContext('2d');
let bits = [];
function resize() {
  const d = Math.min(devicePixelRatio || 1, 2);
  canvas.width = innerWidth * d; canvas.height = innerHeight * d;
  ctx.setTransform(d, 0, 0, d, 0, 0);
}
addEventListener('resize', resize);
resize();

const rnd = (a, b) => a + Math.random() * (b - a);

function explode() {
  state = 'boom';
  auto = false;
  const box = bottle.getBoundingClientRect();
  bottle.classList.add('gone');
  grab = null; target.x = target.y = 0;
  if (!calm) {
    const cx = box.left + box.width / 2;
    const add = (kind, n, make) => { for (let i = 0; i < n; i++) bits.push({ kind, life: 0, rot: rnd(0, 6), spin: rnd(-9, 9), ...make() }); };
    const burst = (lo, hi) => { const a = rnd(0, Math.PI * 2), v = rnd(lo, hi); return { x: cx + rnd(-.3, .3) * box.width, y: rnd(box.top + box.height * .2, box.bottom), vx: Math.cos(a) * v, vy: Math.sin(a) * v - 260 }; };
    add('foam', 260, () => ({ ...burst(80, 950), r: rnd(5, 34), ttl: rnd(.9, 2.4), drag: 2.2, g: 500 }));
    add('beer', 150, () => ({ ...burst(200, 1200), r: rnd(2, 8), ttl: rnd(.7, 1.7), drag: .7, g: 1300 }));
    add('glass', 46, () => ({ ...burst(300, 1100), r: rnd(8, 30), ttl: 2.2, drag: .4, g: 1500, pts: [0, 1, 2, 3].map(i => [i * 1.57 + rnd(-.5, .5), rnd(.4, 1)]) }));
    bits.push({ kind: 'cap', x: cx, y: box.top, vx: rnd(-180, 180), vy: -1150, r: 17, life: 0, ttl: 3, drag: .2, g: 1300, rot: 0, spin: 14 });
  }
  setTimeout(showAnswer, calm ? 0 : 650);
}

function drawBits(dt) {
  ctx.clearRect(0, 0, innerWidth, innerHeight);
  for (const b of bits) {
    b.life += dt;
    b.vx -= b.vx * b.drag * dt;
    b.vy += (b.g - b.vy * b.drag) * dt;
    b.x += b.vx * dt; b.y += b.vy * dt; b.rot += b.spin * dt;
    ctx.globalAlpha = Math.max(0, Math.min(1, (b.ttl - b.life) * 2.5));
    ctx.save();
    ctx.translate(b.x, b.y);
    ctx.beginPath();
    if (b.kind === 'glass') {
      ctx.rotate(b.rot);
      b.pts.forEach(([a, r]) => ctx.lineTo(Math.cos(a) * r * b.r, Math.sin(a) * r * b.r));
      ctx.closePath();
      ctx.fillStyle = '#8a4812e6'; ctx.fill();
      ctx.strokeStyle = '#e8a75a'; ctx.stroke();
    } else if (b.kind === 'cap') {
      ctx.scale(1, Math.abs(Math.cos(b.rot)) * .8 + .2);
      ctx.arc(0, 0, b.r, 0, 7);
      ctx.fillStyle = '#f0c453'; ctx.fill();
      ctx.strokeStyle = '#8f5f12'; ctx.lineWidth = 3; ctx.stroke();
    } else {
      ctx.arc(0, 0, b.kind === 'foam' ? b.r * (1 + b.life * .4) : b.r, 0, 7);
      ctx.fillStyle = b.kind === 'foam' ? '#fff3d6' : '#eda52f'; ctx.fill();
    }
    ctx.restore();
  }
  ctx.globalAlpha = 1;
  bits = bits.filter(b => b.life < b.ttl && b.y < innerHeight + 80);
}

// ---------- the answer ----------
function link(href, text) {
  const a = document.createElement('a');
  a.href = href; a.textContent = text; a.target = '_blank'; a.rel = 'noopener noreferrer';
  return a;
}
const safeURL = u => /^https?:\/\//i.test(u || '');

function showAnswer() {
  const { pub } = answer, a = answer;
  state = 'answer';
  $('a-links').replaceChildren();
  if (pub) {
    lastPub = pub.id;
    $('a-kicker').textContent = later() ? 'You will go to' : 'Today you go to';
    $('a-name').textContent = pub.name;
    const km = pub.distanceKm < 1 ? `${Math.round(pub.distanceKm * 1000)} m away` : `${pub.distanceKm.toFixed(1)} km away`;
    $('a-where').textContent = pub.address ? `${pub.address} (${km})` : km;
    $('a-closes').textContent = pub.closes ? `Open until ${pub.closes}` : 'Open around the clock';
    if (safeURL(pub.mapsUrl)) $('a-links').append(link(pub.mapsUrl, 'Map'));
    if (safeURL(pub.website)) $('a-links').append(link(pub.website, 'Website'));
    setStatus(a.open === 1 ? 'It was the only one open.' : `Picked from ${a.open} open pubs.`);
  } else {
    $('a-kicker').textContent = 'Outlook not so good';
    $('a-name').textContent = 'No open pub';
    $('a-where').textContent = a.closed || a.unknown
      ? `${a.closed} closed, ${a.unknown} with unknown hours.` : 'There are no pubs in range.';
    $('a-closes').textContent = 'Try a wider range or another time.';
    setStatus('');
  }
  $('a-name').classList.toggle('long', $('a-name').textContent.length > 18);

  const notes = [`Checked for ${a.checkedAt} near ${a.location}.`];
  if (pub && a.unknown) notes.push(`${a.unknown} more skipped because their hours are unknown.`);
  if (a.holidayRisk) notes.push('Holiday hours may differ, so call ahead.');
  $('fineprint').textContent = notes.join(' ') + ' Data: ';
  $('fineprint').append(a.source === 'OpenStreetMap'
    ? link('https://www.openstreetmap.org/copyright', '© OpenStreetMap contributors') : a.source);

  $('answer').hidden = false;
  $('answer').classList.add('land');
  $('answer').focus({ preventScroll: true });
  if (innerWidth <= 760) $('stage').scrollIntoView({ behavior: calm ? 'auto' : 'smooth' });
  $('fields').disabled = $('shake').disabled = false;
  $('shake').textContent = 'Another bottle';
}

// ---------- animation loop ----------
let last = performance.now();
function frame(now) {
  const dt = Math.min(.05, (now - last) / 1000);
  last = now;
  if (state === 'shaking') {
    if (auto) {
      agitate(dt * 48);
      if (!calm) { target.x = Math.sin(now / 38) * 55; target.y = Math.cos(now / 51) * 40; }
    } else if (!grab && pressure < 100) {
      pressure -= dt * 6; // it settles if you stop
      if (pressure <= 0) pressure = 0;
    }
    if (pressure >= 100) {
      if (answer) explode();
      else setStatus('About to blow…');
    }
  }
  const k = Math.min(1, dt * 26);
  pos.x += (target.x - pos.x) * k;
  pos.y += (target.y - pos.y) * k;
  pos.r += (Math.max(-35, Math.min(35, (target.x - pos.x) * .5 + pos.x * .06)) - pos.r) * k;
  const tremble = calm || state !== 'shaking' ? 0 : pressure / 100 * 4;
  bottle.style.transform = `translate(${pos.x + rnd(-tremble, tremble)}px, ${pos.y + rnd(-tremble, tremble)}px) rotate(${pos.r}deg)`;
  $('foam').style.transform = `translateY(${350 - pressure * 4.6}px)`;
  $('pressure').firstElementChild.style.clipPath = `inset(0 ${100 - pressure}% 0 0)`;
  $('pressure').setAttribute('aria-valuenow', Math.round(pressure));
  if (bits.length) drawBits(dt);
  requestAnimationFrame(frame);
}
requestAnimationFrame(frame);
