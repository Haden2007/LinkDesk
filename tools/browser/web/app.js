import { openRelay } from './relay.js';

const status = document.querySelector('#status');
const error = document.querySelector('#error');
const form = document.querySelector('#connect-form');
const inviteInput = document.querySelector('#invitation');
const button = document.querySelector('#connect');
const welcome = document.querySelector('#welcome');
const stream = document.querySelector('#stream');
const screen = document.querySelector('#screen');
const relayScreen = document.querySelector('#relay-screen');
const textForm = document.querySelector('#text-input');
const remoteText = document.querySelector('#remote-text');
const streamStatus = document.querySelector('#stream-status');
const metrics = document.querySelector('#metrics');
const actions = document.querySelector('#actions');
const sessionStorageKey = 'linkdesk-browser-invitation';
const keyPattern = /^[\w-]{43}$/;
let active;

function setStatus(state, label) {
  status.dataset.state = state;
  status.textContent = label;
}

function readInvitation(text) {
  const value = text.trim();
  if (keyPattern.test(value)) return { token: value };
  let address;
  try { address = new URL(value); } catch { throw new Error('请输入完整的浏览器邀请。'); }
  if (address.origin !== location.origin) {
    throw new Error('请在邀请链接所属网页打开它。');
  }
  const fragment = new URLSearchParams(address.hash.slice(1));
  const token = fragment.get('invite');
  if (!token || !keyPattern.test(token)) throw new Error('请输入完整的浏览器邀请。');
  const media = fragment.get('media');
  return { token, media: media && keyPattern.test(media) ? media : undefined };
}

function currentInvite() {
  const token = new URLSearchParams(location.hash.slice(1)).get('invite');
  if (token && keyPattern.test(token)) {
    const invitation = location.href;
    history.replaceState(null, '', location.pathname + location.search);
    try { sessionStorage.setItem(sessionStorageKey, invitation); } catch { /* disabled storage */ }
    return invitation;
  }
  try { return sessionStorage.getItem(sessionStorageKey) ?? ''; } catch { return ''; }
}

async function request(path, token, options = {}) {
  const headers = new Headers(options.headers);
  headers.set('Authorization', `Bearer ${token}`);
  const response = await fetch(path, { ...options, headers, cache: 'no-store' });
  if (!response.ok) {
    const problem = new Error((await response.text()).trim() || `连接失败 (${response.status})`);
    problem.status = response.status;
    throw problem;
  }
  return response;
}

function gather(peer) {
  if (peer.iceGatheringState === 'complete') return Promise.resolve();
  return new Promise(resolve => {
    const done = () => {
      clearTimeout(timer);
      peer.removeEventListener('icegatheringstatechange', update);
      resolve();
    };
    const update = () => { if (peer.iceGatheringState === 'complete') done(); };
    const timer = setTimeout(done, 10500);
    peer.addEventListener('icegatheringstatechange', update);
    update();
  });
}

function finish(session, message) {
  if (active !== session) return;
  send({ kind: 'release' });
  active = undefined;
  clearInterval(session.stats);
  clearTimeout(session.connectDeadline);
  session.peer?.close();
  session.relay?.close();
  if (session.id) {
    request('/api/disconnect', session.token, { method: 'POST', body: session.id, keepalive: true }).catch(() => {});
  }
  if (document.fullscreenElement === stream) document.exitFullscreen().catch(() => {});
  screen.srcObject = null;
  relayScreen.hidden = true;
  screen.hidden = false;
  relayScreen.width = relayScreen.height = 0;
  textForm.hidden = true;
  remoteText.value = '';
  button.disabled = false;
  welcome.hidden = false;
  stream.hidden = metrics.hidden = actions.hidden = true;
  delete document.body.dataset.connected;
  error.hidden = !message;
  error.textContent = message || '';
  setStatus(message ? 'error' : 'idle', message ? '连接已结束' : '等待连接');
}

function showStream() {
  document.body.dataset.connected = '';
  welcome.hidden = true;
  stream.hidden = metrics.hidden = actions.hidden = false;
  stream.focus({ preventScroll: true });
}

