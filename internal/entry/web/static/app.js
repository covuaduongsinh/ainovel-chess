'use strict';

// ── State ──
const state = { snapshot: null, cc: null, grounding: { enabled: false, subject: '', sourceText: '' } };
const $ = (id) => document.getElementById(id);

function api(path, body) {
  return fetch(path, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: body ? JSON.stringify(body) : undefined,
  }).then(async (res) => {
    let data = {};
    try { data = await res.json(); } catch (_) {}
    if (!res.ok) throw new Error(data.error || ('Lỗi máy chủ (' + res.status + ')'));
    return data;
  });
}

function getJSON(path) {
  return fetch(path).then((r) => r.json());
}

let toastTimer = null;
function toast(msg, kind) {
  const t = $('toast');
  t.textContent = msg;
  t.className = 'toast' + (kind ? ' ' + kind : '');
  t.hidden = false;
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => { t.hidden = true; }, 4000);
}

function escapeHTML(s) {
  return String(s == null ? '' : s).replace(/[&<>"']/g, (c) => ({
    '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;',
  }[c]));
}

function fmtTime(ms) {
  if (!ms) return '--:--:--';
  const d = new Date(ms);
  return d.toLocaleTimeString('vi-VN', { hour12: false });
}

function nearBottom(el) { return el.scrollHeight - el.scrollTop - el.clientHeight < 60; }
function scrollDown(el) { el.scrollTop = el.scrollHeight; }

// ── SSE ──
function connect() {
  const es = new EventSource('/api/stream');
  es.onmessage = (e) => {
    let msg;
    try { msg = JSON.parse(e.data); } catch (_) { return; }
    handleMessage(msg);
  };
  es.onerror = () => { /* trình duyệt tự kết nối lại */ };
}

function handleMessage(msg) {
  switch (msg.type) {
    case 'snapshot': applySnapshot(msg.data); break;
    case 'event': applyEvent(msg.data); break;
    case 'stream': applyStream(msg.data); break;
    case 'done': toast('Phiên sáng tác đã dừng.'); break;
    case 'cocreate': onCoCreate(msg.data); break;
    case 'progress': onProgress(msg.data); break;
    default: break;
  }
}

// ── Snapshot render ──
const STATUS_VI = {
  COMPLETE: 'HOÀN THÀNH', REVIEW: 'ĐÁNH GIÁ', REWRITE: 'VIẾT LẠI',
  RUNNING: 'ĐANG VIẾT', READY: 'SẴN SÀNG',
};

function isFresh(s) {
  if (!s) return true;
  const p = s.Phase || '';
  return (p === '' || p === 'init') && (s.CompletedCount || 0) === 0 && !s.RecoveryLabel;
}

function applySnapshot(s) {
  state.snapshot = s;
  $('novelName').textContent = s.BookTitle || 'Chưa có tác phẩm';

  const badge = $('statusBadge');
  badge.textContent = STATUS_VI[s.StatusLabel] || s.StatusLabel || 'SẴN SÀNG';
  badge.className = 'status-badge ' + statusClass(s);

  $('modelValue').textContent = (s.ModelName || '—') + (s.ThinkingLevel ? ' · ' + s.ThinkingLevel : '');
  $('modelMeta').title = 'Provider: ' + (s.Provider || '—');
  let cost = '$' + (s.TotalCostUSD || 0).toFixed(2);
  if (s.BudgetLimitUSD > 0) cost += ' / $' + s.BudgetLimitUSD.toFixed(0);
  $('costValue').textContent = cost;

  $('pgChapter').textContent = s.CurrentChapter || 0;
  $('pgDone').textContent = s.CompletedCount || 0;
  $('pgTotal').textContent = s.TotalChapters || 0;
  $('pgWords').textContent = (s.TotalWordCount || 0).toLocaleString('vi-VN');

  const vol = $('volumeLine');
  if (s.CurrentVolumeArc) { vol.hidden = false; vol.textContent = '📖 ' + s.CurrentVolumeArc + (s.NextVolumeTitle ? ' → ' + s.NextVolumeTitle : ''); }
  else vol.hidden = true;
  const rec = $('recoveryLine');
  if (s.RecoveryLabel && !s.IsRunning) { rec.hidden = false; rec.textContent = '⟲ Có thể khôi phục: ' + s.RecoveryLabel; }
  else rec.hidden = true;

  renderAgents(s.Agents || []);
  renderOutline(s.Outline || []);
  renderCharacters(s);
  renderDetail(s);
  updatePrimary(s);
}

function statusClass(s) {
  if (s.Phase === 'complete') return 'complete';
  if (s.RuntimeState === 'paused') return 'paused';
  if (s.Flow === 'reviewing') return 'review';
  if (s.Flow === 'rewriting' || s.Flow === 'polishing') return 'rewrite';
  if (s.IsRunning) return 'running';
  return '';
}

const AGENT_VI = { arbiter: 'Phán định', architect: 'Kiến trúc', writer: 'Người viết', editor: 'Biên tập' };
function renderAgents(agents) {
  const box = $('agents');
  if (!agents.length) { box.innerHTML = '<div class="agent-sub" style="color:var(--dim)">Chưa có hoạt động.</div>'; return; }
  box.innerHTML = agents.map((a) => {
    const active = a.State && a.State !== 'idle' && a.State !== '';
    const name = AGENT_VI[(a.Name || '').toLowerCase()] || a.Name || '?';
    const sub = a.Summary || a.Tool || a.TaskKind || '';
    return `<div class="agent ${active ? 'active' : ''}">
      <div class="agent-head"><span class="agent-name">${escapeHTML(name)}</span><span class="agent-state">${escapeHTML(a.State || 'idle')}</span></div>
      ${sub ? `<div class="agent-sub" title="${escapeHTML(sub)}">${escapeHTML(sub)}</div>` : ''}
    </div>`;
  }).join('');
}

function renderOutline(outline) {
  const pane = $('pane-outline');
  if (!outline.length) { pane.innerHTML = '<div style="color:var(--dim)">Chưa có đại cương.</div>'; return; }
  pane.innerHTML = outline.map((o) =>
    `<div class="ol-item"><span class="ol-ch">Chương ${o.Chapter}</span> <span class="ol-title">${escapeHTML(o.Title || '')}</span>
     ${o.CoreEvent ? `<div class="ol-core">${escapeHTML(o.CoreEvent)}</div>` : ''}</div>`
  ).join('');
}

function renderCharacters(s) {
  const pane = $('pane-characters');
  const chars = s.Characters || [];
  let html = '';
  if (chars.length) html += chars.map((c) => `<div class="char-item">${escapeHTML(c)}</div>`).join('');
  else html += '<div style="color:var(--dim)">Chưa có nhân vật.</div>';
  if (s.RecentSupporting && s.RecentSupporting.length) {
    html += `<div class="detail-row" style="margin-top:12px"><div class="dk">Phụ gần đây (${s.SupportingCount || 0})</div>
      <div class="dv">${s.RecentSupporting.map(escapeHTML).join(', ')}</div></div>`;
  }
  pane.innerHTML = html;
}

function renderDetail(s) {
  const rows = [];
  const add = (k, v) => { if (v) rows.push(`<div class="detail-row"><div class="dk">${k}</div><div class="dv">${escapeHTML(v)}</div></div>`); };
  add('Phase / Flow', (s.Phase || '-') + (s.Flow ? ' / ' + s.Flow : ''));
  add('Giới thiệu', s.Synopsis);
  add('Tiền đề', s.Premise);
  add('Tiến chương', s.AdvanceMode === 'review' ? 'Nghiệm thu từng chương' : 'Tự động');
  if (s.HasAdvanceHold) add('Đang tạm giữ', s.AdvanceHoldReason);
  add('Định hướng kết (Compass)', s.CompassDirection);
  add('Quy mô ước tính', s.CompassScale);
  add('Commit gần nhất', s.LastCommitSummary);
  add('Đánh giá gần nhất', s.LastReviewSummary);
  add('Checkpoint', s.LastCheckpointName);
  if (s.PendingRewrites && s.PendingRewrites.length) add('Chờ viết lại', s.PendingRewrites.join(', ') + (s.RewriteReason ? ' — ' + s.RewriteReason : ''));
  if (s.PendingSteer) add('Can thiệp đang chờ', s.PendingSteer);
  if (s.RecentSummaries && s.RecentSummaries.length) add('Tóm tắt gần đây', s.RecentSummaries.join(' | '));
  $('pane-detail').innerHTML = rows.join('') || '<div style="color:var(--dim)">Chưa có chi tiết.</div>';
}

function updatePrimary(s) {
  const input = $('mainInput');
  const btn = $('btnPrimary');
  $('btnAbort').hidden = !s.IsRunning;
  if (s.IsRunning) {
    btn.textContent = 'Can thiệp';
    input.placeholder = 'Nhập ý kiến can thiệp (vd: thêm một nhân vật phản diện)…';
  } else if (s.Phase === 'complete') {
    btn.textContent = 'Đã hoàn thành';
    input.placeholder = 'Tác phẩm đã hoàn thành. Có thể nhập để tiếp tục mở rộng…';
  } else if (isFresh(s)) {
    btn.textContent = 'Bắt đầu';
    input.placeholder = 'Nhập một câu yêu cầu sáng tác rồi nhấn Bắt đầu…';
  } else {
    btn.textContent = input.value.trim() ? 'Tiếp tục' : 'Khôi phục';
    input.placeholder = 'Nhập để tiếp tục, hoặc để trống rồi nhấn Khôi phục…';
  }
}

