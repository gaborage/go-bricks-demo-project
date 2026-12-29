// A dummy phone: connects, shows alerts, acknowledges them, and reconnects after a drop.
const $ = (id) => document.getElementById(id);
const base = location.pathname.replace(/\/phone\/?$/, '');
let socket = null;
let wanted = false;
let retry = 0;

function log(text) {
  const li = document.createElement('li');
  li.textContent = `${new Date().toLocaleTimeString()} ${text}`;
  $('log').prepend(li);
  while ($('log').children.length > 100) $('log').lastChild.remove();
}

function status(state, text) {
  $('status').dataset.state = state;
  $('status').textContent = text;
  $('toggle').textContent = wanted ? 'Disconnect' : 'Connect';
  $('bye').disabled = state !== 'on';
}

function send(message) {
  if (!socket || socket.readyState !== WebSocket.OPEN) return;
  const text = JSON.stringify(message);
  socket.send(text);
  log(`→ ${text}`);
}

function showAlert({ id, title, body }) {
  if (document.querySelector(`#alerts li[data-id="${id}"]`)) return; // sent again after a reconnect
  const li = document.createElement('li');
  li.dataset.id = id;
  const heading = document.createElement('strong');
  heading.textContent = title;
  const text = document.createElement('span');
  text.textContent = body;
  const button = document.createElement('button');
  button.textContent = 'Got it';
  // The alert leaves the screen on "acked", not on the tap: until then it can be tapped again.
  button.onclick = () => send({ type: 'ack', id });
  li.append(heading, text, button);
  $('alerts').prepend(li);
}

function connect() {
  clearTimeout(retry);
  const scheme = location.protocol === 'https:' ? 'wss' : 'ws';
  const ws = new WebSocket(`${scheme}://${location.host}${base}/devices/${$('device').value}/live`);
  socket = ws;
  let opened = false;
  status('wait', 'Connecting');
  ws.onopen = () => { opened = true; status('on', 'Connected'); log('connected'); };
  ws.onmessage = ({ data }) => {
    log(`← ${data}`);
    const message = JSON.parse(data);
    if (message.type === 'alert') showAlert(message.alert);
    if (message.type === 'acked') document.querySelector(`#alerts li[data-id="${message.id}"]`)?.remove();
  };
  ws.onclose = ({ code }) => {
    if (socket !== ws) return;
    socket = null;
    // A browser hides why a handshake failed; a native client sees the HTTP status.
    log(opened ? `closed with ${code}` : 'refused or unreachable');
    if (code === 1000) wanted = false; // the server said goodbye
    if (!wanted) return status('off', 'Disconnected');
    // A random wait, so phones dropped together do not come back together.
    const wait = 2000 + Math.random() * 3000;
    status('wait', `Reconnecting in ${Math.round(wait / 1000)}s`);
    retry = setTimeout(connect, wait);
  };
}

function disconnect() {
  wanted = false;
  clearTimeout(retry);
  const ws = socket;
  socket = null;
  if (ws) { ws.close(1000); log('disconnected'); }
  status('off', 'Disconnected');
}

$('toggle').onclick = () => {
  if (wanted) return disconnect();
  wanted = true;
  connect();
};
$('bye').onclick = () => send({ type: 'bye' });
$('device').onchange = () => { disconnect(); $('alerts').replaceChildren(); };
$('send').onsubmit = async (event) => {
  event.preventDefault();
  try {
    const response = await fetch(`${base}/devices/${$('device').value}/alerts`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ title: $('title').value, body: $('body').value }),
    });
    log(`POST alert answered ${response.status}`);
  } catch {
    log('POST alert failed: server unreachable');
  }
};