async function beginRelay(session, reason) {
  if (active !== session || session.switching) return;
  if (!session.media) {
    finish(session, reason || '请使用接收端生成的完整邀请，以启用兼容模式。');
    return;
  }
  session.switching = true;
  clearTimeout(session.connectDeadline);
  clearInterval(session.stats);
  const peer = session.peer;
  session.peer = undefined;
  peer?.close();
  screen.srcObject = null;
  setStatus('connecting', '正在使用 HTTPS 兼容模式');
  streamStatus.textContent = '正在使用 HTTPS 兼容模式';
  streamStatus.hidden = false;
  if (session.id) {
    await request('/api/disconnect', session.token, { method: 'POST', body: session.id, signal: AbortSignal.timeout(4000) }).catch(() => {});
    session.id = undefined;
  }
  if (active !== session) return;
  let lastReport = performance.now();
  let frames = 0;
  const canvas = relayScreen.getContext('2d', { alpha: false });
  try {
    session.relay = openRelay(session, image => {
      if (active !== session) return;
      if (relayScreen.width !== image.width || relayScreen.height !== image.height) {
        relayScreen.width = image.width;
        relayScreen.height = image.height;
      }
      canvas.drawImage(image, 0, 0);
      if (relayScreen.hidden) {
        screen.hidden = true;
        relayScreen.hidden = false;
        showStream();
        setStatus('connected', '已连接');
        streamStatus.hidden = true;
        metrics.textContent = `${image.width}×${image.height}   ·   HTTPS 兼容模式`;
      }
      frames++;
      const now = performance.now();
      if (now - lastReport >= 1000) {
        metrics.textContent = `${image.width}×${image.height}   ·   ${Math.round(frames * 1000 / (now - lastReport))} FPS   ·   HTTPS 兼容模式`;
        frames = 0;
        lastReport = now;
      }
    }, problem => finish(session, problem));
  } catch (problem) {
    finish(session, problem.message || '兼容连接失败。');
  }
}

async function connect(invitation, mode) {
  const session = invitation;
  const { token } = session;
  active = session;
  button.disabled = true;
  error.hidden = true;
  setStatus('connecting', '正在连接');
  if (mode === 'relay' || !window.RTCPeerConnection) {
    await beginRelay(session);
    return;
  }
  try {
    const config = await (await request('/api/config', token, { signal: AbortSignal.timeout(12000) })).json();
    const peer = session.peer = new RTCPeerConnection({ iceServers: config.iceServers });
    peer.addTransceiver('video', { direction: 'recvonly' });
    session.input = peer.createDataChannel('input');
    session.pointer = peer.createDataChannel('pointer', { ordered: false, maxRetransmits: 0 });
    peer.addEventListener('track', event => {
      screen.srcObject = new MediaStream([event.track]);
      screen.play().catch(() => {});
    });
    peer.addEventListener('connectionstatechange', () => {
      if (active !== session || session.peer !== peer) return;
      switch (peer.connectionState) {
        case 'connected':
          setStatus('connected', '已连接');
          streamStatus.textContent = '等待电脑画面';
          session.stats ??= setInterval(() => showMetrics(session), 1000);
          break;
        case 'disconnected':
          setStatus('connecting', '正在恢复连接');
          streamStatus.textContent = '正在恢复连接';
          streamStatus.hidden = false;
          break;
        case 'failed':
        case 'closed':
          beginRelay(session, '连接已中断，请再试一次。');
      }
    });
    await peer.setLocalDescription(await peer.createOffer());
    await gather(peer);
    const answer = await (await request('/api/offer', token, {
      method: 'POST', headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(peer.localDescription), signal: AbortSignal.timeout(18000),
    })).json();
    if (active !== session || session.peer !== peer) {
      request('/api/disconnect', token, { method: 'POST', body: answer.session, keepalive: true }).catch(() => {});
      return;
    }
    session.id = answer.session;
    await peer.setRemoteDescription(answer.answer);
    if (active !== session) return;
    if (session.peer !== peer) return;
    session.connectDeadline = setTimeout(() => {
      if (!screen.videoWidth) beginRelay(session, '媒体连接超时，请检查两台设备能否直连。');
    }, 10000);
    showStream();
    metrics.textContent = '等待串流数据';
    streamStatus.hidden = false;
    stream.focus({ preventScroll: true });
  } catch (problem) {
    const message = problem instanceof Error ? problem.message : '连接失败';
    if ([401, 403, 409].includes(problem.status)) finish(session, message);
    else beginRelay(session, message);
  }
}