// ── Events ──
const evMap = new Map();
let evCounter = 0;
function makeEventNode(dto) {
  const node = document.createElement('div');
  node.className = eventClass(dto);
  node.innerHTML = `<span class="ev-time">${fmtTime(dto.time)}</span><span class="ev-cat">${escapeHTML(dto.category || '')}</span><span class="ev-sum">${escapeHTML(dto.summary || '')}</span>`;
  return node;
}
function eventClass(dto) {
  return 'event' + (dto.level ? ' level-' + dto.level : '') + (dto.running ? ' running' : '');
}
function applyEvent(dto) {
  if (!dto.summary) return;
  const box = $('events');
  const stick = nearBottom(box);
  if (dto.id && evMap.has(dto.id)) {
    const entry = evMap.get(dto.id);
    entry.node.className = eventClass(dto);
    entry.node.querySelector('.ev-sum').textContent = dto.summary;
  } else {
    const node = makeEventNode(dto);
    if (dto.id) evMap.set(dto.id, { node });
    box.appendChild(node);
    while (box.children.length > 400) { const first = box.firstChild; box.removeChild(first); }
  }
  if (stick) scrollDown(box);
}

function applyStream(d) {
  const box = $('stream');
  const stick = nearBottom(box);
  if (d.clear) { box.textContent = ''; return; }
  box.textContent += d.text || '';
  if (stick) scrollDown(box);
}

// ── Modal helpers ──
function openModal(html, opts) {
  const m = $('modal');
  m.className = 'modal' + (opts && opts.wide ? ' wide' : '');
  m.innerHTML = html;
  $('overlay').hidden = false;
}
function closeModal() { $('overlay').hidden = true; $('modal').innerHTML = ''; }
$('overlay').addEventListener('click', (e) => {
  if (e.target === $('overlay') && !$('overlay').dataset.locked) closeModal();
});

// ── Co-create ──
function openCoCreate(stage) {
  state.cc = { stage, deltas: { thinking: '', reply: '' }, round: null, started: false };
  if (stage) {
    renderCoCreate();
    api('/api/cocreate/open', { stage: true }).catch((e) => { toast(e.message, 'err'); closeModal(); });
  } else {
    // cold: hỏi ý tưởng ban đầu trước
    openModal(`<h2>Cộng tác lập kế hoạch</h2><div class="sub">Trò chuyện với AI để làm rõ ý tưởng, rồi bắt đầu sáng tác.</div>
      <label>Ý tưởng ban đầu của bạn</label>
      <textarea id="ccInitial" placeholder="vd: Một câu chuyện trinh thám lấy bối cảnh Hà Nội thập niên 1990…"></textarea>
      <div class="modal-actions"><button class="btn" onclick="closeModal()">Hủy</button>
      <button class="btn primary" id="ccBegin">Bắt đầu trò chuyện</button></div>`);
    $('ccBegin').onclick = () => {
      const initial = $('ccInitial').value.trim();
      if (!initial) return toast('Nhập ý tưởng ban đầu', 'err');
      state.cc.started = true;
      renderCoCreate();
      api('/api/cocreate/open', { stage: false, initial }).catch((e) => { toast(e.message, 'err'); closeModal(); });
    };
  }
}

function renderCoCreate() {
  const cc = state.cc;
  if (!cc) return;
  const title = cc.stage ? 'Cộng tác giai đoạn' : 'Cộng tác lập kế hoạch';
  const sub = cc.stage ? 'Lập kế hoạch hướng đi tiếp theo, rồi tiếp tục viết.' : 'Làm rõ yêu cầu cùng AI, rồi bắt đầu sáng tác.';
  const startLabel = cc.stage ? 'Áp dụng & tiếp tục' : 'Bắt đầu sáng tác';
  const conv = (cc.round && cc.round.history || []).map((m) => {
    if (m.role === 'system') return `<div class="cc-msg system">${escapeHTML(m.content)}</div>`;
    const role = m.role === 'assistant' ? 'AI' : 'Bạn';
    return `<div class="cc-msg ${m.role}"><div class="role">${role}</div><div class="body">${escapeHTML(m.content)}</div></div>`;
  }).join('');
  const live = [];
  if (cc.deltas.thinking) live.push(`<div class="cc-thinking">${escapeHTML(cc.deltas.thinking)}</div>`);
  if (cc.deltas.reply) live.push(`<div class="cc-msg assistant"><div class="role">AI</div><div class="body">${escapeHTML(cc.deltas.reply)}</div></div>`);
  const suggestions = (cc.round && cc.round.suggestions || []).map((s, i) =>
    `<button class="btn" data-sug="${i}">${escapeHTML((i + 1) + '. ' + s)}</button>`).join('');
  const draft = cc.round && cc.round.draft ? escapeHTML(cc.round.draft) : '<span style="color:var(--dim)">AI sẽ tổng hợp chỉ thị sáng tác tại đây.</span>';
  const canStart = cc.round && cc.round.canStart;

  openModal(`<h2>${title}</h2><div class="sub">${sub}</div>
    <div class="cocreate-grid">
      <div class="cc-col">
        <div class="cc-conv" id="ccConv">${conv}${live.join('')}</div>
        <div class="cc-suggest" id="ccSug">${suggestions}</div>
        <div style="display:flex;gap:8px;margin-top:8px">
          <textarea id="ccInput" rows="1" style="flex:1" placeholder="Nhập trả lời cho AI…"></textarea>
          <button class="btn" id="ccSend">Gửi</button>
        </div>
      </div>
      <div class="cc-col">
        <div style="font-size:12px;color:var(--accent);text-transform:uppercase;margin-bottom:6px">${cc.stage ? 'Hướng đi tiếp theo' : 'Chỉ thị sáng tác'}</div>
        <div class="cc-draft">${draft}</div>
      </div>
    </div>
    <div class="modal-actions">
      <button class="btn" id="ccCancel">Hủy</button>
      <button class="btn primary" id="ccStart" ${canStart ? '' : 'disabled'}>${startLabel}</button>
    </div>`, { wide: true });

  const convBox = $('ccConv'); if (convBox) scrollDown(convBox);
  $('ccSend').onclick = ccSend;
  $('ccInput').addEventListener('keydown', (e) => { if (e.key === 'Enter' && !e.shiftKey) { e.preventDefault(); ccSend(); } });
  $('ccCancel').onclick = () => { api('/api/cocreate/cancel').catch(() => {}); state.cc = null; closeModal(); };
  $('ccStart').onclick = () => {
    api('/api/cocreate/start').then(() => { state.cc = null; closeModal(); toast('Đã áp dụng. Bắt đầu sáng tác.', 'ok'); })
      .catch((e) => toast(e.message, 'err'));
  };
  document.querySelectorAll('#ccSug button').forEach((b) => {
    b.onclick = () => { $('ccInput').value = cc.round.suggestions[+b.dataset.sug]; $('ccInput').focus(); };
  });
}

function ccSend() {
  const input = $('ccInput');
  const text = input.value.trim();
  if (!text) return;
  input.value = '';
  state.cc.deltas = { thinking: '', reply: '' };
  if (state.cc.round) state.cc.round.history = (state.cc.round.history || []).concat([{ role: 'user', content: text }]);
  renderCoCreate();
  api('/api/cocreate/send', { text }).catch((e) => toast(e.message, 'err'));
}

function onCoCreate(d) {
  if (!state.cc) return;
  if (d.phase === 'delta') {
    state.cc.deltas[d.kind] = d.text;
    const box = $('ccConv');
    if (box) {
      // cập nhật tại chỗ phần live mà không dựng lại toàn modal (mượt hơn)
      renderCoCreateLive();
    }
    return;
  }
  if (d.phase === 'round') {
    state.cc.round = d;
    state.cc.deltas = { thinking: '', reply: '' };
    renderCoCreate();
    return;
  }
  if (d.phase === 'error') { toast('Cộng tác lỗi: ' + d.text, 'err'); return; }
  if (d.phase === 'closed') { /* server đã đóng phiên */ return; }
}

function renderCoCreateLive() {
  const box = $('ccConv');
  if (!box) return;
  // bỏ phần live cũ rồi vẽ lại
  box.querySelectorAll('.cc-live').forEach((n) => n.remove());
  const frag = document.createDocumentFragment();
  if (state.cc.deltas.thinking) {
    const t = document.createElement('div'); t.className = 'cc-thinking cc-live'; t.textContent = state.cc.deltas.thinking; frag.appendChild(t);
  }
  if (state.cc.deltas.reply) {
    const r = document.createElement('div'); r.className = 'cc-msg assistant cc-live';
    r.innerHTML = `<div class="role">AI</div><div class="body">${escapeHTML(state.cc.deltas.reply)}</div>`; frag.appendChild(r);
  }
  box.appendChild(frag);
  scrollDown(box);
}

