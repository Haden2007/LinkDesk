const encoder = new TextEncoder();

function base64url(value) {
  return Uint8Array.from(atob(value.replace(/-/g, '+').replace(/_/g, '/') + '='), ch => ch.charCodeAt(0));
}

async function makeKey(base, salt, label, usage) {
  return crypto.subtle.deriveKey({
    name: 'HKDF', hash: 'SHA-256', salt, info: encoder.encode(`linkdesk-browser-v1/${label}`),
  }, base, { name: 'AES-GCM', length: 256 }, false, [usage]);
}

function nonce(sequence) {
  const result = new Uint8Array(12);
  new DataView(result.buffer).setUint32(8, sequence);
  return result;
}

function loadImage(bytes) {
  const url = URL.createObjectURL(new Blob([bytes], { type: 'image/jpeg' }));
  return new Promise((resolve, reject) => {
    const image = new Image();
    image.onload = () => { URL.revokeObjectURL(url); resolve(image); };
    image.onerror = () => { URL.revokeObjectURL(url); reject(new Error('无法解码兼容模式画面。')); };
    image.src = url;
  });
}

export function openRelay({ token, media }, onFrame, onEnd) {
  if (!media) throw new Error('请使用接收端生成的完整邀请，以启用兼容模式。');
  if (!window.crypto?.subtle || !window.WebSocket) throw new Error('兼容模式需要支持 WebSocket 和 Web Crypto 的 HTTPS 浏览器。');
  const url = new URL('/api/relay', location.href);
  url.protocol = location.protocol === 'https:' ? 'wss:' : 'ws:';
  const socket = new WebSocket(url, ['linkdesk-v1', `invite.${token}`]);
  socket.binaryType = 'arraybuffer';
  let sendKey, receiveKey;
  let sent = 0, received = 0, queued = 0;
  let connecting = true;
  let outgoing = Promise.resolve();
  let incoming = Promise.resolve();
  let closed = false;
  const timer = setTimeout(() => end('兼容连接超时，请检查网络和邀请。'), 14000);

  function close() {
    closed = true;
    clearTimeout(timer);
    socket.close();
  }

  function end(reason) {
    if (closed) return;
    close();
    onEnd(reason);
  }

  function send(data, pointer = false) {
    if (!sendKey || closed || socket.readyState !== 1 || (pointer && queued > 2)) return;
    queued++;
    outgoing = outgoing.then(async () => {
      if (closed) return;
      if (sent >= 0xffffffff) throw new Error('会话已达到传输上限，请重新连接。');
      const cipher = await crypto.subtle.encrypt({ name: 'AES-GCM', iv: nonce(sent++) }, sendKey, data);
      if (!closed) socket.send(cipher);
    }).catch(() => end('兼容连接传输失败。')).finally(() => { queued--; });
  }

  socket.onmessage = event => {
    incoming = incoming.then(async () => {
      if (closed) return;
      if (!receiveKey) {
        if (event.data.byteLength !== 32) throw new Error('兼容连接握手失败。');
        const base = await crypto.subtle.importKey('raw', base64url(media), 'HKDF', false, ['deriveKey']);
        [receiveKey, sendKey] = await Promise.all([
          makeKey(base, event.data, 'video', 'decrypt'), makeKey(base, event.data, 'input', 'encrypt'),
        ]);
        send(encoder.encode('start'));
        return;
      }
      if (received >= 0xffffffff) throw new Error('会话已达到传输上限，请重新连接。');
      const data = await crypto.subtle.decrypt({ name: 'AES-GCM', iv: nonce(received++) }, receiveKey, event.data);
      const image = await loadImage(data);
      if (closed) return;
      if (connecting) {
        connecting = false;
        clearTimeout(timer);
      }
      onFrame(image);
      send(new Uint8Array([0]));
    }).catch(problem => end(problem.message || '兼容连接失败。'));
  };
  socket.onclose = event => end(event.reason === 'busy' ? '电脑正在使用另一个浏览器会话。' :
    connecting ? '兼容连接失败，请核对邀请和网络。' : '兼容连接已中断，请重新连接。');
  return { send: (value, pointer) => send(encoder.encode(JSON.stringify(value)), pointer), close };
}