async function showMetrics(session) {
  try {
    const reports = await session.peer.getStats();
    const entries = [...reports.values()];
    const video = entries.find(item => item.type === 'inbound-rtp' && item.kind === 'video');
    const transport = entries.find(item => item.type === 'transport' && item.selectedCandidatePairId);
    const pair = transport && reports.get(transport.selectedCandidatePairId);
    const fields = [];
    if (video?.frameWidth && video.frameHeight) fields.push(`${video.frameWidth}×${video.frameHeight}`);
    if (video?.framesPerSecond !== undefined) fields.push(`${Math.round(video.framesPerSecond)} FPS`);
    if (pair?.currentRoundTripTime !== undefined) fields.push(`RTT ${Math.round(pair.currentRoundTripTime * 1000)} ms`);
    if (pair) {
      const localType = reports.get(pair.localCandidateId)?.candidateType;
      const remoteType = reports.get(pair.remoteCandidateId)?.candidateType;
      if (localType && remoteType) fields.push(localType === 'relay' || remoteType === 'relay' ? 'TURN 中继' : '直连');
    }
    if (active === session && fields.length) metrics.textContent = fields.join('   ·   ');
    if (active === session && screen.videoWidth && !screen.paused) streamStatus.hidden = true;
  } catch { /* connection closed between reports */ }
}

function send(event, pointer = false) {
  if (active?.relay) {
    active.relay.send(event, pointer);
    return;
  }
  const channel = pointer ? active?.pointer : active?.input;
  if (channel?.readyState === 'open' && (!pointer || channel.bufferedAmount < 2048)) {
    try { channel.send(JSON.stringify(event)); } catch { /* the data channel has closed */ }
  }
}

function position(event, outside) {
  const target = screen.hidden ? relayScreen : screen;
  const nativeWidth = screen.hidden ? relayScreen.width : screen.videoWidth;
  const nativeHeight = screen.hidden ? relayScreen.height : screen.videoHeight;
  if (!nativeWidth || !nativeHeight) return null;
  const area = target.getBoundingClientRect();
  const scale = Math.min(area.width / nativeWidth, area.height / nativeHeight);
  const width = nativeWidth * scale;
  const height = nativeHeight * scale;
  const x = (event.clientX - area.left - (area.width - width) / 2) / width;
  const y = (event.clientY - area.top - (area.height - height) / 2) / height;
  if (outside) return { x: Math.max(0, Math.min(x, 1)), y: Math.max(0, Math.min(y, 1)) };
  return x >= 0 && x <= 1 && y >= 0 && y <= 1 ? { x, y } : null;
}

const special = {
  Backspace: 8, Tab: 9, Enter: 13, ShiftLeft: 160, ShiftRight: 161, ControlLeft: 162, ControlRight: 163,
  AltLeft: 164, AltRight: 165, Pause: 19, CapsLock: 20, Escape: 27, Space: 32, PageUp: 33, PageDown: 34,
  End: 35, Home: 36, ArrowLeft: 37, ArrowUp: 38, ArrowRight: 39, ArrowDown: 40, Insert: 45, Delete: 46,
  MetaLeft: 91, MetaRight: 92, ContextMenu: 93, NumLock: 144, ScrollLock: 145,
  Semicolon: 186, Equal: 187, Comma: 188, Minus: 189, Period: 190, Slash: 191, Backquote: 192,
  BracketLeft: 219, Backslash: 220, BracketRight: 221, Quote: 222,
  NumpadMultiply: 106, NumpadAdd: 107, NumpadSubtract: 109, NumpadDecimal: 110, NumpadDivide: 111, NumpadEnter: 13,
};