// ── Progress (import / simulate) ──
let progressLog = [];
function onProgress(p) {
  progressLog.push(p);
  const log = $('progLog');
  if (log) {
    const line = document.createElement('div');
    line.className = 'pl' + (p.error ? ' err' : (p.done && !p.error ? ' done' : ''));
    line.textContent = `[${p.stage}] ${p.message}` + (p.total ? ` (${p.current}/${p.total})` : '') + (p.error ? ' — ' + p.error : '');
    log.appendChild(line);
    scrollDown(log);
  }
  if (p.done) {
    // Khởi động thành công thì đóng luôn: việc người dùng muốn xem tiếp là AI viết, không phải
    // một hộp thoại "Hoàn tất" chắn đường. Các job khác (nhập/phỏng tác) vẫn để người dùng tự đóng.
    if (p.job === 'start' && !p.error) return closeModal();
    if (p.job === 'import') importDecisionButtons(p.stage);
    const title = $('progTitle');
    if (title) title.textContent = p.error ? 'Đã dừng (lỗi)' : 'Hoàn tất';
    const cancel = $('progCancel');
    if (cancel) cancel.textContent = 'Đóng';
  }
}

function openProgressModal(heading) {
  progressLog = [];
  openModal(`<h2 id="progTitle">${escapeHTML(heading)}</h2><div class="sub">Tiến trình sẽ cập nhật theo thời gian thực.</div>
    <div class="proglog" id="progLog"></div>
    <div class="modal-actions"><button class="btn" id="progCancel">Dừng</button></div>`);
}

// ── Command modals ──
function openExport() {
  openModal(`<h2>Xuất file</h2><div class="sub">Hợp nhất các chương đã hoàn thành. Mặc định xuất 3 file: .md, .txt và .epub.</div>
    <label>Đường dẫn base (điền sẵn = trong thư mục tác phẩm; gõ hậu tố .md/.txt/.epub để chỉ xuất một định dạng)</label>
    <input type="text" id="exPath" placeholder="vd: D:\\truyen\\tac-pham" />
    <div class="field-row">
      <div><label>Từ chương</label><input type="number" id="exFrom" min="0" placeholder="đầu" /></div>
      <div><label>Đến chương</label><input type="number" id="exTo" min="0" placeholder="cuối" /></div>
    </div>
    <label class="opt" style="margin-top:12px"><input type="checkbox" id="exOver" /><span class="opt-label">Ghi đè nếu file đã tồn tại</span></label>
    <div class="modal-actions"><button class="btn" onclick="closeModal()">Hủy</button>
    <button class="btn primary" id="exGo">Xuất</button></div>`);
  // Điền sẵn đường dẫn base của dự án hiện tại (file trùng tên thư mục chứa).
  getJSON('/api/meta').then((m) => {
    if (m.exportBase && !$('exPath').value) $('exPath').value = m.exportBase;
  }).catch(() => {});
  $('exGo').onclick = () => {
    const body = {
      path: $('exPath').value.trim(),
      from: parseInt($('exFrom').value || '0', 10) || 0,
      to: parseInt($('exTo').value || '0', 10) || 0,
      overwrite: $('exOver').checked,
    };
    $('exGo').disabled = true;
    api('/api/export', body).then((r) => {
      closeModal();
      const files = r.files || [];
      const exts = files.map((f) => '.' + f.format).join(', ');
      toast(`✓ Đã xuất ${r.chapters} chương → ${files.length} file (${exts})`, 'ok');
    }).catch((e) => { $('exGo').disabled = false; toast(e.message, 'err'); });
  };
}

function openImport() {
  openModal(`<h2>Nhập truyện có sẵn</h2><div class="sub">Tách chương, phản suy tiền đề/nhân vật/đại cương từ một file .txt/.md, rồi viết tiếp.</div>
    <label>Đường dẫn file truyện (để trống nếu muốn tiếp tục lần nhập dở)</label>
    <input type="text" id="imPath" placeholder="vd: D:\\truyen\\tieu-thuyet.txt" />
    <label>Hướng dẫn tách chương (tùy chọn)</label>
    <input type="text" id="imGuide" placeholder="vd: Màn chuyển X cũng là một chương riêng" />
    <label class="opt" style="margin-top:12px"><input type="checkbox" id="imYes" /><span class="opt-label">Tự chấp nhận cách tách chương</span></label>
    <label class="opt"><input type="checkbox" id="imContinue" /><span class="opt-label">Nhập xong viết tiếp ngay</span></label>
    <div class="modal-actions"><button class="btn" onclick="closeModal()">Hủy</button>
    <button class="btn primary" id="imGo">Nhập</button></div>`);
  $('imGo').onclick = () => {
    startImportJob({
      path: $('imPath').value.trim(),
      guidance: $('imGuide').value.trim(),
      autoConfirm: $('imYes').checked,
      continueAfter: $('imContinue').checked,
    });
  };
}

// Các tùy chọn của lần nhập gần nhất, để các bước xác nhận sau đó không làm mất "viết tiếp ngay".
let importOpts = {};
function startImportJob(body) {
  importOpts = body;
  openProgressModal('Đang nhập truyện');
  api('/api/import', body).catch((e) => { closeModal(); toast(e.message, 'err'); });
}

// Pipeline nhập dừng chờ quyết định: thêm nút tương ứng vào hộp thoại tiến trình.
function importDecisionButtons(stage) {
  const bar = document.querySelector('#modal .modal-actions');
  if (!bar) return;
  const add = (label, extra) => {
    const b = document.createElement('button');
    b.className = 'btn primary';
    b.textContent = label;
    b.onclick = () => startImportJob({ continueAfter: importOpts.continueAfter, ...extra });
    bar.appendChild(b);
  };
  if (stage === 'awaiting_confirmation') add('Chấp nhận cách tách', { acceptSegmentation: true });
  if (stage === 'awaiting_story_status') {
    add('Truyện còn tiếp', { storyResolution: 'open' });
    add('Truyện đã kết', { storyResolution: 'closed' });
  }
}

// ── Nghiệm thu / mở lại / đồng bộ (mirror /review, /next, /reopen, /sync của TUI) ──
function openReview() {
  const s = state.snapshot || {};
  const review = s.AdvanceMode === 'review';
  openModal(`<h2>Nghiệm thu chương</h2>
    <div class="sub">Chế độ hiện tại: <b>${review ? 'nghiệm thu từng chương' : 'tự động'}</b></div>
    <div class="modal-actions">
      <button class="btn" id="rvMode">${review ? 'Chuyển sang tự động' : 'Bật nghiệm thu từng chương'}</button>
      <button class="btn primary" id="rvNext" ${review ? '' : 'disabled'}>Viết chương kế tiếp</button>
    </div>
    <label style="margin-top:16px">Chương đã bị sửa bên ngoài ứng dụng</label>
    <div class="modal-actions">
      <button class="btn" id="rvCheck">Kiểm tra</button>
      <button class="btn" id="rvSync">Đồng bộ</button>
    </div>
    ${s.Phase === 'complete' ? `<label style="margin-top:16px">Mở lại sách đã hoàn kết (hướng viết tiếp, tùy chọn)</label>
    <textarea id="rvDirection"></textarea>
    <div class="modal-actions"><button class="btn" id="rvReopen">Mở lại</button></div>` : ''}
    <div class="modal-actions"><button class="btn" onclick="closeModal()">Đóng</button></div>`);
  const run = (path, body, ok) => api(path, body).then((r) => { closeModal(); toast(ok(r), 'ok'); })
    .catch((e) => toast(e.message, 'err'));
  $('rvMode').onclick = () => run('/api/advance', { action: review ? 'review_off' : 'review_on' }, () => 'Đã đổi chế độ tiến chương');
  $('rvNext').onclick = () => run('/api/advance', { action: 'next' }, () => 'Đã cho phép viết chương kế tiếp');
  $('rvCheck').onclick = () => run('/api/sync', { checkOnly: true }, (r) =>
    r.chapters && r.chapters.length ? 'Chương bị sửa: ' + r.chapters.join(', ') : 'Không có chương nào bị sửa');
  $('rvSync').onclick = () => api('/api/sync', {}).then(() => openProgressModal('Đang đồng bộ chương'))
    .catch((e) => toast(e.message, 'err'));
  if ($('rvReopen')) {
    $('rvReopen').onclick = () => run('/api/reopen', { text: $('rvDirection').value.trim() }, () => 'Đã mở lại, bấm Khôi phục để viết tiếp');
  }
}

function openSimulate() {
  openModal(`<h2>Phỏng tác (mô phỏng văn phong)</h2><div class="sub">Đọc thư mục <code>./simulate</code> và tạo/ cập nhật hồ sơ phỏng tác.</div>
    <p style="font-size:13px;color:var(--muted)">Đặt các bài tham khảo (.txt/.md) vào thư mục <code>simulate/</code> trong thư mục khởi chạy, rồi bấm Chạy.</p>
    <label>Hoặc nhập sẵn hồ sơ đã có (đường dẫn .json, tùy chọn)</label>
    <input type="text" id="simImport" placeholder="vd: D:\\profile.json (để trống nếu phân tích thư mục simulate)" />
    <div class="modal-actions"><button class="btn" onclick="closeModal()">Hủy</button>
    <button class="btn primary" id="simGo">Chạy</button></div>`);
  $('simGo').onclick = () => {
    const imp = $('simImport').value.trim();
    const call = imp ? api('/api/importsim', { text: imp }) : api('/api/simulate');
    call.then(() => openProgressModal(imp ? 'Đang nhập hồ sơ phỏng tác' : 'Đang tạo hồ sơ phỏng tác'))
      .catch((e) => toast(e.message, 'err'));
  };
}

function openVideo() {
  const products = [
    ['concept', 'Concept / art direction'],
    ['character', 'Thiết kế nhân vật'],
    ['prop', 'Đạo cụ'],
    ['consistency', 'Bảng nhất quán'],
    ['screenplay', 'Kịch bản'],
    ['storyboard', 'Phân cảnh'],
    ['animation', 'Chỉ đạo animation'],
    ['imageprompt', 'Bảng prompt ảnh'],
    ['videoprompt', 'Bảng prompt video'],
  ];
  const boxes = products.map(([id, label]) =>
    `<label class="opt"><input type="checkbox" class="vidProd" value="${id}" /><span class="opt-label">${label}</span></label>`
  ).join('');
  openModal(`<h2>Chuyển thành sản phẩm video</h2><div class="sub">Từ các chương đã hoàn thành, sinh kịch bản/phân cảnh/thiết kế cho làm video. Không chọn mục nào = chạy tất cả theo thứ tự.</div>
    <label>Sản phẩm</label>
    <div style="display:grid;grid-template-columns:1fr 1fr;gap:2px 12px;margin:6px 0">${boxes}</div>
    <label style="margin-top:8px">Cách đóng gói</label>
    <select id="vidGroup" style="width:100%">
      <option value="chapter">Theo chương — làm trọn từng chương, gói lồng theo tập (mặc định)</option>
      <option value="product">Theo loại sản phẩm — quét từng loại qua toàn bộ chương</option>
    </select>
    <div class="field-row">
      <div><label>Từ chương</label><input type="number" id="vidFrom" min="0" placeholder="đầu" /></div>
      <div><label>Đến chương</label><input type="number" id="vidTo" min="0" placeholder="cuối" /></div>
    </div>
    <label style="margin-top:10px">Gợi ý phong cách hình ảnh (tùy chọn)</label>
    <input type="text" id="vidStyle" placeholder="vd: anime điện ảnh, tông lạnh, ánh sáng tương phản" />
    <label class="opt" style="margin-top:12px"><input type="checkbox" id="vidOver" /><span class="opt-label">Ghi đè file đã tồn tại</span></label>
    <div class="modal-actions"><button class="btn" onclick="closeModal()">Hủy</button>
    <button class="btn primary" id="vidGo">Chạy</button></div>`);
  $('vidGo').onclick = () => {
    const chosen = Array.from(document.querySelectorAll('.vidProd:checked')).map((c) => c.value);
    const body = {
      products: chosen,
      grouping: $('vidGroup').value,
      from: parseInt($('vidFrom').value || '0', 10) || 0,
      to: parseInt($('vidTo').value || '0', 10) || 0,
      style: $('vidStyle').value.trim(),
      overwrite: $('vidOver').checked,
    };
    api('/api/adapt', body).then(() => openProgressModal('Đang chuyển thành sản phẩm video'))
      .catch((e) => toast(e.message, 'err'));
  };
}

// ── Truyện tranh ──

// Ước tính số khung sẽ phải sinh ảnh. Sinh ảnh là bước TỐN TIỀN duy nhất của tính năng
// này, nên con số phải hiện ra TRƯỚC khi bấm chạy — cùng tinh thần với ước tính ký tự của
// Sách nói. Giai đoạn 1 chưa nối API ảnh nên chi phí thực tế vẫn là 0.
// refreshComicCost hỏi máy chủ số khung THẬT (đếm từ prompts/) thay vì đoán.
// Con số quan trọng là số khung CÒN THIẾU: cơ chế bỏ-qua-nếu-đã-có làm chạy lại gần như
// miễn phí, nên báo tổng số khung sẽ doạ người dùng bằng tiền họ không phải trả.
const PAGES_PER_CHAPTER = 10;   // chỉ dùng khi CHƯA có dữ liệu thật
const PANELS_PER_PAGE = 5;

function refreshComicCost() {
  const el = $('cmcCost');
  if (!el) return;
  const from = parseInt($('cmcFrom').value || '0', 10) || 0;
  const to = parseInt($('cmcTo').value || '0', 10) || 0;
  const size = $('cmcImgSize') ? $('cmcImgSize').value : '1K';
  const model = $('cmcModel') && $('cmcModel').value ? $('cmcModel').value : '';

  const qs = `from=${from}&to=${to}&size=${encodeURIComponent(size)}&model=${encodeURIComponent(model)}`;
  fetch('/api/comic/estimate?' + qs).then((r) => r.json()).then((d) => {
    if (!d) { el.textContent = ''; return; }
    let html = '';

    // Cảnh báo model không làm được độ phân giải đã chọn — hiện TRƯỚC khi bấm Chạy.
    if (d.model && d.supportsSize === false) {
      html += `<div style="color:#e0a85e"><b>⚠ Model <code>${d.model}</code> không làm được ${d.size}</b>` +
        (d.modelSizes ? ` (chỉ ${d.modelSizes.join('/')})` : '') +
        `. Tham số độ phân giải sẽ bị bỏ qua. Muốn in 300 DPI hãy chọn <code>gemini-3.1-flash-image</code>.</div>`;
    }

    if (d.hasData) {
      const missing = d.missing || 0;
      const have = (d.totalPanels || 0) - missing;
      html += `<b>${d.chapters}</b> chương · <b>${d.totalPanels}</b> khung · đã có <b>${have}</b> · ` +
        `<b>còn thiếu ${missing}</b>`;
      if (typeof d.usdMissing === 'number') {
        html += ` → phải trả cho <b>${missing}</b> ảnh × $${d.usdPerImage} ≈ <b>$${d.usdMissing.toFixed(2)}</b>`;
      }
      html += `<br><span style="opacity:.75">Số khung đếm THẬT từ <code>prompts/</code>. ` +
        `Khung đã có ảnh không bị tính lại (trừ khi bật Ghi đè).</span>`;
    } else {
      const n = (from > 0 || to > 0) ? Math.max(0, (to || from) - (from || 1) + 1) : 0;
      const panels = n * PAGES_PER_CHAPTER * PANELS_PER_PAGE;
      html += `<span style="opacity:.75">Chưa chạy bước kịch bản nên chưa biết số khung thật. ` +
        (n ? `Giả định thô: ${n} chương × ${PAGES_PER_CHAPTER} trang × ${PANELS_PER_PAGE} khung ≈ <b>${panels}</b> khung.` : '') +
        ` Chạy bước <b>kịch bản</b> trước rồi mở lại để thấy con số thật.</span>`;
    }
    el.innerHTML = html;
  }).catch(() => { el.textContent = ''; });
}

// loadComicCred nạp cấu hình sinh ảnh và cho biết đã bật chưa.
function loadComicCred() {
  fetch('/api/comic/config').then((r) => r.json()).then((d) => {
    if (!d || !d.config) return;
    const c = d.config;
    const st = $('cmcCredState');
    if (st) {
      st.innerHTML = c.enabled
        ? '<b style="color:#7ac77a">đã bật</b> — khung sẽ có tranh thật'
        : '<b>chưa bật</b> — khung dùng ảnh giữ chỗ';
    }
    if ($('cmcKey')) $('cmcKey').placeholder = c.apiKey || 'dán khoá Gemini vào đây';
    const sel = $('cmcModel');
    if (sel && d.models) {
      sel.innerHTML = d.models.map((m) => `<option value="${m[0]}">${m[1]}</option>`).join('');
      if (c.model) sel.value = c.model;
    }
    if ($('cmcDialect') && c.dialect) $('cmcDialect').value = c.dialect;
    refreshComicCost();
  }).catch(() => {
    const st = $('cmcCredState');
    if (st) st.innerHTML = '<b style="color:#e08585">không đọc được cấu hình</b>';
  });
}

function saveComicCred() {
  const body = {
    apiKey: $('cmcKey').value.trim(),
    model: $('cmcModel') ? $('cmcModel').value : '',
    dialect: $('cmcDialect') ? $('cmcDialect').value : '',
  };
  return api('/api/comic/config', body).then(() => {
    $('cmcKey').value = '';
    loadComicCred();
    toast('Đã lưu cấu hình sinh ảnh');
  }).catch((e) => toast(e.message, 'err'));
}