function windowsKey(code) {
  if (/^Key[A-Z]$/.test(code)) return code.charCodeAt(3);
  if (/^Digit[0-9]$/.test(code)) return code.charCodeAt(5);
  if (/^Numpad[0-9]$/.test(code)) return 96 + Number(code.at(-1));
  if (/^F(?:[1-9]|1[0-2])$/.test(code)) return 111 + Number(code.slice(1));
  return special[code];
}

for (const type of ['keydown', 'keyup']) {
  stream.addEventListener(type, event => {
    const key = windowsKey(event.code);
    if (!key || !active || event.target !== stream) return;
    event.preventDefault();
    send({ kind: 'key', key, down: type === 'keydown' });
  });
}

stream.addEventListener('pointerdown', event => {
  if (textForm.contains(event.target)) return;
  const point = position(event, false);
  if (!point || event.button < 0 || event.button > 2 || !active || !event.isPrimary) return;
  event.preventDefault();
  stream.focus({ preventScroll: true });
  stream.setPointerCapture(event.pointerId);
  send({ kind: 'button', button: event.button, down: true, ...point });
});
stream.addEventListener('pointerup', event => {
  if (textForm.contains(event.target)) return;
  const point = position(event, true);
  if (!point || !event.isPrimary) return;
  send({ kind: 'button', button: event.button, down: false, ...point });
});
stream.addEventListener('pointermove', event => {
  if (textForm.contains(event.target)) return;
  const point = position(event, Boolean(event.buttons));
  if (point && event.isPrimary) send({ kind: 'move', ...point }, true);
});
stream.addEventListener('pointercancel', () => send({ kind: 'release' }));
stream.addEventListener('contextmenu', event => { if (!textForm.contains(event.target)) event.preventDefault(); });
stream.addEventListener('wheel', event => {
  if (textForm.contains(event.target)) return;
  const point = position(event, false);
  if (!point || !active) return;
  event.preventDefault();
  const scale = event.deltaMode === 1 ? 40 : event.deltaMode === 2 ? 120 : 1;
  send({ kind: 'wheel', scroll: -Math.round(event.deltaY * scale), hscroll: Math.round(event.deltaX * scale), ...point });
}, { passive: false });
stream.addEventListener('blur', () => send({ kind: 'release' }));
window.addEventListener('blur', () => send({ kind: 'release' }));
window.addEventListener('pagehide', () => { if (active) finish(active); });
document.addEventListener('visibilitychange', () => { if (document.hidden) send({ kind: 'release' }); });
document.querySelector('#fullscreen').addEventListener('click', async () => {
  try {
    if (document.fullscreenElement) await document.exitFullscreen();
    else await stream.requestFullscreen();
    stream.focus({ preventScroll: true });
  } catch { /* fullscreen may be unavailable in an embedded browser */ }
});
document.querySelector('#disconnect').addEventListener('click', () => { if (active) finish(active); });
document.querySelector('#keyboard').addEventListener('click', () => {
  textForm.hidden = false;
  remoteText.focus({ preventScroll: true });
});
document.querySelector('#close-keyboard').addEventListener('click', () => {
  textForm.hidden = true;
  stream.focus({ preventScroll: true });
});
textForm.addEventListener('submit', event => {
  event.preventDefault();
  const letters = Array.from(remoteText.value);
  for (let start = 0; start < letters.length; start += 48) {
    send({ kind: 'text', text: letters.slice(start, start + 48).join('') });
  }
  remoteText.value = '';
});

inviteInput.value = currentInvite();
form.addEventListener('submit', event => {
  event.preventDefault();
  if (active) return;
  try {
    const invitation = readInvitation(inviteInput.value);
    connect(invitation, document.querySelector('#connection-mode').value);
  } catch (problem) {
    error.hidden = false;
    error.textContent = problem instanceof Error ? problem.message : '邀请无效';
  }
});