// testComicImage sinh ĐÚNG MỘT ảnh nhỏ. Đây là bước bắt buộc trước khi chạy cả sách:
// sai khoá hoặc sai phương ngữ mà phát hiện muộn thì đã tốn cả trăm đô tiền ảnh.
function testComicImage() {
  const out = $('cmcTestOut');
  out.textContent = 'Đang sinh một ảnh thử… (có thể mất tới một phút)';
  fetch('/api/comic/test-image', { method: 'POST' }).then((r) => {
    if (!r.ok) return r.json().then((d) => { throw new Error(d.error || 'thất bại'); });
    return r.blob();
  }).then((blob) => {
    const url = URL.createObjectURL(blob);
    out.innerHTML = '<b style="color:#7ac77a">Kết nối tốt.</b> Ảnh thử:<br>' +
      `<img src="${url}" style="max-width:220px;border-radius:8px;margin-top:6px" />`;
  }).catch((e) => {
    out.innerHTML = `<b style="color:#e08585">Thất bại:</b> ${e.message}<br>` +
      '<span style="opacity:.8">Nếu báo lỗi 404 hoặc model không tồn tại, thử đổi Phương ngữ API sang <code>interactions</code>.</span>';
  });
}

function openComic() {
  const products = [
    ['style', 'Định hướng mỹ thuật'],
    ['character', 'Model sheet nhân vật'],
    ['script', 'Kịch bản trang → khung'],
    ['layout', 'Bố cục trang'],
    ['panelprompt', 'Bảng prompt khung'],
    ['page', 'Dàn trang + lồng chữ'],
    ['publish', 'Đóng gói xuất bản'],
  ];
  const boxes = products.map(([id, label]) =>
    `<label class="opt"><input type="checkbox" class="cmcProd" value="${id}" /><span class="opt-label">${label}</span></label>`
  ).join('');
  const formats = [
    ['pdf', 'PDF in ấn 300 DPI'],
    ['cbz', 'CBZ (truyện tranh số)'],
    ['epub', 'EPUB3 fixed-layout'],
  ];
  const fmtBoxes = formats.map(([id, label]) =>
    `<label class="opt"><input type="checkbox" class="cmcFmt" value="${id}" checked /><span class="opt-label">${label}</span></label>`
  ).join('');

  openModal(`<h2>Làm truyện tranh</h2><div class="sub">Từ các chương đã hoàn thành, dựng trang truyện tranh hoàn chỉnh: kịch bản trang→khung, bố cục, bong bóng thoại tiếng Việt, rồi đóng gói xuất bản. Không chọn mục nào = chạy tất cả.</div>
    <label>Sản phẩm</label>
    <div style="display:grid;grid-template-columns:1fr 1fr;gap:2px 12px;margin:6px 0">${boxes}</div>
    <div class="field-row">
      <div><label>Phong cách</label><select id="cmcPreset" style="width:100%"></select></div>
      <div><label>Khổ trang</label><select id="cmcPageSize" style="width:100%">
        <option value="a4">A4 (210×297mm)</option>
        <option value="b5">B5 (176×250mm)</option>
      </select></div>
    </div>
    <label style="margin-top:8px">Tinh chỉnh phong cách (tùy chọn)</label>
    <input type="text" id="cmcStyle" placeholder="vd: tông ấm màu mật ong, nét mềm, bối cảnh Havana 1900" />
    <div class="field-row">
      <div><label>Từ chương</label><input type="number" id="cmcFrom" min="0" placeholder="đầu" /></div>
      <div><label>Đến chương</label><input type="number" id="cmcTo" min="0" placeholder="cuối" /></div>
    </div>
    <label style="margin-top:8px">Định dạng xuất bản</label>
    <div style="display:grid;grid-template-columns:1fr 1fr;gap:2px 12px;margin:6px 0">${fmtBoxes}</div>
    <div class="field-row">
      <div><label>Lượt vẽ</label><select id="cmcPass" style="width:100%">
        <option value="nhap">Nháp — 1K, rẻ nhất (mặc định)</option>
        <option value="in">Bản in — 2K, chỉ cho chương đã chọn</option>
      </select></div>
      <div><label>Độ phân giải ảnh khung</label><select id="cmcImgSize" style="width:100%">
        <option value="1K">1K — đọc màn hình</option>
        <option value="2K">2K — in 300 DPI</option>
      </select></div>
      <div><label>Trần số ảnh mỗi lần chạy</label><input type="number" id="cmcMaxImg" min="0" placeholder="0 = không giới hạn" /></div>
    </div>
    <div class="sub" id="cmcCost" style="margin-top:8px"></div>
    <details id="cmcCredBox" style="margin-top:12px">
      <summary style="cursor:pointer">🎨 Sinh ảnh khung (Gemini) — <span id="cmcCredState">đang tải…</span></summary>
      <div style="margin-top:8px">
        <label>Khoá API Gemini</label>
        <input type="text" id="cmcKey" placeholder="để trống = giữ khoá hiện tại · nhập - để xoá" />
        <div class="field-row">
          <div><label>Model sinh ảnh</label><select id="cmcModel" style="width:100%"></select></div>
          <div><label>Phương ngữ API</label><select id="cmcDialect" style="width:100%">
            <option value="generatecontent">generateContent (mặc định)</option>
            <option value="interactions">interactions (bản mới)</option>
          </select></div>
        </div>
        <div class="sub" style="margin-top:6px">
          Google đang có <b>hai</b> bề mặt API sinh ảnh. Nếu phương ngữ mặc định lỗi, đổi sang
          <code>interactions</code> rồi bấm Kiểm tra lại.
        </div>
        <div class="modal-actions" style="margin-top:8px">
          <button class="btn" id="cmcSaveCred">Lưu khoá</button>
          <button class="btn" id="cmcTest">Kiểm tra kết nối (1 ảnh)</button>
        </div>
        <div id="cmcTestOut" class="sub"></div>
      </div>
    </details>
    <label class="opt" style="margin-top:12px"><input type="checkbox" id="cmcOver" /><span class="opt-label">Ghi đè file đã tồn tại</span></label>
    <div class="modal-actions"><button class="btn" onclick="closeModal()">Hủy</button>
    <button class="btn primary" id="cmcGo">Chạy</button></div>`);

  loadComicCred();

  fetch('/api/comic/presets').then((r) => r.json()).then((d) => {
    const sel = $('cmcPreset');
    if (!sel || !d || !d.presets) return;
    sel.innerHTML = d.presets.map((p) => `<option value="${p.key}">${p.label}</option>`).join('');
  }).catch(() => {});

  // Đổi lượt vẽ thì tự đặt độ phân giải tương ứng — hai thứ này gắn liền nhau.
  if ($('cmcPass')) {
    $('cmcPass').addEventListener('change', () => {
      $('cmcImgSize').value = $('cmcPass').value === 'in' ? '2K' : '1K';
      refreshComicCost();
    });
  }
  ['cmcFrom', 'cmcTo', 'cmcImgSize', 'cmcModel'].forEach((id) => {
    const el = $(id);
    if (el) el.addEventListener('change', refreshComicCost);
    if (el) el.addEventListener('input', refreshComicCost);
  });
  refreshComicCost();

  // Nối các nút PHỤ một cách chịu lỗi. Trước đây một phần tử thiếu là `.onclick` ném lỗi,
  // và vì nút Chạy được nối SAU nên nó chết theo — hộp thoại trông bình thường mà bấm Chạy
  // không có gì xảy ra. Nút Chạy nay luôn được nối trước và không phụ thuộc khối cấu hình.
  const bind = (id, fn) => { const el = $(id); if (el) el.onclick = fn; };
  bind('cmcSaveCred', saveComicCred);
  bind('cmcTest', testComicImage);

  $('cmcGo').onclick = () => {
    const chosen = Array.from(document.querySelectorAll('.cmcProd:checked')).map((c) => c.value);
    const fmts = Array.from(document.querySelectorAll('.cmcFmt:checked')).map((c) => c.value);
    const body = {
      products: chosen,
      formats: fmts,
      preset: $('cmcPreset').value,
      pageSize: $('cmcPageSize').value,
      style: $('cmcStyle').value.trim(),
      from: parseInt($('cmcFrom').value || '0', 10) || 0,
      to: parseInt($('cmcTo').value || '0', 10) || 0,
      imageSize: $('cmcImgSize').value,
      artPass: $('cmcPass') ? $('cmcPass').value : 'nhap',
      maxImages: parseInt($('cmcMaxImg').value || '0', 10) || 0,
      overwrite: $('cmcOver').checked,
    };
    api('/api/comic', body).then(() => openProgressModal('Đang làm truyện tranh'))
      .catch((e) => toast(e.message, 'err'));
  };
}

// ── Sách nói (Vbee TTS) ──

// Ước lượng số ký tự sẽ gửi Vbee cho một phạm vi chương. Vbee tính tiền theo KÝ TỰ nên
// người dùng cần thấy con số này TRƯỚC khi bấm chạy.
function estimateAudiobookChars(from, to) {
  const s = state.snapshot || {};
  const doneChaps = s.CompletedChapters || 0;
  const words = s.TotalWordCount || 0;
  if (!doneChaps || !words) return 0;
  const lo = from > 0 ? from : 1;
  const hi = to > 0 ? Math.min(to, doneChaps) : doneChaps;
  const n = Math.max(0, hi - lo + 1);
  // Tiếng Việt trung bình ~5,5 ký tự cho mỗi "từ" (đã tính khoảng trắng).
  return Math.round((words / doneChaps) * n * 5.5);
}

function audiobookRange() {
  return {
    from: parseInt($('abFrom').value || '0', 10) || 0,
    to: parseInt($('abTo').value || '0', 10) || 0,
  };
}

function refreshAudiobookCost() {
  const { from, to } = audiobookRange();
  const chars = estimateAudiobookChars(from, to);
  const el = $('abCost');
  if (!el) return;
  el.textContent = chars
    ? `⚠ Vbee tính phí theo ký tự. Ước tính ~${chars.toLocaleString('vi-VN')} ký tự cho phạm vi này. Hãy thử "Đến chương = 1" trước.`
    : '⚠ Vbee tính phí theo ký tự. Hãy thử "Đến chương = 1" trước khi tạo cả sách.';
}

// Kho giọng đã nạp của nhóm đang xem. Ô "Mã giọng" mới là nguồn sự thật gửi đi —
// danh sách chỉ là công cụ tra cứu điền vào ô đó, nên dán tay luôn dùng được kể cả
// khi API danh sách giọng hỏng hoặc giọng không nằm trong nhóm đang chọn.
let vbeeVoices = [];

// maxVoiceOptions chặn số option dựng ra: nhóm "Cộng đồng" có hơn một nghìn giọng,
// đổ hết vào <select> vừa chậm vừa không cuộn nổi. Người dùng lọc để thu hẹp.
const maxVoiceOptions = 300;

function renderVoiceOptions() {
  const list = $('abVoiceList');
  if (!list) return;
  const q = ($('abVoiceFilter').value || '').trim().toLowerCase();
  const matched = q
    ? vbeeVoices.filter((v) => ((v.name || '') + ' ' + (v.code || '') + ' ' + (v.language_code || '')).toLowerCase().includes(q))
    : vbeeVoices;
  const shown = matched.slice(0, maxVoiceOptions);
  const current = ($('abVoice').value || '').trim();

  list.innerHTML = shown.map((v) => {
    const factor = v.credit_factor && v.credit_factor !== 1 ? ` ×${v.credit_factor}` : '';
    // Kèm ngôn ngữ vì kho giọng gồm nhiều thứ tiếng, và kèm mã vì nhiều giọng trùng
    // tên hiển thị mà chỉ khác mã (kiểu đọc, tần số lấy mẫu).
    const lang = v.language_code ? `[${v.language_code}] ` : '';
    const label = `${lang}${v.name || v.code} (${v.gender || '?'})${factor} — ${v.code}`;
    return `<option value="${escapeHTML(v.code)}"${v.code === current ? ' selected' : ''}>${escapeHTML(label)}</option>`;
  }).join('');

  let note = `${matched.length} giọng`;
  if (matched.length > shown.length) note += ` — đang hiện ${shown.length} đầu tiên, hãy gõ vào ô lọc để thu hẹp`;
  if (!matched.length) note = 'Không có giọng nào khớp bộ lọc';
  $('abVoiceCount').textContent = note;
}

function updateVoiceDemo() {
  const code = ($('abVoice').value || '').trim();
  const v = vbeeVoices.find((x) => x.code === code);
  $('abDemo').innerHTML = v && v.demo
    ? `<a href="${escapeHTML(v.demo)}" target="_blank" rel="noopener">🔊 Nghe thử miễn phí (không tốn tín dụng)</a>`
    : '';
}

function loadVbeeVoices() {
  const own = $('abVoiceOwn').value;
  $('abVoiceCount').textContent = 'Đang tải danh sách giọng…';
  $('abVoiceList').innerHTML = '';
  vbeeVoices = [];
  // ownership là tham số BẮT BUỘC của Vbee (thiếu thì trả 400), nên luôn gửi.
  getJSON(`/api/vbee/voices?ownership=${encodeURIComponent(own)}&limit=100`).then((d) => {
    if (d && d.error) throw new Error(d.error);
    vbeeVoices = (d && d.voices) || [];
    renderVoiceOptions();
    updateVoiceDemo();
  }).catch((e) => {
    // Endpoint danh sách giọng nằm ở host KHÁC endpoint TTS nên có thể hỏng riêng.
    // Ô "Mã giọng" vẫn dán tay được, nên sự cố ở đây không chặn việc tạo sách nói.
    vbeeVoices = [];
    $('abVoiceList').innerHTML = '';
    $('abVoiceCount').textContent = `Không tải được danh sách giọng (${e.message}) — vẫn dán mã giọng vào ô trên được.`;
  });
}

function openAudiobook() {
  openModal(`<h2>Tạo sách nói</h2><div class="sub">Đọc các chương đã hoàn thành thành tệp MP3 qua dịch vụ Vbee — mỗi chương một tệp, kèm danh sách phát. Kết quả nằm ở thư mục <code>audio/</code> của dự án.</div>

    <details id="abCreds" style="margin:10px 0;border:1px solid var(--line,#333);border-radius:6px;padding:8px">
      <summary style="cursor:pointer">Thông tin Vbee</summary>
      <div class="sub" style="margin:6px 0">Lấy App ID và Access Token tại <a href="https://studio.vbee.vn/apps" target="_blank" rel="noopener">studio.vbee.vn/apps</a> → mục Tích hợp API. Token hiển thị dạng che; để nguyên nếu không muốn đổi, gõ <code>-</code> để xóa. Lưu sẽ ghi lại <code>~/.ainovel/config.json</code> (các dòng chú thích <code>//</code> trong tệp sẽ bị lược bỏ).</div>
      <label>App ID</label><input type="text" id="abAppId" />
      <label style="margin-top:8px">Access Token</label><input type="password" id="abToken" />
      <label style="margin-top:8px">Webhook URL</label><input type="text" id="abWebhook" placeholder="https://example.com/vbee-callback" />
      <div class="sub" style="margin-top:4px">Ứng dụng chạy nội bộ nên không có URL công khai — ta gửi URL giữ chỗ rồi chủ động hỏi trạng thái. Nếu tài khoản từ chối, thay bằng một URL nhận-và-bỏ.</div>
      <div class="modal-actions" style="margin-top:8px">
        <button class="btn" id="abTest">Kiểm tra kết nối</button>
        <button class="btn" id="abSaveCreds">Lưu</button>
      </div>
    </details>

    <label>Mã giọng đọc</label>
    <input type="text" id="abVoice" placeholder="Dán mã giọng, vd hn_female_ngochuyen_full_48k-fhg" />
    <div class="sub" id="abDemo" style="margin-top:4px"></div>

    <div class="field-row" style="margin-top:8px">
      <div><label>Nhóm giọng</label><select id="abVoiceOwn">
        <option value="VBEE">Vbee (giọng chính thức)</option>
        <option value="COMMUNITY">Cộng đồng</option>
        <option value="PERSONAL">Cá nhân (giọng bạn tự tạo)</option>
      </select></div>
      <div><label>Lọc theo tên hoặc mã</label><input type="text" id="abVoiceFilter" placeholder="vd: ngọc, hanoi, news" /></div>
    </div>
    <select id="abVoiceList" size="8" style="width:100%;margin-top:6px"></select>
    <div class="sub" id="abVoiceCount" style="margin-top:4px"></div>

    <div class="field-row">
      <div><label>Từ chương</label><input type="number" id="abFrom" min="0" placeholder="đầu" /></div>
      <div><label>Đến chương</label><input type="number" id="abTo" min="0" placeholder="cuối" /></div>
    </div>
    <div class="field-row">
      <div><label>Tốc độ</label><input type="number" id="abSpeed" min="0.25" max="1.9" step="0.05" placeholder="1.0" /></div>
      <div><label>Bitrate</label><select id="abBitrate">
        <option value="128">128 kbps (mặc định)</option><option value="64">64 kbps</option>
        <option value="32">32 kbps</option><option value="16">16 kbps</option><option value="8">8 kbps</option>
      </select></div>
    </div>
    <div class="field-row">
      <div><label>Định dạng</label><select id="abFormat"><option value="mp3">mp3 (mặc định)</option><option value="wav">wav</option></select></div>
      <div><label>Tần số lấy mẫu</label><select id="abRate">
        <option value="24000">24000 Hz (mặc định)</option><option value="48000">48000 Hz</option>
        <option value="44100">44100 Hz</option><option value="32000">32000 Hz</option>
        <option value="22050">22050 Hz</option><option value="16000">16000 Hz</option><option value="8000">8000 Hz</option>
      </select></div>
    </div>
    <div class="sub" id="abFormatWarn" style="margin-top:4px"></div>

    <label class="opt" style="margin-top:12px"><input type="checkbox" id="abOver" /><span class="opt-label">Ghi đè tệp đã tồn tại (bỏ trống = chạy tiếp phần còn thiếu)</span></label>
    <div class="sub" id="abCost" style="margin-top:10px"></div>

    <div class="modal-actions"><button class="btn" onclick="closeModal()">Hủy</button>
    <button class="btn primary" id="abGo">Chạy</button></div>`);

  // Nạp cấu hình sẵn có rồi mới nạp danh sách giọng (để chọn đúng giọng mặc định).
  getJSON('/api/vbee/config').then((c) => {
    $('abAppId').value = c.configured ? c.appId : '';
    $('abToken').value = c.configured ? c.accessToken : '';
    $('abWebhook').value = c.webhookUrl || '';
    if (c.speed) $('abSpeed').value = c.speed;
    if (c.bitrate) $('abBitrate').value = String(c.bitrate);
    if (c.sampleRate) $('abRate').value = String(c.sampleRate);
    if (c.outputFormat) $('abFormat').value = c.outputFormat;
    $('abVoice').value = c.voiceCode || '';
    if (!c.configured) $('abCreds').open = true;
    loadVbeeVoices();
  }).catch(() => loadVbeeVoices());

  // Danh sách chỉ là công cụ tra cứu: chọn thì điền vào ô "Mã giọng", và ô đó mới là
  // thứ được gửi đi. Nhờ vậy dán tay một mã không có trong nhóm đang xem vẫn chạy được.
  $('abVoiceList').onchange = () => {
    $('abVoice').value = $('abVoiceList').value;
    updateVoiceDemo();
  };
  $('abVoice').oninput = () => { updateVoiceDemo(); renderVoiceOptions(); };
  $('abVoiceOwn').onchange = loadVbeeVoices;
  $('abVoiceFilter').oninput = renderVoiceOptions;

  const collectCreds = () => ({
    appId: $('abAppId').value.trim(),
    accessToken: $('abToken').value.trim(),
    webhookUrl: $('abWebhook').value.trim(),
    voiceCode: ($('abVoice').value || '').trim(),
    speed: parseFloat($('abSpeed').value || '0') || 0,
    bitrate: parseInt($('abBitrate').value, 10) || 0,
    sampleRate: parseInt($('abRate').value, 10) || 0,
    outputFormat: $('abFormat').value,
  });

  $('abSaveCreds').onclick = () => {
    api('/api/vbee/config', collectCreds())
      .then(() => toast('Đã lưu thông tin Vbee', 'ok'))
      .catch((e) => toast(e.message, 'err'));
  };

  $('abTest').onclick = () => {
    const btn = $('abTest');
    btn.disabled = true;
    btn.textContent = 'Đang kiểm tra…';
    // Lưu trước để máy chủ dùng đúng thông tin vừa nhập, rồi tổng hợp một câu ngắn
    // ở chế độ sync — không cần webhookUrl và gần như không tốn tín dụng.
    api('/api/vbee/config', collectCreds())
      .then(() => fetch('/api/vbee/preview', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ voice: ($('abVoice').value || '').trim(), text: 'Xin chào, đây là giọng đọc thử của Vbee.' }),
      }))
      .then(async (res) => {
        if (!res.ok) {
          let data = {};
          try { data = await res.json(); } catch (_) {}
          throw new Error(data.error || ('Lỗi máy chủ (' + res.status + ')'));
        }
        return res.blob();
      })
      .then((blob) => {
        const url = URL.createObjectURL(blob);
        const audio = new Audio(url);
        audio.onended = () => URL.revokeObjectURL(url);
        audio.play().catch(() => {});
        toast('Kết nối Vbee bình thường', 'ok');
      })
      .catch((e) => toast(e.message, 'err'))
      .finally(() => { btn.disabled = false; btn.textContent = 'Kiểm tra kết nối'; });
  };

  $('abFormat').onchange = () => {
    $('abFormatWarn').textContent = $('abFormat').value === 'wav'
      ? '⚠ Định dạng wav không nén: một chương dài có thể lên tới vài trăm MB.'
      : '';
  };
  $('abFrom').oninput = refreshAudiobookCost;
  $('abTo').oninput = refreshAudiobookCost;
  refreshAudiobookCost();

  $('abGo').onclick = () => {
    const { from, to } = audiobookRange();
    const voice = ($('abVoice').value || '').trim();
    if (!voice) return toast('Hãy chọn hoặc nhập mã giọng đọc', 'err');

    const done = (state.snapshot && state.snapshot.CompletedChapters) || 0;
    const hi = to > 0 ? Math.min(to, done) : done;
    const lo = from > 0 ? from : 1;
    const n = Math.max(0, hi - lo + 1);
    if (n > 5) {
      const chars = estimateAudiobookChars(from, to);
      const msg = `Sẽ đọc ${n} chương, ước tính ~${chars.toLocaleString('vi-VN')} ký tự tín dụng Vbee.\n\nBạn có chắc muốn chạy không?`;
      if (!window.confirm(msg)) return;
    }

    const body = {
      from, to, voice,
      speed: parseFloat($('abSpeed').value || '0') || 0,
      bitrate: parseInt($('abBitrate').value, 10) || 0,
      sampleRate: parseInt($('abRate').value, 10) || 0,
      outputFormat: $('abFormat').value,
      overwrite: $('abOver').checked,
    };
    api('/api/audiobook', body).then(() => openProgressModal('Đang tạo sách nói'))
      .catch((e) => toast(e.message, 'err'));
  };
}

function openGrounding() {
  const g = state.grounding;
  openModal(`<h2>Viết bám sát nhân vật có thật</h2><div class="sub">Neo truyện vào một nhân vật/chủ thể CÓ THẬT: giữ đúng tên, mốc thời gian, thành tựu, tính cách thật làm mỏ neo; phần phiêu lưu vẫn hư cấu tự do. Áp dụng cho lần "Bắt đầu" kế tiếp.</div>
    <label class="opt"><input type="checkbox" id="grEnabled" ${g.enabled ? 'checked' : ''} /><span class="opt-label">Bật chế độ bám sát nhân vật có thật</span></label>
    <label style="margin-top:12px">Tên nhân vật có thật</label>
    <input type="text" id="grSubject" placeholder="vd: Wilhelm Steinitz" value="${escapeHTML(g.subject)}" />
    <label style="margin-top:12px">Tư liệu tham khảo (dán tiểu sử/dữ kiện thật — để trống rồi bấm “Soạn hồ sơ” để AI soạn nháp)</label>
    <textarea id="grSource" rows="8" placeholder="Dán tiểu sử, mốc thời gian, thành tựu, tính cách… của nhân vật.">${escapeHTML(g.sourceText)}</textarea>
    <div class="sub" id="grNote" style="margin-top:6px"></div>
    <div class="modal-actions">
      <button class="btn" id="grDraft">✦ Soạn hồ sơ (AI)</button>
      <button class="btn" onclick="closeModal()">Hủy</button>
      <button class="btn primary" id="grSave">Lưu</button></div>`);
  $('grDraft').onclick = () => {
    const subject = $('grSubject').value.trim();
    if (!subject) return toast('Nhập tên nhân vật có thật trước', 'err');
    $('grDraft').disabled = true;
    $('grNote').textContent = '⏳ AI đang soạn nháp… (dựa vào trí nhớ mô hình, cần bạn kiểm chứng)';
    api('/api/dossier/draft', { subject }).then((r) => {
      $('grSource').value = r.markdown || '';
      $('grNote').textContent = '⚠ ' + (r.disclaimer || 'Bản nháp AI — hãy kiểm chứng và chỉnh sửa trước khi dùng.');
    }).catch((e) => toast(e.message, 'err')).finally(() => { $('grDraft').disabled = false; });
  };
  $('grSave').onclick = () => {
    state.grounding = {
      enabled: $('grEnabled').checked,
      subject: $('grSubject').value.trim(),
      sourceText: $('grSource').value.trim(),
    };
    closeModal();
    toast(state.grounding.enabled ? '✓ Đã bật bám sát nhân vật thật cho lần Bắt đầu kế tiếp' : 'Đã tắt bám sát nhân vật thật', 'ok');
  };
}

function openDiag() {
  openModal(`<h2>Chẩn đoán</h2><div class="sub">Đang phân tích sức khỏe sáng tác… có thể mất vài giây.</div><div id="diagBody">⏳ Đang chạy…</div>`);
  api('/api/diag').then((r) => renderDiag(r)).catch((e) => { $('diagBody').innerHTML = `<div class="errline">${escapeHTML(e.message)}</div>`; });
}
function renderDiag(r) {
  const rep = r.report || {};
  const st = rep.Stats || {};
  const findings = rep.Findings || [];
  let html = `<div class="diag-stats">
    <span>Chương: <b>${st.CompletedChapters || 0}/${st.TotalChapters || 0}</b></span>
    <span>Chữ: <b>${(st.TotalWords || 0).toLocaleString('vi-VN')}</b></span>
    <span>Đánh giá: <b>${st.ReviewCount || 0}</b></span>
    ${st.RewriteCount ? `<span>Viết lại: <b>${st.RewriteCount}</b></span>` : ''}
    ${st.AvgReviewScore ? `<span>Điểm TB: <b>${st.AvgReviewScore.toFixed(1)}</b></span>` : ''}
  </div>`;
  if (!findings.length) html += '<div class="checkline">✓ Không phát hiện vấn đề.</div>';
  else html += findings.map((f) => `<div class="finding ${f.Severity}">
    <div class="ft">[${f.Severity}] ${escapeHTML(f.Title)}</div>
    ${f.Evidence ? `<div class="fe">${escapeHTML(f.Evidence)}</div>` : ''}
    ${f.Suggestion ? `<div class="fs">→ ${escapeHTML(f.Suggestion)}</div>` : ''}
  </div>`).join('');
  if (r.exportPath) html += `<div class="sub" style="margin-top:12px">Báo cáo ẩn danh đã lưu: ${escapeHTML(r.exportPath)}</div>`;
  $('diagBody').innerHTML = html;
}

// ── Models ──
function openModels() {
  Promise.all([getJSON('/api/models'), getJSON('/api/thinking')]).then(([m, t]) => {
    const provOpts = (prov) => m.providers.map((p) => `<option value="${escapeHTML(p.name)}" ${p.name === prov ? 'selected' : ''}>${escapeHTML(p.name)}</option>`).join('');
    const thinkMap = {}; (t.roles || []).forEach((r) => thinkMap[r.role] = r);
    const rows = (m.roles || []).map((r) => {
      const tr = thinkMap[r.role] || { available: [], current: '' };
      const models = (m.providers.find((p) => p.name === r.provider) || { models: [] }).models;
      const modelOpts = models.map((mm) => `<option ${mm === r.model ? 'selected' : ''}>${escapeHTML(mm)}</option>`).join('') ||
        `<option selected>${escapeHTML(r.model || '')}</option>`;
      const thinkOpts = (tr.available || []).map((lv) => `<option value="${escapeHTML(lv)}" ${lv === tr.current ? 'selected' : ''}>${escapeHTML(lv)}</option>`).join('');
      return `<tr data-role="${r.role}" style="border-bottom:1px solid var(--border)">
        <td style="padding:6px 8px;font-weight:600">${escapeHTML(roleVi(r.role))}</td>
        <td style="padding:6px 8px"><select class="mProv">${provOpts(r.provider)}</select></td>
        <td style="padding:6px 8px"><input type="text" class="mModel" value="${escapeHTML(r.model || '')}" list="ml-${r.role}" style="width:200px"/>
          <datalist id="ml-${r.role}">${modelOpts}</datalist></td>
        <td style="padding:6px 8px"><select class="mThink"><option value="">(mặc định)</option>${thinkOpts}</select></td>
        <td style="padding:6px 8px"><button class="btn mApply">Áp dụng</button></td>
      </tr>`;
    }).join('');
    openModal(`<h2>Mô hình & mức suy luận</h2><div class="sub">Đổi mô hình theo vai trò. Thay đổi được ghi vào cấu hình.</div>
      <table style="width:100%;border-collapse:collapse;font-size:13px">
        <thead><tr style="color:var(--dim);text-align:left"><th style="padding:6px 8px">Vai trò</th><th>Provider</th><th>Mô hình</th><th>Suy luận</th><th></th></tr></thead>
        <tbody>${rows}</tbody></table>
      <div class="modal-actions">
        <button class="btn mAuto" data-preset="standard">Tự chọn: Chuẩn</button>
        <button class="btn mAuto" data-preset="economy">Tự chọn: Tiết kiệm</button>
        <button class="btn" onclick="closeModal()">Đóng</button>
      </div>`, { wide: true });
    const autoBtns = document.querySelectorAll('.mAuto');
    autoBtns.forEach((auto) => {
      auto.onclick = () => {
        autoBtns.forEach((b) => (b.disabled = true));
        api('/api/model/auto', { preset: auto.dataset.preset })
          .then((r) => { toast('Đã áp preset: ' + ((r && r.label) || auto.dataset.preset), 'ok'); openModels(); })
          .catch((e) => { autoBtns.forEach((b) => (b.disabled = false)); toast(e.message, 'err'); });
      };
    });
    document.querySelectorAll('.mApply').forEach((b) => {
      b.onclick = () => {
        const tr = b.closest('tr');
        const role = tr.dataset.role;
        const provider = tr.querySelector('.mProv').value;
        const model = tr.querySelector('.mModel').value.trim();
        const level = tr.querySelector('.mThink').value;
        b.disabled = true;
        api('/api/model', { role, provider, model }).then(() => api('/api/thinking', { role, level }))
          .then(() => { b.disabled = false; toast('Đã đổi mô hình cho ' + roleVi(role), 'ok'); })
          .catch((e) => { b.disabled = false; toast(e.message, 'err'); });
      };
    });
  }).catch((e) => toast(e.message, 'err'));
}
function roleVi(r) { return { default: 'Mặc định', architect: 'Kiến trúc', writer: 'Người viết', editor: 'Biên tập' }[r] || r; }

// ── Actions ──
function onPrimary() {
  const s = state.snapshot;
  const input = $('mainInput');
  const text = input.value.trim();
  if (s && s.IsRunning) {
    if (!text) return toast('Nhập nội dung can thiệp', 'err');
    api('/api/steer', { text }).then(() => { input.value = ''; updatePrimary(s); }).catch((e) => toast(e.message, 'err'));
    return;
  }
  if (isFresh(s)) {
    if (!text) return toast('Nhập yêu cầu sáng tác', 'err');
    $('btnPrimary').disabled = true;
    const g = state.grounding || {};
    // Khởi động là một job: chuẩn hóa hồ sơ + quy tắc là hai cuộc gọi LLM tuần tự trước khi engine
    // chạy, tổng cộng có thể vài phút. Mở hộp thoại tiến trình ngay để người dùng thấy đang tới bước nào
    // và có nút Dừng — trước đây màn hình đứng im cho tới khi request chết với "Failed to fetch".
    api('/api/start', { prompt: text, grounding: !!g.enabled, subject: g.subject || '', sourceText: g.sourceText || '' })
      .then(() => { input.value = ''; openProgressModal('Đang khởi động sáng tác'); })
      .catch((e) => toast(e.message, 'err'))
      .finally(() => { $('btnPrimary').disabled = false; });
    return;
  }
  if (text) {
    api('/api/continue', { text }).then(() => { input.value = ''; }).catch((e) => toast(e.message, 'err'));
  } else {
    api('/api/resume').then((r) => { if (!r.label) toast('Không có gì để khôi phục', 'err'); }).catch((e) => toast(e.message, 'err'));
  }
}

// leaveProject rời dự án hiện tại về màn chọn dự án. Máy chủ chặn (409) nếu AI đang chạy.
function leaveProject() {
  api('/api/projects/leave')
    .then(() => { location.reload(); })
    .catch((e) => toast(e.message, 'err'));
}

function bindUI() {
  $('btnPrimary').onclick = onPrimary;
  $('btnAbort').onclick = () => api('/api/abort').catch((e) => toast(e.message, 'err'));
  $('btnModels').onclick = openModels;
  $('btnLeaveProject').onclick = leaveProject;
  const input = $('mainInput');
  input.addEventListener('input', () => {
    input.style.height = 'auto'; input.style.height = Math.min(140, input.scrollHeight) + 'px';
    if (state.snapshot) updatePrimary(state.snapshot);
  });
  input.addEventListener('keydown', (e) => { if (e.key === 'Enter' && (e.ctrlKey || e.metaKey)) { e.preventDefault(); onPrimary(); } });

  document.querySelectorAll('[data-cmd]').forEach((b) => {
    b.onclick = () => {
      const cmd = b.dataset.cmd;
      if (cmd === 'abort') return api('/api/abort').catch((e) => toast(e.message, 'err'));
      if (cmd === 'export') return openExport();
      if (cmd === 'video') return openVideo();
      if (cmd === 'audiobook') return openAudiobook();
      if (cmd === 'comic') return openComic();
      if (cmd === 'import') return openImport();
      if (cmd === 'review') return openReview();
      if (cmd === 'simulate') return openSimulate();
      if (cmd === 'grounding') return openGrounding();
      if (cmd === 'diag') return openDiag();
      if (cmd === 'cocreate') return openCoCreate(!isFresh(state.snapshot));
    };
  });

  document.querySelectorAll('.tab').forEach((t) => {
    t.onclick = () => {
      document.querySelectorAll('.tab').forEach((x) => x.classList.remove('active'));
      document.querySelectorAll('.tab-pane').forEach((x) => x.classList.remove('active'));
      t.classList.add('active');
      $('pane-' + t.dataset.tab).classList.add('active');
    };
  });

  document.addEventListener('keydown', (e) => { if (e.key === 'Escape' && !$('overlay').dataset.locked) closeModal(); });
}

// progress cancel button uses delegation since modal is dynamic
$('modal').addEventListener('click', (e) => {
  if (e.target && e.target.id === 'progCancel') {
    const ids = progressLog.map((p) => p.id).filter(Boolean);
    const id = ids[ids.length - 1];
    const allDone = progressLog.length && progressLog[progressLog.length - 1].done;
    if (id && !allDone) api('/api/job/cancel', { text: id }).catch(() => {});
    closeModal();
  }
});

// ── Boot ──
window.closeModal = closeModal;
getJSON('/api/meta').then((m) => { document.title = `ainovel ${m.version || ''} — Xưởng sáng tác AI`; }).catch(() => {});
bindUI();
connect();
getJSON('/api/meta').then((m) => { if (m.importHint) toast(m.importHint); }).catch(() => {});
